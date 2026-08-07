package directory

import (
	"crypto/subtle"
	"net/http"
)

// RequireBasicAuth wraps next with HTTP Basic Auth, checked with
// constant-time comparisons (mirrors internal/auth's care for the admin
// password, even though this is a deliberately separate credential
// space - see main.go for why it's off by default). Any failure - no
// credentials, wrong user, wrong password - gets a 401 with a
// WWW-Authenticate challenge, not the XML error shape used elsewhere in
// this package, since this is HTTP-layer auth, not a directory protocol
// concern the base station's XML parsing needs to understand.
func RequireBasicAuth(user, password string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPassword, ok := r.BasicAuth()
		if !ok || !constantTimeEqual(gotUser, user) || !constantTimeEqual(gotPassword, password) {
			w.Header().Set("WWW-Authenticate", `Basic realm="gigaset-directory"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
