package web

import "net/http"

// sessionChecker is the one auth.Authenticator method this file needs -
// a narrow, consumer-defined interface so this package doesn't have to
// import internal/auth just for this handler (routes.go, which wires
// everything together, does import it directly).
type sessionChecker interface {
	LoggedIn(r *http.Request) bool
}

// LoginPageHandler serves GET /admin/login - the form itself. Submission
// (POST /admin/login) is handled entirely by auth.Authenticator.Login;
// this package never verifies a password, only renders.
type LoginPageHandler struct {
	Auth sessionChecker
}

func (h *LoginPageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Auth.LoggedIn(r) {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	render(w, "login", struct{ Error bool }{Error: r.URL.Query().Get("error") != ""})
}
