// Package basesync drives the Gigaset base station's own admin web UI
// (undocumented, reverse-engineered from a captured real browser
// session - see docs/basesync-notes.md) to push a phonebook to each
// registered handset's local contact list.
//
// The base tracks "is this client authenticated" via a session cookie
// (Set-Cookie: key=<token>, no expiry worth relying on) issued by a
// successful POST /login.html - not by source IP as originally
// documented from the HAR capture alone; live testing against real
// hardware on 2026-08-12 showed the IP-based theory was wrong (see
// docs/basesync-notes.md for how that was discovered). Only one session
// can be authenticated at a time regardless of mechanism: a login
// attempt while another session's cookie is still valid gets back
// "var error = 2;" (session busy) instead of a fresh cookie. This means
// a Client must reuse one *http.Client (with its cookie jar) for its
// whole Login/Handsets/UploadPhonebook sequence, and that a sync attempt
// can legitimately fail if someone else (e.g. the household opening the
// base's own admin page in a browser, or a previous Client run that
// never released its session) holds the session at the same time - see
// docs/basesync-notes.md before "fixing" this by parallelizing anything
// here.
package basesync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Handset is one entry from the base's registered-handset list.
type Handset struct {
	Name string
	Port int // the value POSTed as tdt_handset_port for this handset
}

// Client talks to one Gigaset base station's admin interface.
type Client struct {
	baseURL string
	pin     string
	http    *http.Client

	// pollAttempts/pollInterval govern UploadPhonebook's post-upload
	// wait (see the package-level doc comment on those defaults) - kept
	// as fields, not constants, so tests can shrink them drastically
	// rather than every test run taking >20s.
	pollAttempts int
	pollInterval time.Duration

	// Log, if set, records internal detail (e.g. each status.html poll's
	// raw body) at Debug level - useful while tightening the
	// transfer-completion detection in UploadPhonebook against real
	// hardware (see docs/basesync-notes.md's open questions). Safe to
	// leave nil.
	Log *slog.Logger
}

// New builds a Client for the base station at baseURL (e.g.
// "http://10.1.0.252") authenticating with the given admin PIN.
func New(baseURL, pin string) *Client {
	jar, _ := cookiejar.New(nil) // nil Options is always valid; err is always nil
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		pin:     pin,
		http: &http.Client{
			Timeout: 30 * time.Second,
			Jar:     jar, // the base's session lives in a cookie - see the package doc comment
			// Redirects are followed manually, one at a time, so each
			// step (login, upload, status poll, finalize) can be
			// inspected and logged individually rather than silently
			// chained together by the http.Client.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		// Real observed timing (a browser session): ~6 polls, ~2.4s
		// apart, ~15s total, before finalizing - status.html's own
		// completion signal isn't confirmed (see docs/basesync-notes.md),
		// so this is a bounded wait, not a real completion check, tuned
		// a little more generous than the one observed real run.
		pollAttempts: 10,
		pollInterval: 2 * time.Second,
	}
}

func (c *Client) debugf(format string, args ...any) {
	if c.Log != nil {
		c.Log.Debug(fmt.Sprintf(format, args...))
	}
}

var errorCodeRe = regexp.MustCompile(`var error = (\d+);`)

var (
	// ErrWrongPIN means the base rejected the configured admin PIN.
	ErrWrongPIN = errors.New("basesync: wrong admin PIN")
	// ErrSessionBusy means another client (e.g. someone in the base's
	// own web UI) currently holds the single admin session.
	ErrSessionBusy = errors.New("basesync: another client is currently using the base's admin session")
)

// Login authenticates against the base station, storing the session
// cookie the base returns in c.http's cookie jar. Must be called once
// before Handsets or UploadPhonebook (both reuse c.http, so they'll
// carry the cookie automatically).
//
// The real login form always submits a "language" field alongside
// "password" (it's part of the same <form>, changed via a <select> that
// defaults to English/1) - live testing on 2026-08-12 showed omitting it
// entirely leaves the base in a dead state that looks harmless (a 200
// with "var error = 0;", no cookie, no redirect) but never actually
// authenticates. "language" is hardcoded to "1" (English) here rather
// than something locale-appropriate like French/9: this client never
// parses any base-rendered page text, only status codes/cookies/JS
// literals, so the language choice has no effect on it - and a
// non-default language value was separately observed to sometimes
// trigger a transient "language pack downloading" state (base error
// codes 0xA0/0xA4/etc.) that briefly rejects the next request even with
// the correct PIN. English is very likely already cached on every unit,
// so it's the safe constant choice.
func (c *Client) Login(ctx context.Context) error {
	form := url.Values{"password": {c.pin}, "language": {"1"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/login.html", strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("basesync: build login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("basesync: login request: %w", err)
	}
	defer resp.Body.Close()

	// A successful login redirects to home.html with the session cookie
	// already captured into c.http's jar by the transport - there's no
	// reliable "var error = 0;" marker to check on this path (unlike the
	// failure paths below, which re-render login.html itself and do
	// carry that marker). A fresh login (no valid cookie held yet) was
	// observed live to use 303; a Client re-POSTing credentials while its
	// own jar still holds a valid cookie from an earlier login on the
	// same run was observed live (2026-08-12, in production, a long-lived
	// Client reused across several "Synchroniser" clicks) to instead get
	// 302 - same destination, no new Set-Cookie needed since the existing
	// one's still good. Both are accepted here; the exact code doesn't
	// matter, only the redirect target.
	if (resp.StatusCode == http.StatusSeeOther || resp.StatusCode == http.StatusFound) && strings.Contains(resp.Header.Get("Location"), "home.html") {
		return nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("basesync: read login response: %w", err)
	}

	m := errorCodeRe.FindSubmatch(body)
	if m == nil {
		return fmt.Errorf("basesync: login response didn't contain the expected status marker (status %d, location %q)", resp.StatusCode, resp.Header.Get("Location"))
	}
	code, _ := strconv.Atoi(string(m[1]))
	switch code {
	case 1:
		return ErrWrongPIN
	case 2:
		return ErrSessionBusy
	default:
		// Includes code 0 ("no error"), which might look like success at
		// a glance but isn't: real success is the 303-to-home.html branch
		// above, handled before this point. Reaching here with code 0
		// means the base rendered the plain login page without a
		// specific error to report - observed live on 2026-08-12 as a
		// dead end (no cookie issued) when the login form was submitted
		// without "language" - and possibly other unenumerated causes
		// too, so it's treated as a generic failure rather than guessed
		// at further.
		return fmt.Errorf("basesync: login didn't succeed (base error code %d, status %d)", code, resp.StatusCode)
	}
}

var handsetNameRe = regexp.MustCompile(`handsets\[(\d+)\]\[0\]='([^']*)';`)
var handsetPortRe = regexp.MustCompile(`handsets\[(\d+)\]\[1\]=(\d+);`)

// Handsets fetches the base's registered-handset list from
// settings_phonebook_transfer.html. The list is embedded in that page as
// a plain JS array literal (handsets[N][0]=name, handsets[N][1]=port) -
// scraped with a pair of tightly-scoped regexes rather than a general
// HTML/JS parser, isolated here so a future base firmware change that
// alters this markup is a one-place fix. See
// internal/basesync/testdata/settings_phonebook_transfer.html for a real
// captured fixture this is tested against.
func (c *Client) Handsets(ctx context.Context) ([]Handset, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/settings_phonebook_transfer.html", nil)
	if err != nil {
		return nil, fmt.Errorf("basesync: build handsets request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("basesync: handsets request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("basesync: read handsets response: %w", err)
	}
	return parseHandsets(body)
}

func parseHandsets(html []byte) ([]Handset, error) {
	names := map[int]string{}
	for _, m := range handsetNameRe.FindAllSubmatch(html, -1) {
		idx, _ := strconv.Atoi(string(m[1]))
		names[idx] = string(m[2])
	}
	ports := map[int]int{}
	for _, m := range handsetPortRe.FindAllSubmatch(html, -1) {
		idx, _ := strconv.Atoi(string(m[1]))
		port, _ := strconv.Atoi(string(m[2]))
		ports[idx] = port
	}

	indices := make([]int, 0, len(names))
	for idx := range names {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	handsets := make([]Handset, 0, len(indices))
	for _, idx := range indices {
		port, ok := ports[idx]
		if !ok {
			continue // malformed/partial entry - skip rather than guess a port
		}
		handsets = append(handsets, Handset{Name: names[idx], Port: port})
	}
	return handsets, nil
}

// tdtFunction values, matching the base's own hidden tdt_function form
// field (see settings_phonebook_transfer.html's start_tdt_* JS
// functions): 1 = download/"Enregistrer" (not implemented here, no use
// case), 2 = upload/"Transfert", 3 = delete/"Effacer".
const (
	tdtFunctionUpload = "2"
	tdtFunctionDelete = "3"
)

// UploadPhonebook uploads vcf to the handset at port, mirroring the base
// station's own "Transfert" (import to handset) action. Blocks until
// finished or ctx is done.
//
// Confirmed real behavior (see docs/basesync-notes.md): this **merges**
// into the handset's existing local phonebook - it does not replace it,
// and in particular cannot remove a contact that no longer exists on
// this end. Use DeletePhonebook first (see ReplacePhonebook) if that's
// what's needed.
func (c *Client) UploadPhonebook(ctx context.Context, port int, vcf []byte) error {
	return c.doTransfer(ctx, tdtFunctionUpload, port, vcf)
}

// DeletePhonebook wipes the handset at port's entire local phonebook,
// mirroring the base station's own "Effacer" action - confirmed live
// (see docs/basesync-notes.md) to remove every local contact on that
// handset, not just ones this app manages. There is no per-contact
// delete on the base's admin interface, only this all-or-nothing one.
func (c *Client) DeletePhonebook(ctx context.Context, port int) error {
	return c.doTransfer(ctx, tdtFunctionDelete, port, nil)
}

// ReplacePhonebook wipes the handset at port's local phonebook
// (DeletePhonebook) and then uploads vcf (UploadPhonebook) - the two are
// genuinely separate operations on the base's side (its own UI submits
// the same form twice, once per button, each with its own
// status.html/stoptdt.html cycle), so this just sequences them. If the
// delete fails, the upload is not attempted - better to leave a handset
// with its old (possibly stale) contacts than to merge new ones on top
// of a delete that didn't actually happen.
func (c *Client) ReplacePhonebook(ctx context.Context, port int, vcf []byte) error {
	if err := c.DeletePhonebook(ctx, port); err != nil {
		return fmt.Errorf("basesync: delete before replace: %w", err)
	}
	return c.UploadPhonebook(ctx, port, vcf)
}

// doTransfer POSTs one tdt_function action (upload or delete) for the
// handset at port and waits for it to finish. vcf is nil for a delete -
// the base's own form still submits an (empty) tdt_file part in that
// case (its start_tdt_delete() sets tdt_file.value = ” rather than
// omitting the field - a file input's value can't otherwise be cleared
// from JS - so this mirrors that shape rather than dropping the field).
func (c *Client) doTransfer(ctx context.Context, function string, port int, vcf []byte) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("tdt_function", function); err != nil {
		return fmt.Errorf("basesync: write tdt_function field: %w", err)
	}
	if err := w.WriteField("tdt_handset_port", strconv.Itoa(port)); err != nil {
		return fmt.Errorf("basesync: write tdt_handset_port field: %w", err)
	}
	fw, err := w.CreateFormFile("tdt_file", "contacts.vcf")
	if err != nil {
		return fmt.Errorf("basesync: create tdt_file part: %w", err)
	}
	if _, err := fw.Write(vcf); err != nil {
		return fmt.Errorf("basesync: write tdt_file content: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("basesync: close multipart body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/settings_phonebook_transfer.html", &body)
	if err != nil {
		return fmt.Errorf("basesync: build transfer request: %w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("basesync: transfer request: %w", err)
	}
	loc := resp.Header.Get("Location")
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(loc, "status.html") {
		return fmt.Errorf("basesync: transfer wasn't accepted (status %d, location %q)", resp.StatusCode, loc)
	}

	// The real UI calls stoptdt.html after *any* terminal status, success
	// or failure (see pollStatus's doc comment) - do the same here so a
	// failed transfer doesn't leave the base's TDT session dangling for
	// the next sync attempt to trip over.
	pollErr := c.pollStatus(ctx)
	if finalizeErr := c.finalize(ctx); finalizeErr != nil {
		c.debugf("basesync: finalize after transfer failed: %v", finalizeErr)
	}
	return pollErr
}

var statusCodeRe = regexp.MustCompile(`var status = (\d+);`)

// Directory-transfer status codes read from status.html's own embedded
// "var status = N;" - confirmed by reading that page's real JS
// (case-by-case comments) during live testing on 2026-08-12, not
// guessed: status.html is shared by several unrelated admin operations
// (firmware update, profile restore, ...), and only the codes below
// (16-31) are the directory-transfer-specific ones; every code in that
// range means "finished, go finalize via stoptdt.html" - 16/18 are the
// two success shapes, the rest are specific failure reasons the base
// itself distinguishes. 0 means "still running, keep polling" (the page
// content is literally "Please wait...").
const (
	transferStatusStillRunning       = 0
	transferStatusAllDeleted         = 16 // "Directory deleted." - only when the upload results in an empty directory
	transferStatusAllTransferred     = 18 // "N of M directory entries transferred." - the normal success case
	transferStatusFileInvalid        = 19 // "Invalid file, not all directory entries have been transferred."
	transferStatusFileNotFound       = 21
	transferStatusFileTooBig         = 22
	transferStatusHandsetUnreachable = 23
	transferStatusDirectoryInUse     = 24 // base's own comment: "should not happen"
	transferStatusConnectionLost     = 25
	transferStatusUnknownError       = 31
)

// ErrTransferFailed wraps a non-success terminal status code from
// status.html, with the base's own human-readable reason.
type ErrTransferFailed struct {
	Code   int
	Reason string
}

func (e *ErrTransferFailed) Error() string {
	return fmt.Sprintf("basesync: transfer failed (base status %d: %s)", e.Code, e.Reason)
}

func transferFailureReason(code int) string {
	switch code {
	case transferStatusFileInvalid:
		return "invalid file, not all directory entries were transferred"
	case transferStatusFileNotFound:
		return "file not found"
	case transferStatusFileTooBig:
		return "file too big"
	case transferStatusHandsetUnreachable:
		return "handset not reachable"
	case transferStatusDirectoryInUse:
		return "directory interface already in use"
	case transferStatusConnectionLost:
		return "connection to handset lost"
	case transferStatusUnknownError:
		return "unknown error, base says to try again"
	default:
		return "unrecognized status code"
	}
}

// pollStatus polls status.html until it reports a terminal
// directory-transfer status (any code 16-31 - see the transferStatus*
// constants) or c.pollAttempts is exhausted. Returns nil for the two
// success codes, *ErrTransferFailed for a recognized failure code, and
// a plain error if polling never reaches a terminal state in time.
func (c *Client) pollStatus(ctx context.Context) error {
	for attempt := 1; attempt <= c.pollAttempts; attempt++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.pollInterval):
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/status.html", nil)
		if err != nil {
			return fmt.Errorf("basesync: build status request: %w", err)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("basesync: status request: %w", err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		c.debugf("basesync: status.html poll %d/%d: status=%d body=%q", attempt, c.pollAttempts, resp.StatusCode, string(bodyBytes))

		m := statusCodeRe.FindSubmatch(bodyBytes)
		if m == nil {
			continue // not a directory-transfer status page (yet) - keep polling
		}
		code, _ := strconv.Atoi(string(m[1]))
		switch {
		case code == transferStatusStillRunning:
			continue
		case code == transferStatusAllDeleted, code == transferStatusAllTransferred:
			return nil
		case code >= transferStatusAllDeleted && code <= transferStatusUnknownError:
			return &ErrTransferFailed{Code: code, Reason: transferFailureReason(code)}
		}
		// Any other code is outside the directory-transfer range
		// entirely (status.html serving an unrelated operation's
		// state) - keep polling rather than misinterpreting it.
	}
	return fmt.Errorf("basesync: transfer status never reached a terminal state after %d polls", c.pollAttempts)
}

// Logout releases the base's single admin session (GET /logout.html,
// confirmed live on 2026-08-12 to invalidate the session cookie) and
// clears this Client's cookie jar so the next Login starts fresh.
//
// Without this, a session outlives the sync that created it until the
// base's ~10-minute idle timeout. That is harmless while the same Client
// logs in again (302 path in Login), but a container restart or rebuild
// throws the cookie away while the base still holds the session, and
// every login from the new process then gets ErrSessionBusy - observed
// on a Gigaset N300A IP right after redeploying (2026-12-05).
func (c *Client) Logout(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/logout.html", nil)
	if err != nil {
		return fmt.Errorf("basesync: build logout request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("basesync: logout request: %w", err)
	}
	resp.Body.Close()
	jar, _ := cookiejar.New(nil) // nil Options is always valid; err is always nil
	c.http.Jar = jar
	return nil
}

func (c *Client) finalize(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/stoptdt.html", nil)
	if err != nil {
		return fmt.Errorf("basesync: build finalize request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("basesync: finalize request: %w", err)
	}
	resp.Body.Close()
	return nil
}
