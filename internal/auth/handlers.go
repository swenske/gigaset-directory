package auth

import (
	"net/http"
	"strings"
	"time"

	"github.com/swenske/gigaset-directory/internal/ratelimit"
)

// cookieName is the single admin session cookie.
const cookieName = "gigaset_directory_session"

// Authenticator holds the single admin account's in-memory password
// hash and session store, plus its own login-attempt rate limiter
// (a separate Limiter instance from the phone-facing endpoint's - the
// two protect different things and shouldn't share a budget).
type Authenticator struct {
	passwordHash string
	sessions     *SessionStore
	limiter      *ratelimit.Limiter
}

// NewAuthenticator hashes password once at startup and holds the result
// only in memory - never written to disk, so there's no stale-hash
// migration concern across restarts, at the cost of re-hashing on every
// boot (cheap, and the env var is already how the container gets
// configured).
func NewAuthenticator(password string, sessions *SessionStore) (*Authenticator, error) {
	hash, err := hashSecret(password)
	if err != nil {
		return nil, err
	}
	return &Authenticator{
		passwordHash: hash,
		sessions:     sessions,
		limiter:      ratelimit.New(5, 5*time.Minute),
	}, nil
}

// Sweep bounds the login limiter's memory growth - call periodically.
func (a *Authenticator) Sweep(idleAfter time.Duration) {
	a.limiter.Sweep(idleAfter)
}

func isSecure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// Login handles POST /admin/login: verify the submitted password
// (brute-force-limited per source IP), start a session, set the cookie,
// redirect to /admin. Any failure - rate limited, form error, wrong
// password - redirects back to the login page with ?error=1. This
// package never renders HTML (that's internal/web's job, avoiding a
// template-ownership cycle between auth and web) - only redirects.
func (a *Authenticator) Login(w http.ResponseWriter, r *http.Request) {
	if !a.limiter.Allow(ratelimit.SourceIP(r)) {
		http.Redirect(w, r, "/admin/login?error=1", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/admin/login?error=1", http.StatusSeeOther)
		return
	}
	if !verifySecret(r.FormValue("password"), a.passwordHash) {
		http.Redirect(w, r, "/admin/login?error=1", http.StatusSeeOther)
		return
	}

	token, err := a.sessions.Create()
	if err != nil {
		http.Redirect(w, r, "/admin/login?error=1", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isSecure(r),
		MaxAge:   int(sessionTTL.Seconds()),
	})
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// Logout handles POST /admin/logout.
func (a *Authenticator) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		a.sessions.Delete(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isSecure(r),
		MaxAge:   -1,
	})
	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

// RequireAuth wraps next, redirecting to /admin/login when there's no
// valid session cookie.
func (a *Authenticator) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || !a.sessions.Valid(c.Value) {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// LoggedIn reports whether r carries a valid session - used by the login
// page handler (internal/web) to redirect an already-authenticated
// visitor straight to /admin instead of showing the form again.
func (a *Authenticator) LoggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && a.sessions.Valid(c.Value)
}
