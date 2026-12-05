// Command gigaset-directory serves a Gigaset-compatible online phonebook:
// the phone-facing directory endpoint a Gigaset base station queries, and
// an authenticated admin UI for managing contacts. Protocol details are
// reverse-engineered, not spec-derived - see docs/protocol-notes.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/swenske/gigaset-directory/internal/auth"
	"github.com/swenske/gigaset-directory/internal/basesync"
	"github.com/swenske/gigaset-directory/internal/directory"
	"github.com/swenske/gigaset-directory/internal/store"
	"github.com/swenske/gigaset-directory/internal/web"
)

// basesyncAdapter satisfies web.BaseSyncClient: everything but Handsets
// is promoted as-is from the embedded *basesync.Client, since Login and
// UploadPhonebook's signatures already match. Handsets needs a small
// conversion because internal/web deliberately redeclares its own
// Handset type rather than importing internal/basesync's concrete type
// (see sync.go's doc comment) - Go interfaces require an exact method
// signature match, so this one method can't just be promoted too.
type basesyncAdapter struct{ *basesync.Client }

func (a basesyncAdapter) Handsets(ctx context.Context) ([]web.Handset, error) {
	hs, err := a.Client.Handsets(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]web.Handset, len(hs))
	for i, h := range hs {
		out[i] = web.Handset{Name: h.Name, Port: h.Port}
	}
	return out, nil
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		os.Exit(runHealthcheck(envOr("PHONEBOOK_LISTEN_ADDR", ":8080")))
	}

	if err := run(log); err != nil {
		log.Error("gigaset-directory exited with error", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	password := os.Getenv("PHONEBOOK_ADMIN_PASSWORD")
	if password == "" {
		return errors.New("PHONEBOOK_ADMIN_PASSWORD must be set - there is no other way to ever log in")
	}
	listenAddr := envOr("PHONEBOOK_LISTEN_ADDR", ":8080")
	dbPath := envOr("PHONEBOOK_DB_PATH", "/data/phonebook.db")
	directoryPath := envOr("PHONEBOOK_DIRECTORY_PATH", "/directory")

	directoryUser := os.Getenv("PHONEBOOK_DIRECTORY_BASIC_AUTH_USER")
	directoryPassword := os.Getenv("PHONEBOOK_DIRECTORY_BASIC_AUTH_PASSWORD")
	if (directoryUser == "") != (directoryPassword == "") {
		return errors.New("PHONEBOOK_DIRECTORY_BASIC_AUTH_USER and PHONEBOOK_DIRECTORY_BASIC_AUTH_PASSWORD must be set together, or not at all")
	}

	gigasetBaseURL := os.Getenv("PHONEBOOK_GIGASET_BASE_URL")
	gigasetBasePIN := os.Getenv("PHONEBOOK_GIGASET_BASE_PIN")
	if (gigasetBaseURL == "") != (gigasetBasePIN == "") {
		return errors.New("PHONEBOOK_GIGASET_BASE_URL and PHONEBOOK_GIGASET_BASE_PIN must be set together, or not at all")
	}
	// Left nil (a real nil interface, not a nil-but-typed *basesync.Client)
	// when unconfigured - web.Deps.Sync's nil-ness is exactly what
	// disables the "Synchroniser" button/route, and assigning a
	// nil-valued concrete pointer here instead would defeat that check
	// (an interface holding a nil pointer is not itself a nil interface).
	var syncClient web.BaseSyncClient
	if gigasetBaseURL != "" {
		bc := basesync.New(gigasetBaseURL, gigasetBasePIN)
		bc.Log = log
		syncClient = basesyncAdapter{bc}
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()
	st.CountryCode = strings.TrimLeft(os.Getenv("PHONEBOOK_COUNTRY_CODE"), "+0")

	sessions := auth.NewSessionStore()
	authenticator, err := auth.NewAuthenticator(password, sessions)
	if err != nil {
		return fmt.Errorf("init authenticator: %w", err)
	}

	webHandler := web.NewMux(web.Deps{
		Log:      log,
		Auth:     authenticator,
		Contacts: st,
		Forms:    st,
		Deletes:  st,
		Exports:  st,
		Sync:     syncClient,
		Healthz:  healthzHandler(st),
	})

	// The base station lives on the household LAN it's phoning home to
	// anyway, so Basic Auth on the directory endpoint is opt-in, not a
	// default - see PHONEBOOK_DIRECTORY_BASIC_AUTH_* in the README
	// before exposing this endpoint beyond that LAN.
	var directoryHandler http.Handler = &directory.Handler{Store: st, Log: log}
	if directoryUser != "" {
		directoryHandler = directory.RequireBasicAuth(directoryUser, directoryPassword, directoryHandler)
	}

	// The directory path is registered on its own, more specific pattern
	// on this outer mux; everything else (admin UI, static assets,
	// /healthz) falls through to webHandler's "/" subtree match.
	mux := http.NewServeMux()
	mux.Handle(directoryPath, directoryHandler)
	mux.Handle("/", webHandler)

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Bounds the login limiter's memory growth from IP churn over a long
	// uptime - it doesn't sweep itself on the hot path.
	sweepTicker := time.NewTicker(10 * time.Minute)
	defer sweepTicker.Stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-sweepTicker.C:
				authenticator.Sweep(time.Hour)
			}
		}
	}()

	serveErr := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", listenAddr, "directory_path", directoryPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	case err := <-serveErr:
		return err
	}
}

// healthzHandler checks the database is reachable, not just that the
// process is up - a stuck/corrupt SQLite file should fail the probe.
func healthzHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := st.DB().PingContext(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

// runHealthcheck backs the Dockerfile's HEALTHCHECK - distroless-static
// has no shell/curl, so the binary itself has to be able to self-check
// via a plain local HTTP request.
func runHealthcheck(listenAddr string) int {
	url := "http://127.0.0.1" + portOf(listenAddr) + "/healthz"
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// portOf extracts ":port" from a listen address like ":8080" or
// "0.0.0.0:8080" - the healthcheck always dials 127.0.0.1 regardless of
// what the server itself binds to.
func portOf(listenAddr string) string {
	for i := len(listenAddr) - 1; i >= 0; i-- {
		if listenAddr[i] == ':' {
			return listenAddr[i:]
		}
	}
	return ":8080"
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
