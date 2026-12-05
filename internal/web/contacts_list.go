package web

import (
	"log/slog"
	"net/http"

	"github.com/swenske/gigaset-directory/internal/store"
)

// ContactSource is the subset of *store.Store this file needs, kept
// narrow so this package never imports store's concrete type directly
// (routes.go is the one file that wires the concrete *store.Store in).
type ContactSource interface {
	ListContacts() ([]store.Contact, error)
	SearchContacts(query string) ([]store.Contact, error)
}

type contactsListView struct {
	Contacts []store.Contact
	Query    string
	// SyncEnabled shows/hides the "Sync handsets" button: true only when
	// main.go was given both PHONEBOOK_GIGASET_BASE_URL and
	// PHONEBOOK_GIGASET_BASE_PIN. No dead button that always errors when
	// the feature isn't configured.
	SyncEnabled bool
}

// ContactsListHandler serves GET /admin (wrapped in auth.RequireAuth by
// routes.go) - the contact list, optionally filtered by ?q=.
type ContactsListHandler struct {
	Store       ContactSource
	Log         *slog.Logger
	SyncEnabled bool
}

func (h *ContactsListHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")

	var (
		contacts []store.Contact
		err      error
	)
	if query != "" {
		contacts, err = h.Store.SearchContacts(query)
	} else {
		contacts, err = h.Store.ListContacts()
	}
	if err != nil {
		h.Log.Error("list/search contacts failed", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	render(w, "contacts_list", contactsListView{Contacts: contacts, Query: query, SyncEnabled: h.SyncEnabled})
}
