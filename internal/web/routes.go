package web

import (
	"log/slog"
	"net/http"
	"time"
)

// Deps bundles everything NewMux needs to assemble the full route tree.
type Deps struct {
	Log      *slog.Logger
	Auth     authenticator
	Contacts ContactSource
	Forms    ContactFormSource
	Deletes  ContactDeleteSource
	Exports  ContactExportSource
	Sync     BaseSyncClient // nil if base-sync isn't configured (see main.go)
	Healthz  http.HandlerFunc
}

// authenticator is every method routes.go needs from *auth.Authenticator -
// kept here (rather than importing internal/auth's concrete type
// directly into Deps) so this package's only coupling to auth is this
// one narrow interface; main.go passes the real *auth.Authenticator in,
// which satisfies it.
type authenticator interface {
	sessionChecker
	Login(w http.ResponseWriter, r *http.Request)
	Logout(w http.ResponseWriter, r *http.Request)
	RequireAuth(next http.Handler) http.Handler
}

// NewMux builds the complete HTTP handler: static assets, health check,
// admin login/logout, and the contact list/add/edit/delete pages.
func NewMux(d Deps) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	})
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(staticFS())))
	mux.HandleFunc("GET /healthz", d.Healthz)

	mux.Handle("GET /admin/login", &LoginPageHandler{Auth: d.Auth})
	mux.HandleFunc("POST /admin/login", d.Auth.Login)
	mux.HandleFunc("POST /admin/logout", d.Auth.Logout)

	mux.Handle("GET /admin", d.Auth.RequireAuth(&ContactsListHandler{
		Store: d.Contacts, Log: d.Log, SyncEnabled: d.Sync != nil,
	}))

	form := d.Auth.RequireAuth(&ContactFormHandler{Store: d.Forms, Log: d.Log})
	mux.Handle("GET /admin/contacts/new", form)
	mux.Handle("POST /admin/contacts/new", form)
	mux.Handle("GET /admin/contacts/{id}/edit", form)
	mux.Handle("POST /admin/contacts/{id}/edit", form)

	del := d.Auth.RequireAuth(&ContactDeleteHandler{Store: d.Deletes, Log: d.Log})
	mux.Handle("GET /admin/contacts/{id}/delete", del)
	mux.Handle("POST /admin/contacts/{id}/delete", del)

	mux.Handle("GET /admin/contacts/export.vcf",
		d.Auth.RequireAuth(&ContactExportHandler{Store: d.Exports, Log: d.Log}))

	mux.Handle("POST /admin/sync-handsets",
		d.Auth.RequireAuth(&SyncHandler{Store: d.Exports, Sync: d.Sync, Log: d.Log}))

	return withMiddleware(mux, d.Log)
}

// withMiddleware adds a strict CSP (safe given zero CDN dependencies;
// the one inline script is a nonce-free <template>-cloning snippet with
// no dynamic content, so 'unsafe-inline' isn't needed for it either -
// see static/contact_form.js, loaded as an external file instead) and
// request logging that never includes the client's IP address, since
// this is a household tool with no operational need to retain that.
func withMiddleware(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'self'; frame-ancestors 'none'")

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status,
			"duration", time.Since(start))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (rec *statusRecorder) WriteHeader(status int) {
	rec.status = status
	rec.ResponseWriter.WriteHeader(status)
}

// Flush lets SyncHandler's streamed, incrementally-flushed response pass
// through this wrapper - without it, a type assertion for http.Flusher
// on the ResponseWriter SyncHandler receives (always a *statusRecorder,
// since withMiddleware wraps every request) would silently fail and the
// sync modal's progress would only ever arrive as one final chunk.
func (rec *statusRecorder) Flush() {
	if f, ok := rec.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
