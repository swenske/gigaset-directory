package web_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/swenske/gigaset-directory/internal/auth"
	"github.com/swenske/gigaset-directory/internal/store"
	"github.com/swenske/gigaset-directory/internal/web"
)

const testPassword = "s3cret-test-password"

// newTestServer wires a real store + auth + web.NewMux together (the
// same way main.go does) and serves it over httptest - integration
// coverage for routing/auth/store working together, not a
// handler-in-isolation unit test.
func newTestServer(t *testing.T) (*httptest.Server, *http.Client) {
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
		Healthz:  func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) },
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	client := &http.Client{Jar: jar}
	return srv, client
}

func login(t *testing.T, srv *httptest.Server, client *http.Client, password string) *http.Response {
	t.Helper()
	resp, err := client.PostForm(srv.URL+"/admin/login", url.Values{"password": {password}})
	if err != nil {
		t.Fatalf("login POST: %v", err)
	}
	return resp
}

func TestAdminRedirectsToLoginWhenUnauthenticated(t *testing.T) {
	srv, client := newTestServer(t)

	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := client.Get(srv.URL + "/admin")
	if err != nil {
		t.Fatalf("GET /admin: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusSeeOther)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/login" {
		t.Errorf("Location = %q, want /admin/login", loc)
	}
}

func TestLoginWrongPasswordShowsError(t *testing.T) {
	srv, client := newTestServer(t)
	resp := login(t, srv, client, "wrong-password")
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "Incorrect password") {
		t.Errorf("body doesn't mention the login error: %s", body)
	}
}

func TestCreateEditDeleteContactFlow(t *testing.T) {
	srv, client := newTestServer(t)
	if resp := login(t, srv, client, testPassword); resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("login failed: %d", resp.StatusCode)
	} else {
		resp.Body.Close()
	}

	// Create.
	createResp, err := client.PostForm(srv.URL+"/admin/contacts/new", url.Values{
		"first_name":   {"Sebastien"},
		"last_name":    {"Wenske"},
		"number_type":  {"mobile", "home"},
		"number_value": {"0614360316", "0123456789"},
	})
	if err != nil {
		t.Fatalf("create POST: %v", err)
	}
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusOK {
		t.Fatalf("create status = %d, want 200 (after redirect)", createResp.StatusCode)
	}

	// List shows it.
	listResp, err := client.Get(srv.URL + "/admin")
	if err != nil {
		t.Fatalf("GET /admin: %v", err)
	}
	listBody, _ := io.ReadAll(listResp.Body)
	listResp.Body.Close()
	if !strings.Contains(string(listBody), "Wenske") || !strings.Contains(string(listBody), "0614360316") {
		t.Fatalf("contact list is missing the created contact: %s", listBody)
	}

	id := extractContactID(t, string(listBody))

	// Edit.
	editResp, err := client.PostForm(srv.URL+"/admin/contacts/"+id+"/edit", url.Values{
		"first_name":   {"Sebastien"},
		"last_name":    {"Wenske-Updated"},
		"number_type":  {"mobile"},
		"number_value": {"0699999999"},
	})
	if err != nil {
		t.Fatalf("edit POST: %v", err)
	}
	editResp.Body.Close()
	if editResp.StatusCode != http.StatusOK {
		t.Fatalf("edit status = %d, want 200 (after redirect)", editResp.StatusCode)
	}

	listResp2, err := client.Get(srv.URL + "/admin")
	if err != nil {
		t.Fatalf("GET /admin after edit: %v", err)
	}
	listBody2, _ := io.ReadAll(listResp2.Body)
	listResp2.Body.Close()
	if !strings.Contains(string(listBody2), "Wenske-Updated") {
		t.Fatalf("edit didn't take effect: %s", listBody2)
	}
	if strings.Contains(string(listBody2), "0614360316") {
		t.Errorf("old number still present after edit replaced it")
	}

	// Delete: GET confirm page, then POST to actually delete.
	confirmResp, err := client.Get(srv.URL + "/admin/contacts/" + id + "/delete")
	if err != nil {
		t.Fatalf("GET delete confirm: %v", err)
	}
	confirmBody, _ := io.ReadAll(confirmResp.Body)
	confirmResp.Body.Close()
	if !strings.Contains(string(confirmBody), "Wenske-Updated") {
		t.Fatalf("delete confirm page doesn't name the contact: %s", confirmBody)
	}

	deleteResp, err := client.PostForm(srv.URL+"/admin/contacts/"+id+"/delete", nil)
	if err != nil {
		t.Fatalf("delete POST: %v", err)
	}
	deleteResp.Body.Close()

	finalResp, err := client.Get(srv.URL + "/admin")
	if err != nil {
		t.Fatalf("GET /admin after delete: %v", err)
	}
	finalBody, _ := io.ReadAll(finalResp.Body)
	finalResp.Body.Close()
	if strings.Contains(string(finalBody), "Wenske-Updated") {
		t.Errorf("contact still listed after delete: %s", finalBody)
	}
}

func TestSearchFiltersContacts(t *testing.T) {
	srv, client := newTestServer(t)
	if resp := login(t, srv, client, testPassword); resp != nil {
		resp.Body.Close()
	}

	for _, c := range []struct{ first, last string }{
		{"Sebastien", "Wenske"},
		{"Delphine", "Wenske"},
		{"Bob", "Martin"},
	} {
		resp, err := client.PostForm(srv.URL+"/admin/contacts/new", url.Values{
			"first_name": {c.first}, "last_name": {c.last},
		})
		if err != nil {
			t.Fatalf("create POST: %v", err)
		}
		resp.Body.Close()
	}

	resp, err := client.Get(srv.URL + "/admin?q=martin")
	if err != nil {
		t.Fatalf("GET /admin?q=martin: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "Martin") {
		t.Errorf("search results missing Martin: %s", body)
	}
	if strings.Contains(string(body), "Wenske") {
		t.Errorf("search for 'martin' unexpectedly matched Wenske contacts: %s", body)
	}
}

// extractContactID pulls the numeric id out of an "/admin/contacts/<id>/edit"
// link in the given HTML - avoids a second, separate store lookup just to
// learn what id the create call produced. The page also has a static
// "/admin/contacts/new" link ("new" isn't numeric) that must be skipped
// rather than matched.
func extractContactID(t *testing.T, html string) string {
	t.Helper()
	const marker = "/admin/contacts/"
	for search := html; ; {
		i := strings.Index(search, marker)
		if i == -1 {
			t.Fatalf("no numeric %q link found in: %s", marker, html)
		}
		rest := search[i+len(marker):]
		end := strings.IndexByte(rest, '/')
		if end == -1 {
			t.Fatalf("malformed contact link in: %s", html)
		}
		id := rest[:end]
		if id != "" && isDigits(id) {
			return id
		}
		search = rest // keep looking past this non-numeric match ("new")
	}
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
