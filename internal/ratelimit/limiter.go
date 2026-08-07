// Package ratelimit is a small per-source-IP token bucket, shared by
// internal/auth's login endpoint and internal/directory's phone-facing
// endpoint - ported from gotochanger-www's internal/collector, which
// gotochanger-www's own internal/auth already imports rather than
// duplicating (this project has no "collector" package of its own to
// hang it off, hence its own top-level package here).
package ratelimit

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// bucket is a simple token bucket: Tokens refill toward Capacity at
// RefillEvery, consumed one at a time by Allow.
type bucket struct {
	tokens      float64
	capacity    float64
	refillEvery time.Duration
	lastRefill  time.Time
	lastUsed    time.Time
}

// Limiter is a per-source-IP token bucket, stdlib-only. Safe for
// concurrent use. A background sweep (see Sweep) must be run by the
// caller to bound memory growth from IP churn over a long uptime.
type Limiter struct {
	mu          sync.Mutex
	buckets     map[string]*bucket
	capacity    float64
	refillEvery time.Duration
}

// New builds a Limiter allowing capacity requests up front, then
// refilling one token every refillEvery.
func New(capacity int, refillEvery time.Duration) *Limiter {
	return &Limiter{
		buckets:     make(map[string]*bucket),
		capacity:    float64(capacity),
		refillEvery: refillEvery,
	}
}

// Allow reports whether a request from key (typically a source IP) is
// permitted right now, consuming one token if so.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.capacity - 1, capacity: l.capacity, refillEvery: l.refillEvery, lastRefill: now, lastUsed: now}
		l.buckets[key] = b
		return true
	}

	elapsed := now.Sub(b.lastRefill)
	refilled := elapsed.Seconds() / b.refillEvery.Seconds()
	if refilled > 0 {
		b.tokens += refilled
		if b.tokens > b.capacity {
			b.tokens = b.capacity
		}
		b.lastRefill = now
	}
	b.lastUsed = now

	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Sweep drops any bucket untouched for longer than idleAfter, bounding
// memory growth. Intended to be called periodically - never invoked by
// Allow itself, to keep Allow's hot path simple.
func (l *Limiter) Sweep(idleAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-idleAfter)
	for k, b := range l.buckets {
		if b.lastUsed.Before(cutoff) {
			delete(l.buckets, k)
		}
	}
}

// SourceIP extracts a best-effort client address for rate-limiting
// purposes only. Prefers X-Forwarded-For (first entry) then X-Real-IP,
// falling back to RemoteAddr - this only identifies the real client if a
// reverse proxy in front of this app sets one of those headers;
// otherwise every request appears to come from the proxy and the
// limiter becomes effectively global rather than per-client.
func SourceIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if i := strings.IndexByte(fwd, ','); i >= 0 {
			fwd = fwd[:i]
		}
		if ip := strings.TrimSpace(fwd); ip != "" {
			return ip
		}
	}
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	// RemoteAddr is "host:port" - every new connection gets a different
	// ephemeral source port, so the port must be stripped or every
	// request from the same client would look like a different one to
	// the limiter (silently defeating it). Fall back to the raw string
	// only if it isn't in host:port form (shouldn't happen in practice).
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
