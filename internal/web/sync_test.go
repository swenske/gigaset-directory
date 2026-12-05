package web_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/swenske/gigaset-directory/internal/auth"
	"github.com/swenske/gigaset-directory/internal/store"
	"github.com/swenske/gigaset-directory/internal/web"
)

var errStub = errors.New("stub failure")

// fakeSync is a web.BaseSyncClient test double - never touches a real
// base station. replaceDelay lets tests prove the handler streams
// progress incrementally rather than buffering until everything's done.
type fakeSync struct {
	handsets     []web.Handset
	replaceDelay time.Duration
	loginErr     error
	handsetsErr  error
	failHandsets map[int]bool // port -> force ReplacePhonebook to fail
	logoutCalls  atomic.Int32 // written by the handler goroutine, read by the test
}

func (f *fakeSync) Login(ctx context.Context) error { return f.loginErr }

func (f *fakeSync) Logout(ctx context.Context) error {
	f.logoutCalls.Add(1)
	return nil
}

func (f *fakeSync) Handsets(ctx context.Context) ([]web.Handset, error) {
	return f.handsets, f.handsetsErr
}

func (f *fakeSync) ReplacePhonebook(ctx context.Context, port int, vcf []byte) error {
	if f.replaceDelay > 0 {
		select {
		case <-time.After(f.replaceDelay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if f.failHandsets[port] {
		return errStub
	}
	return nil
}

// newSyncTestServer builds a standalone server (not sharing
// newTestServer's helper, since that one doesn't wire a Sync client) for
// exercising /admin/sync-handsets specifically.
func newSyncTestServer(t *testing.T, sync web.BaseSyncClient) (*httptest.Server, *http.Client) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	authenticator, err := auth.NewAuthenticator(testPassword, auth.NewSessionStore())
	if err != nil {
		t.Fatalf("NewAuthenticator: %v", err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := web.NewMux(web.Deps{
		Log:      log,
		Auth:     authenticator,
		Contacts: st,
		Forms:    st,
		Deletes:  st,
		Exports:  st,
		Sync:     sync,
		Healthz:  func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) },
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	return srv, &http.Client{Jar: jar}
}

func TestSyncRequiresAuth(t *testing.T) {
	srv, client := newSyncTestServer(t, &fakeSync{})
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := client.Post(srv.URL+"/admin/sync-handsets", "", nil)
	if err != nil {
		t.Fatalf("POST sync-handsets: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusSeeOther)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/login" {
		t.Errorf("Location = %q, want /admin/login", loc)
	}
}

func TestSyncNotConfiguredMessage(t *testing.T) {
	srv, client := newSyncTestServer(t, nil)
	if resp := login(t, srv, client, testPassword); resp != nil {
		resp.Body.Close()
	}

	resp, err := client.Post(srv.URL+"/admin/sync-handsets", "", nil)
	if err != nil {
		t.Fatalf("POST sync-handsets: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "pas configurée") {
		t.Errorf("body = %q, want a message saying sync isn't configured", body)
	}
}

func TestSyncButtonVisibilityMatchesConfiguration(t *testing.T) {
	t.Run("configured", func(t *testing.T) {
		srv, client := newSyncTestServer(t, &fakeSync{})
		if resp := login(t, srv, client, testPassword); resp != nil {
			resp.Body.Close()
		}
		resp, err := client.Get(srv.URL + "/admin")
		if err != nil {
			t.Fatalf("GET /admin: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), `id="sync-button"`) {
			t.Error("sync button missing from page when Sync is configured")
		}
	})

	t.Run("not configured", func(t *testing.T) {
		srv, client := newSyncTestServer(t, nil)
		if resp := login(t, srv, client, testPassword); resp != nil {
			resp.Body.Close()
		}
		resp, err := client.Get(srv.URL + "/admin")
		if err != nil {
			t.Fatalf("GET /admin: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if strings.Contains(string(body), `id="sync-button"`) {
			t.Error("sync button present on page even though Sync is nil")
		}
	})
}

func TestSyncStreamsProgressIncrementally(t *testing.T) {
	fs := &fakeSync{
		handsets:     []web.Handset{{Name: "Salon", Port: 0}, {Name: "Delphine", Port: 1}},
		replaceDelay: 300 * time.Millisecond,
	}
	srv, client := newSyncTestServer(t, fs)
	if resp := login(t, srv, client, testPassword); resp != nil {
		resp.Body.Close()
	}

	start := time.Now()
	resp, err := client.Post(srv.URL+"/admin/sync-handsets", "", nil)
	if err != nil {
		t.Fatalf("POST sync-handsets: %v", err)
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	var firstLineAt time.Duration
	var lines []string
	for scanner.Scan() {
		if len(lines) == 0 {
			firstLineAt = time.Since(start)
		}
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan response: %v", err)
	}

	// Two replaces at 300ms each = >=600ms total. If the handler streamed
	// as it went (not buffered until the end), the very first line
	// ("Connexion...") must have arrived long before that.
	if firstLineAt >= 500*time.Millisecond {
		t.Errorf("first line arrived after %v - looks buffered, not streamed", firstLineAt)
	}

	joined := strings.Join(lines, "\n")
	for _, want := range []string{"Connexion à la base", "Salon : suppression", "Salon : terminé", "Delphine : suppression", "Delphine : terminé", "Terminé"} {
		if !strings.Contains(joined, want) {
			t.Errorf("output missing %q; full output:\n%s", want, joined)
		}
	}
}

func TestSyncReportsPerHandsetFailureAndContinues(t *testing.T) {
	fs := &fakeSync{
		handsets:     []web.Handset{{Name: "Salon", Port: 0}, {Name: "Delphine", Port: 1}},
		failHandsets: map[int]bool{0: true},
	}
	srv, client := newSyncTestServer(t, fs)
	if resp := login(t, srv, client, testPassword); resp != nil {
		resp.Body.Close()
	}

	resp, err := client.Post(srv.URL+"/admin/sync-handsets", "", nil)
	if err != nil {
		t.Fatalf("POST sync-handsets: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	if !strings.Contains(text, "Salon : échec") {
		t.Errorf("output missing Salon failure line:\n%s", text)
	}
	if !strings.Contains(text, "Delphine : terminé") {
		t.Errorf("a failure on one handset should not stop the others from being attempted:\n%s", text)
	}
	if n := fs.logoutCalls.Load(); n != 1 {
		t.Errorf("logoutCalls = %d, want 1: the base session must be released even after a handset failed", n)
	}
}

func TestSyncLoginFailureStopsEarly(t *testing.T) {
	fs := &fakeSync{
		handsets: []web.Handset{{Name: "Salon", Port: 0}},
		loginErr: errStub,
	}
	srv, client := newSyncTestServer(t, fs)
	if resp := login(t, srv, client, testPassword); resp != nil {
		resp.Body.Close()
	}

	resp, err := client.Post(srv.URL+"/admin/sync-handsets", "", nil)
	if err != nil {
		t.Fatalf("POST sync-handsets: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	if strings.Contains(text, "Salon") {
		t.Errorf("handset-specific lines shouldn't appear when login itself failed:\n%s", text)
	}
	if !strings.Contains(text, "Échec de la connexion") {
		t.Errorf("output missing a login-failure message:\n%s", text)
	}
	if n := fs.logoutCalls.Load(); n != 0 {
		t.Errorf("logoutCalls = %d, want 0: no session was created, and a logout could end someone else's", n)
	}
}
