package web

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/swenske/gigaset-directory/internal/store"
)

// ContactFormSource is the subset of *store.Store this file needs.
type ContactFormSource interface {
	GetContact(id int64) (store.Contact, error)
	CreateContact(c store.Contact) (int64, error)
	UpdateContact(c store.Contact) error
}

// NumberTypes drives the form's type <select> - exported so routes.go
// (or a future test) can see exactly what the UI offers without
// reaching into store's own validTypes.
var NumberTypes = []string{"mobile", "home", "work", "fax"}

type contactFormView struct {
	Contact store.Contact
	Editing bool
	FormErr string
}

// ContactFormHandler serves both GET/POST /admin/contacts/new and
// GET/POST /admin/contacts/{id}/edit (wrapped in auth.RequireAuth by
// routes.go) - the same template renders both, keyed by Editing.
type ContactFormHandler struct {
	Store ContactFormSource
	Log   *slog.Logger
}

func (h *ContactFormHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	editing := idStr != ""

	var id int64
	if editing {
		var err error
		id, err = strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}

	switch r.Method {
	case http.MethodGet:
		h.serveForm(w, r, id, editing, "")
	case http.MethodPost:
		h.submitForm(w, r, id, editing)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *ContactFormHandler) serveForm(w http.ResponseWriter, r *http.Request, id int64, editing bool, formErr string) {
	c := store.Contact{}
	if editing {
		var err error
		c, err = h.Store.GetContact(id)
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			h.Log.Error("get contact failed", "error", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	// New contacts start with a few blank rows so the form doesn't open
	// looking empty - the JS "add another number" button (see
	// static/contact_form.js) only needs to handle growing past this.
	for len(c.Numbers) < 3 {
		c.Numbers = append(c.Numbers, store.Number{Type: "mobile"})
	}

	render(w, "contact_form", contactFormView{Contact: c, Editing: editing, FormErr: formErr})
}

func (h *ContactFormHandler) submitForm(w http.ResponseWriter, r *http.Request, id int64, editing bool) {
	if err := r.ParseForm(); err != nil {
		h.serveForm(w, r, id, editing, "Could not read the submitted form.")
		return
	}

	c := store.Contact{
		ID:        id,
		FirstName: strings.TrimSpace(r.PostForm.Get("first_name")),
		LastName:  strings.TrimSpace(r.PostForm.Get("last_name")),
		Numbers:   parseNumbers(r.PostForm["number_type"], r.PostForm["number_value"]),
	}

	if c.FirstName == "" && c.LastName == "" {
		h.serveForm(w, r, id, editing, "Enter at least a first or last name.")
		return
	}

	var err error
	if editing {
		err = h.Store.UpdateContact(c)
	} else {
		_, err = h.Store.CreateContact(c)
	}
	if err != nil {
		h.Log.Error("save contact failed", "error", err, "editing", editing)
		h.serveForm(w, r, id, editing, "Could not save the contact.")
		return
	}

	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// parseNumbers zips the form's parallel number_type[]/number_value[]
// fields back into Numbers, silently dropping any row whose type isn't
// one this UI offers - the only way to submit an unlisted type is by
// tampering with the request, and there's nothing useful to tell an
// attacker in that case.
func parseNumbers(types, values []string) []store.Number {
	var numbers []store.Number
	for i := 0; i < len(types) && i < len(values); i++ {
		if !store.ValidType(types[i]) {
			continue
		}
		numbers = append(numbers, store.Number{Type: types[i], Value: strings.TrimSpace(values[i])})
	}
	return numbers
}
