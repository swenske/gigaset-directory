package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/swenske/gigaset-directory/internal/vcard"
)

// BaseSyncClient is the subset of *basesync.Client this file needs, kept
// narrow (this package never imports internal/basesync's concrete type)
// per the same convention every other file in this package already
// follows for *store.Store.
type BaseSyncClient interface {
	Login(ctx context.Context) error
	Handsets(ctx context.Context) ([]Handset, error)
	UploadPhonebook(ctx context.Context, port int, vcf []byte) error
}

// Handset mirrors basesync.Handset - redeclared here rather than
// imported so this file's only coupling to internal/basesync is the
// BaseSyncClient interface above, not any of its concrete types either.
type Handset struct {
	Name string
	Port int
}

// SyncHandler serves POST /admin/sync-handsets (wrapped in
// auth.RequireAuth by routes.go): pushes every contact to each
// registered handset's local phonebook via the base station's own admin
// interface (internal/basesync) - see docs/basesync-notes.md, including
// its data-loss-risk warning about replace-vs-merge behavior that isn't
// yet confirmed.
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
		return
	}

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
		logf("%s : transfert en cours...", hs.Name)
		if err := h.Sync.UploadPhonebook(ctx, hs.Port, vcf); err != nil {
			h.Log.Error("basesync upload failed", "handset", hs.Name, "port", hs.Port, "error", err)
			logf("%s : échec (%v)", hs.Name, err)
			continue
		}
		logf("%s : terminé", hs.Name)
	}

	logf("Terminé.")
}
