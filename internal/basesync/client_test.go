package basesync

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseHandsetsFromRealFixture(t *testing.T) {
	html, err := os.ReadFile("testdata/settings_phonebook_transfer.html")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	handsets, err := parseHandsets(html)
	if err != nil {
		t.Fatalf("parseHandsets: %v", err)
	}
	want := []Handset{
		{Name: "Salon", Port: 0},
		{Name: "Delphine", Port: 1},
		{Name: "Sébastien", Port: 2},
	}
	if len(handsets) != len(want) {
		t.Fatalf("handsets = %+v, want %+v", handsets, want)
	}
	for i, w := range want {
		if handsets[i] != w {
			t.Errorf("handsets[%d] = %+v, want %+v", i, handsets[i], w)
		}
	}
}

// The Gigaset N300A IP (web UI "COMFORT 5xxA IP", N510 IP PRO-family
// firmware, Dutch UI, 4x Comfort 550HX) serves the same handsets[] JS and
// tdt_* form as the C530 IP - only the alert texts are translated.
func TestParseHandsetsFromN300AFixture(t *testing.T) {
	html, err := os.ReadFile("testdata/settings_phonebook_transfer_n300a.html")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	handsets, err := parseHandsets(html)
	if err != nil {
		t.Fatalf("parseHandsets: %v", err)
	}
	want := []Handset{
		{Name: "INT 1", Port: 0},
		{Name: "INT 2", Port: 1},
		{Name: "INT 3", Port: 2},
		{Name: "INT 4", Port: 3},
	}
	if len(handsets) != len(want) {
		t.Fatalf("handsets = %+v, want %+v", handsets, want)
	}
	for i, w := range want {
		if handsets[i] != w {
			t.Errorf("handsets[%d] = %+v, want %+v", i, handsets[i], w)
		}
	}
}

func TestParseHandsetsEmpty(t *testing.T) {
	handsets, err := parseHandsets([]byte("<html>no handsets here</html>"))
	if err != nil {
		t.Fatalf("parseHandsets: %v", err)
	}
	if len(handsets) != 0 {
		t.Errorf("handsets = %+v, want empty", handsets)
	}
}

// fakeBase stands in for the real Gigaset base station's admin
// interface, mimicking the real response shapes captured in the HAR
// this package was built from (see docs/basesync-notes.md).
type fakeBase struct {
	pin              string
	handsetsFixture  []byte
	loginCalls       int
	transfers        []fakeTransfer
	statusPollBodies []string // served in order, last one repeats
	statusCalls      int
	logoutCalls      int
	logoutHadCookie  bool
}

type fakeTransfer struct {
	function     string
	handsetPort  string
	fileContents string
}

func newFakeBase(t *testing.T, pin string) (*httptest.Server, *fakeBase) {
	t.Helper()
	fixture, err := os.ReadFile("testdata/settings_phonebook_transfer.html")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	// Real shape confirmed live on 2026-08-12: status.html embeds
	// "var status = N;" - 0 while running, 18 ("N of M directory entries
	// transferred") on success. See transferStatus* consts in client.go.
	fb := &fakeBase{pin: pin, handsetsFixture: fixture, statusPollBodies: []string{"var status = 0;", "var status = 18;"}}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /login.html", func(w http.ResponseWriter, r *http.Request) {
		fb.loginCalls++
		if err := r.ParseForm(); err != nil {
			t.Fatalf("fake base: parse login form: %v", err)
		}
		// The real form always submits "language" alongside "password" -
		// live testing on 2026-08-12 showed the base silently refuses to
		// authenticate without it, so a fake base that ignores its
		// absence would let that regression slip past this test suite.
		if r.FormValue("language") == "" {
			t.Fatalf("fake base: login request missing the language field the real form always sends")
		}
		if r.FormValue("password") != fb.pin {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<script>var error = 1;</script>")
			return
		}
		// Real success shape: a session cookie plus a 303 to home.html,
		// not a "var error = 0;" marker (see Client.Login's doc comment).
		http.SetCookie(w, &http.Cookie{Name: "key", Value: "12345678", Path: "/"})
		w.Header().Set("Location", "/home.html")
		w.WriteHeader(http.StatusSeeOther)
	})

	mux.HandleFunc("/settings_phonebook_transfer.html", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write(fb.handsetsFixture)
			return
		}
		// POST: the upload.
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("fake base: parse multipart form: %v", err)
		}
		file, _, err := r.FormFile("tdt_file")
		if err != nil {
			t.Fatalf("fake base: read tdt_file: %v", err)
		}
		content, _ := io.ReadAll(file)
		fb.transfers = append(fb.transfers, fakeTransfer{
			function:     r.FormValue("tdt_function"),
			handsetPort:  r.FormValue("tdt_handset_port"),
			fileContents: string(content),
		})
		w.Header().Set("Location", "/status.html")
		w.WriteHeader(http.StatusSeeOther)
	})

	mux.HandleFunc("GET /status.html", func(w http.ResponseWriter, r *http.Request) {
		body := fb.statusPollBodies[len(fb.statusPollBodies)-1]
		if fb.statusCalls < len(fb.statusPollBodies) {
			body = fb.statusPollBodies[fb.statusCalls]
		}
		fb.statusCalls++
		_, _ = io.WriteString(w, body)
	})

	mux.HandleFunc("GET /stoptdt.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/settings_phonebook_transfer.html")
		w.WriteHeader(http.StatusFound)
	})

	mux.HandleFunc("GET /logout.html", func(w http.ResponseWriter, r *http.Request) {
		fb.logoutCalls++
		if ck, err := r.Cookie("key"); err == nil && ck.Value == "12345678" {
			fb.logoutHadCookie = true
		}
		w.Header().Set("Location", "/login.html")
		w.WriteHeader(http.StatusFound)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, fb
}

func TestLogoutSendsSessionCookieAndClearsJar(t *testing.T) {
	srv, fb := newFakeBase(t, "0000")
	c := newFastTestClient(srv.URL, "0000")
	if err := c.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := c.Logout(context.Background()); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if fb.logoutCalls != 1 || !fb.logoutHadCookie {
		t.Errorf("logoutCalls = %d, hadCookie = %v; want 1 call carrying the session cookie", fb.logoutCalls, fb.logoutHadCookie)
	}
	u, _ := url.Parse(srv.URL)
	if got := c.http.Jar.Cookies(u); len(got) != 0 {
		t.Errorf("cookie jar still holds %v after Logout, want empty", got)
	}
	// A fresh login after logout must work again.
	if err := c.Login(context.Background()); err != nil {
		t.Fatalf("Login after Logout: %v", err)
	}
}

func newFastTestClient(baseURL, pin string) *Client {
	c := New(baseURL, pin)
	c.pollAttempts = 2
	c.pollInterval = time.Millisecond
	return c
}

func TestLoginSuccess(t *testing.T) {
	srv, fb := newFakeBase(t, "0000")
	c := newFastTestClient(srv.URL, "0000")
	if err := c.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if fb.loginCalls != 1 {
		t.Errorf("loginCalls = %d, want 1", fb.loginCalls)
	}
}

func TestLoginSucceedsOnRepeatLoginWithExistingValidCookie(t *testing.T) {
	// Live production evidence, 2026-08-12: a re-login while the
	// Client's own jar already holds a valid session cookie gets 302
	// (not 303) to home.html - same success shape, different code.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login.html", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("fake base: parse login form: %v", err)
		}
		if c, err := r.Cookie("key"); err == nil && c.Value == "already-logged-in" {
			w.Header().Set("Location", "/home.html")
			w.WriteHeader(http.StatusFound) // 302, not 303 - the repeat-login shape
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "key", Value: "already-logged-in", Path: "/"})
		w.Header().Set("Location", "/home.html")
		w.WriteHeader(http.StatusSeeOther)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := newFastTestClient(srv.URL, "0000")
	if err := c.Login(context.Background()); err != nil {
		t.Fatalf("first Login: %v", err)
	}
	if err := c.Login(context.Background()); err != nil {
		t.Fatalf("second Login (with existing cookie, expect 302 path): %v", err)
	}
}

func TestLoginWrongPIN(t *testing.T) {
	srv, _ := newFakeBase(t, "0000")
	c := newFastTestClient(srv.URL, "9999")
	err := c.Login(context.Background())
	if err != ErrWrongPIN {
		t.Errorf("Login err = %v, want ErrWrongPIN", err)
	}
}

func TestLoginSessionBusy(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<script>var error = 2;</script>")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := newFastTestClient(srv.URL, "0000")
	err := c.Login(context.Background())
	if err != ErrSessionBusy {
		t.Errorf("Login err = %v, want ErrSessionBusy", err)
	}
}

func TestLoginCarriesSessionCookieToLaterRequests(t *testing.T) {
	srv, _ := newFakeBase(t, "0000")
	c := newFastTestClient(srv.URL, "0000")
	if err := c.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	// The real base authenticates via the cookie Login received, not by
	// source IP/connection - a Handsets call on the same Client must
	// carry it automatically via the shared http.Client's cookie jar.
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	cookies := c.http.Jar.Cookies(u)
	if len(cookies) == 0 {
		t.Fatal("no cookie captured in the client's jar after Login")
	}
	found := false
	for _, ck := range cookies {
		if ck.Name == "key" && ck.Value == "12345678" {
			found = true
		}
	}
	if !found {
		t.Errorf("jar cookies = %+v, want the fake base's \"key=12345678\" session cookie", cookies)
	}
}

func TestHandsetsViaHTTP(t *testing.T) {
	srv, _ := newFakeBase(t, "0000")
	c := newFastTestClient(srv.URL, "0000")
	handsets, err := c.Handsets(context.Background())
	if err != nil {
		t.Fatalf("Handsets: %v", err)
	}
	if len(handsets) != 3 || handsets[0].Name != "Salon" {
		t.Errorf("handsets = %+v, want the 3 real fixture handsets", handsets)
	}
}

func TestUploadPhonebookSendsExpectedFields(t *testing.T) {
	srv, fb := newFakeBase(t, "0000")
	c := newFastTestClient(srv.URL, "0000")

	vcf := []byte("BEGIN:VCARD\r\nVERSION:2.1\r\nN:;Test\r\nEND:VCARD\r\n\r\n")
	if err := c.UploadPhonebook(context.Background(), 1, vcf); err != nil {
		t.Fatalf("UploadPhonebook: %v", err)
	}

	if len(fb.transfers) != 1 {
		t.Fatalf("uploads = %+v, want exactly 1", fb.transfers)
	}
	got := fb.transfers[0]
	if got.function != "2" {
		t.Errorf("tdt_function = %q, want 2", got.function)
	}
	if got.handsetPort != "1" {
		t.Errorf("tdt_handset_port = %q, want 1", got.handsetPort)
	}
	if got.fileContents != string(vcf) {
		t.Errorf("uploaded file contents = %q, want %q", got.fileContents, string(vcf))
	}
	if fb.statusCalls < 1 {
		t.Errorf("status.html was never polled")
	}
}

func TestUploadPhonebookReturnsTransferFailedOnFailureStatus(t *testing.T) {
	srv, fb := newFakeBase(t, "0000")
	// status 21 = "File not found!" per status.html's own real JS -
	// a recognized failure code, not a timeout.
	fb.statusPollBodies = []string{"var status = 21;"}
	c := newFastTestClient(srv.URL, "0000")

	err := c.UploadPhonebook(context.Background(), 0, []byte("x"))
	var transferErr *ErrTransferFailed
	if !errors.As(err, &transferErr) {
		t.Fatalf("UploadPhonebook err = %v, want *ErrTransferFailed", err)
	}
	if transferErr.Code != 21 {
		t.Errorf("Code = %d, want 21", transferErr.Code)
	}
}

func TestDeletePhonebookSendsExpectedFields(t *testing.T) {
	srv, fb := newFakeBase(t, "0000")
	// status 16 = "Directory deleted." - the real success code for a
	// delete, distinct from 18 (upload's "N of M transferred").
	fb.statusPollBodies = []string{"var status = 16;"}
	c := newFastTestClient(srv.URL, "0000")

	if err := c.DeletePhonebook(context.Background(), 2); err != nil {
		t.Fatalf("DeletePhonebook: %v", err)
	}

	if len(fb.transfers) != 1 {
		t.Fatalf("transfers = %+v, want exactly 1", fb.transfers)
	}
	got := fb.transfers[0]
	if got.function != "3" {
		t.Errorf("tdt_function = %q, want 3", got.function)
	}
	if got.handsetPort != "2" {
		t.Errorf("tdt_handset_port = %q, want 2", got.handsetPort)
	}
	if got.fileContents != "" {
		t.Errorf("tdt_file contents = %q, want empty (no file for a delete)", got.fileContents)
	}
}

func TestReplacePhonebookDeletesThenUploads(t *testing.T) {
	srv, fb := newFakeBase(t, "0000")
	fb.statusPollBodies = []string{"var status = 16;"} // shared by both calls below
	c := newFastTestClient(srv.URL, "0000")

	vcf := []byte("BEGIN:VCARD\r\nVERSION:2.1\r\nN:;Test\r\nEND:VCARD\r\n\r\n")
	if err := c.ReplacePhonebook(context.Background(), 0, vcf); err != nil {
		t.Fatalf("ReplacePhonebook: %v", err)
	}

	if len(fb.transfers) != 2 {
		t.Fatalf("transfers = %+v, want exactly 2 (delete then upload)", fb.transfers)
	}
	if fb.transfers[0].function != "3" {
		t.Errorf("first transfer function = %q, want 3 (delete first)", fb.transfers[0].function)
	}
	if fb.transfers[1].function != "2" {
		t.Errorf("second transfer function = %q, want 2 (upload second)", fb.transfers[1].function)
	}
	if fb.transfers[1].fileContents != string(vcf) {
		t.Errorf("uploaded contents = %q, want %q", fb.transfers[1].fileContents, string(vcf))
	}
}

func TestReplacePhonebookSkipsUploadWhenDeleteFails(t *testing.T) {
	srv, fb := newFakeBase(t, "0000")
	fb.statusPollBodies = []string{"var status = 21;"} // "File not found!" - a failure code
	c := newFastTestClient(srv.URL, "0000")

	err := c.ReplacePhonebook(context.Background(), 0, []byte("x"))
	if err == nil {
		t.Fatal("ReplacePhonebook err = nil, want the delete's failure to propagate")
	}
	if len(fb.transfers) != 1 {
		t.Errorf("transfers = %+v, want exactly 1 (upload must not run after a failed delete)", fb.transfers)
	}
}

func TestUploadPhonebookRejectsNonRedirectResponse(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/settings_phonebook_transfer.html", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := newFastTestClient(srv.URL, "0000")
	err := c.UploadPhonebook(context.Background(), 0, []byte("x"))
	if err == nil {
		t.Fatal("UploadPhonebook err = nil, want an error for a non-303 response")
	}
	if !strings.Contains(err.Error(), "wasn't accepted") {
		t.Errorf("err = %v, want a message about the upload not being accepted", err)
	}
}
