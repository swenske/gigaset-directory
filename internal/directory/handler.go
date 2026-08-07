package directory

import (
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/swenske/gigaset-directory/internal/store"
)

// ContactSource is the subset of *store.Store this file needs.
type ContactSource interface {
	ListContacts() ([]store.Contact, error)
	SearchContacts(query string) ([]store.Contact, error)
	FindByNumber(number string) (store.Contact, bool, error)
}

// Handler serves the Gigaset base station's online-directory queries -
// reverse caller-ID lookup, name search, and full browse, all as
// GET ?command=get_list&... requests distinguished only by which fields
// are wildcarded, per docs/protocol-notes.md. Mount at whatever path the
// base station's "Server address" is configured to (PHONEBOOK_DIRECTORY_PATH).
type Handler struct {
	Store ContactSource
	Log   *slog.Logger
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	command := q.Get("command")
	if command == "" {
		command = "get_list"
	}

	var (
		contacts []store.Contact
		err      error
		mode     string
	)

	switch {
	case isFilled(q.Get("hm")):
		mode = "reverse_lookup"
		var c store.Contact
		var found bool
		c, found, err = h.Store.FindByNumber(q.Get("hm"))
		if found {
			contacts = []store.Contact{c}
		}

	case isFilled(q.Get("ln")):
		mode = "search"
		// The base sends a trailing "*" to mean "starts with" (see
		// docs/protocol-notes.md); SearchContacts does a substring
		// match, a harmless superset of that. The "*" itself must be
		// stripped first or it would be searched for as a literal
		// character, matching nothing.
		contacts, err = h.Store.SearchContacts(strings.TrimSuffix(q.Get("ln"), "*"))

	default:
		mode = "browse"
		contacts, err = h.Store.ListContacts()
	}

	// Logged unconditionally, not just on error: this is the only
	// endpoint with no human watching a browser, so a request/result
	// log line is often the only way to tell whether a base station's
	// query even arrived and what this server made of it.
	h.Log.Info("directory request", "mode", mode, "reqsrc", q.Get("reqsrc"), "raw_query", r.URL.RawQuery, "results", len(contacts), "error", err)

	if err != nil {
		writeError(w, command, 1, "internal error")
		return
	}

	first, count := paginationParams(q)
	page, pFirst, pLast := paginate(contacts, first, count)
	writeList(w, marshalList(page, command, len(contacts), pFirst, pLast))
}

// isFilled reports whether a request field carries a real value rather
// than the protocol's "unused" wildcard.
func isFilled(v string) bool {
	return v != "" && v != "*"
}

// paginationParams reads the base station's 1-indexed "first" and
// "count" query params, defaulting to a full first page if absent or
// invalid - malformed pagination shouldn't turn into an error response,
// just the most reasonable default.
func paginationParams(q url.Values) (first, count int) {
	first = intParam(q, "first", 1)
	if first < 1 {
		first = 1
	}
	count = intParam(q, "count", 50)
	if count < 1 {
		count = 50
	}
	return first, count
}

func intParam(q url.Values, key string, def int) int {
	vals, ok := q[key]
	if !ok || len(vals) == 0 {
		return def
	}
	n, err := strconv.Atoi(vals[0])
	if err != nil {
		return def
	}
	return n
}

// paginate slices contacts to the requested 1-indexed [first, first+count)
// window, returning the page plus the 1-indexed first/last of what's
// actually returned (0/0 if the page is empty) for the response's
// first/last attributes.
func paginate(contacts []store.Contact, first, count int) (page []store.Contact, pFirst, pLast int) {
	total := len(contacts)
	if total == 0 || first > total {
		return nil, 0, 0
	}
	start := first - 1
	end := start + count
	if end > total {
		end = total
	}
	page = contacts[start:end]
	return page, first, first + len(page) - 1
}

func writeList(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, command string, errorID int, message string) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK) // the base station expects XML back, not an HTTP error page
	_, _ = w.Write(marshalError(command, errorID, message))
}
