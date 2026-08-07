package web

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/swenske/gigaset-directory/internal/store"
)

// ContactDeleteSource is the subset of *store.Store this file needs.
type ContactDeleteSource interface {
	GetContact(id int64) (store.Contact, error)
	DeleteContact(id int64) error
}

type confirmDeleteView struct {
	Contact store.Contact
}

// ContactDeleteHandler serves GET/POST /admin/contacts/{id}/delete
// (wrapped in auth.RequireAuth by routes.go). GET shows a confirmation
// page naming the contact; only POST actually deletes - deliberately no
// JS confirm() dependency, consistent with the strict CSP applied to
// every admin page (see routes.go).
type ContactDeleteHandler struct {
	Store ContactDeleteSource
	Log   *slog.Logger
}

func (h *ContactDeleteHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	switch r.Method {
	case http.MethodGet:
		c, err := h.Store.GetContact(id)
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			h.Log.Error("get contact failed", "error", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		render(w, "confirm_delete", confirmDeleteView{Contact: c})

	case http.MethodPost:
		if err := h.Store.DeleteContact(id); err != nil && !errors.Is(err, store.ErrNotFound) {
			h.Log.Error("delete contact failed", "error", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/admin", http.StatusSeeOther)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
