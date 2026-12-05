package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/swenske/gigaset-directory/internal/vcard"
)

// BaseSyncClient is the subset of *basesync.Client this file needs, kept
// narrow (this package never imports internal/basesync's concrete type)
// per the same convention every other file in this package already
// follows for *store.Store.
type BaseSyncClient interface {
	Login(ctx context.Context) error
	Logout(ctx context.Context) error
	Handsets(ctx context.Context) ([]Handset, error)
	ReplacePhonebook(ctx context.Context, port int, vcf []byte) error
}

// Handset mirrors basesync.Handset - redeclared here rather than
// imported so this file's only coupling to internal/basesync is the
// BaseSyncClient interface above, not any of its concrete types either.
type Handset struct {
	Name string
	Port int
}

// SyncHandler serves POST /admin/sync-handsets (wrapped in
// auth.RequireAuth by routes.go): wipes and replaces each registered
// handset's local phonebook with the current contact list, via the base
// station's own admin interface (internal/basesync) - see
// docs/basesync-notes.md. This is deliberately destructive: any contact
// added directly on a handset and not present in this app is erased on
// every sync, in exchange for a deleted-in-the-app contact actually
// disappearing from the handset too (a plain upload only merges and can
// never remove anything - see docs/basesync-notes.md's "upload merges"
// section for why that was the original, safer default).
//
// The whole login->discover->upload-per-handset sequence runs
// synchronously inside this request, writing one plain-text progress
// line at a time and flushing after each - no WebSocket/SSE/background
// job needed, just a streamed response the admin UI's modal reads
// incrementally (see static/sync_modal.js). A fatal error (e.g. login
// fails) is logged and ends the stream early rather than trying every
// handset regardless.
type SyncHandler struct {
	Store ContactExportSource
	Sync  BaseSyncClient // nil if base-sync isn't configured
	Log   *slog.Logger
}

func (h *SyncHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	flusher, _ := w.(http.Flusher)
	logf := func(format string, args ...any) {
		fmt.Fprintf(w, format+"\n", args...)
		if flusher != nil {
			flusher.Flush()
		}
	}

	if h.Sync == nil {
		logf("La synchronisation avec la base n'est pas configurée.")
		return
	}

	ctx := r.Context()

	logf("Connexion à la base...")
	if err := h.Sync.Login(ctx); err != nil {
		h.Log.Error("basesync login failed", "error", err)
		logf("Échec de la connexion : %v", err)
		logf("Si l'interface web de la base est ouverte dans un navigateur, déconnectez-vous ; sinon attendez environ 10 minutes que la base libère la session, puis réessayez.")
		return
	}
	// Always release the base's single admin session afterwards, also when
	// a later step fails or the browser disconnects mid-sync - otherwise
	// the session blocks every other login (including the base's own web
	// UI and this app after a restart) until the base's ~10-minute idle
	// timeout. WithoutCancel: a closed browser tab cancels ctx, but the
	// logout must still go out.
	defer func() {
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := h.Sync.Logout(lctx); err != nil {
			h.Log.Warn("basesync logout failed", "error", err)
		}
	}()

	handsets, err := h.Sync.Handsets(ctx)
	if err != nil {
		h.Log.Error("basesync handset discovery failed", "error", err)
		logf("Impossible de récupérer la liste des combinés : %v", err)
		return
	}
	if len(handsets) == 0 {
		logf("Aucun combiné trouvé sur la base.")
		return
	}
	names := make([]string, len(handsets))
	for i, hs := range handsets {
		names[i] = hs.Name
	}
	logf("%d combinés trouvés : %s", len(handsets), strings.Join(names, ", "))

	contacts, err := h.Store.ListContacts()
	if err != nil {
		h.Log.Error("list contacts for sync failed", "error", err)
		logf("Impossible de charger les contacts : %v", err)
		return
	}
	vcf := vcard.Encode(contacts)

	for _, hs := range handsets {
		logf("%s : suppression du répertoire puis transfert en cours...", hs.Name)
		if err := h.Sync.ReplacePhonebook(ctx, hs.Port, vcf); err != nil {
			h.Log.Error("basesync replace failed", "handset", hs.Name, "port", hs.Port, "error", err)
			logf("%s : échec (%v)", hs.Name, err)
			continue
		}
		logf("%s : terminé", hs.Name)
	}

	logf("Terminé.")
}
