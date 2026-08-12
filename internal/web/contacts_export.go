package web

import (
	"log/slog"
	"net/http"

	"github.com/swenske/gigaset-directory/internal/store"
	"github.com/swenske/gigaset-directory/internal/vcard"
)

// ContactExportSource is the subset of *store.Store this file needs.
type ContactExportSource interface {
	ListContacts() ([]store.Contact, error)
}

// ContactExportHandler serves GET /admin/contacts/export.vcf (wrapped in
// auth.RequireAuth by routes.go): a vCard 2.1 download of every contact,
// for manually uploading via the Gigaset base station's own
// settings_phonebook_transfer.html page. See docs/vcard-notes.md.
type ContactExportHandler struct {
	Store ContactExportSource
	Log   *slog.Logger
}

func (h *ContactExportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	contacts, err := h.Store.ListContacts()
	if err != nil {
		h.Log.Error("list contacts for export failed", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/vcard; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="contacts.vcf"`)
	_, _ = w.Write(vcard.Encode(contacts))
}
