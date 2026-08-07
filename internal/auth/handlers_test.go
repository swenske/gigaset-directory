package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func newTestAuthenticator(t *testing.T) *Authenticator {
	t.Helper()
	a, err := NewAuthenticator("s3cret", NewSessionStore())
	if err != nil {
		t.Fatalf("NewAuthenticator: %v", err)
	}
	return a
}

func loginRequest(password string) *http.Request {
	form := url.Values{"password": {password}}
	req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "203.0.113.1:12345"
	return req
}

func TestLoginSuccessSetsSessionCookie(t *testing.T) {
	a := newTestAuthenticator(t)
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest("s3cret"))

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if loc := rec.Header().Get("Location"); loc != "/admin" {
		t.Errorf("redirect Location = %q, want /admin", loc)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != cookieName || cookies[0].Value == "" {
		t.Fatalf("cookies = %+v, want one non-empty %s cookie", cookies, cookieName)
	}
	if !cookies[0].HttpOnly {
		t.Error("session cookie is not HttpOnly")
	}
}

func TestLoginWrongPasswordRedirectsWithError(t *testing.T) {
	a := newTestAuthenticator(t)
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest("wrong"))

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if loc := rec.Header().Get("Location"); loc != "/admin/login?error=1" {
		t.Errorf("redirect Location = %q, want /admin/login?error=1", loc)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Error("a session cookie was set despite a wrong password")
	}
}

func TestLoginRateLimited(t *testing.T) {
	a := newTestAuthenticator(t)

	// Exhaust the 5-attempt burst budget with wrong passwords.
	for i := 0; i < 5; i++ {
		rec := httptest.NewRecorder()
		a.Login(rec, loginRequest("wrong"))
	}

	// The 6th attempt, even with the CORRECT password, must be refused
	// by the limiter before the password is even checked.
	rec := httptest.NewRecorder()
	a.Login(rec, loginRequest("s3cret"))
	if len(rec.Result().Cookies()) != 0 {
		t.Error("rate-limited login attempt still succeeded")
	}
}

func TestLogoutClearsSession(t *testing.T) {
	a := newTestAuthenticator(t)

	loginRec := httptest.NewRecorder()
	a.Login(loginRec, loginRequest("s3cret"))
	token := loginRec.Result().Cookies()[0].Value

	req := httptest.NewRequest(http.MethodPost, "/admin/logout", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	rec := httptest.NewRecorder()
	a.Logout(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if a.sessions.Valid(token) {
		t.Error("session still valid after Logout")
	}
}

func TestRequireAuthRedirectsWithoutSession(t *testing.T) {
	a := newTestAuthenticator(t)
	called := false
	protected := a.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, req)

	if called {
		t.Error("protected handler was called without a valid session")
	}
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if loc := rec.Header().Get("Location"); loc != "/admin/login" {
		t.Errorf("redirect Location = %q, want /admin/login", loc)
	}
}

func TestRequireAuthAllowsValidSession(t *testing.T) {
	a := newTestAuthenticator(t)
	called := false
	protected := a.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))

	loginRec := httptest.NewRecorder()
	a.Login(loginRec, loginRequest("s3cret"))
	token := loginRec.Result().Cookies()[0].Value

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, req)

	if !called {
		t.Error("protected handler was not called with a valid session")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestLoggedIn(t *testing.T) {
	a := newTestAuthenticator(t)

	req := httptest.NewRequest(http.MethodGet, "/admin/login", nil)
	if a.LoggedIn(req) {
		t.Error("LoggedIn = true with no cookie at all")
	}

	loginRec := httptest.NewRecorder()
	a.Login(loginRec, loginRequest("s3cret"))
	token := loginRec.Result().Cookies()[0].Value

	req2 := httptest.NewRequest(http.MethodGet, "/admin/login", nil)
	req2.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	if !a.LoggedIn(req2) {
		t.Error("LoggedIn = false with a valid session cookie")
	}
}
