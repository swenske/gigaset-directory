package directory

import (
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/swenske/gigaset-directory/internal/store"
)

func newTestHandler(t *testing.T) (*Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &Handler{Store: st, Log: log}, st
}

func doRequest(t *testing.T, h http.Handler, rawQuery string) (*httptest.ResponseRecorder, listResponse) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/directory?"+rawQuery, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if ct := rec.Header().Get("Content-Type"); ct != "text/xml; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/xml; charset=utf-8", ct)
	}
	var decoded listResponse
	if err := xml.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("response isn't well-formed XML: %v\n%s", err, rec.Body.String())
	}
	return rec, decoded
}

// The raw queries below are captured verbatim (query-string form) from a
// real Gigaset C530 IP base station - see docs/protocol-notes.md.

func TestReverseLookup_RealCapturedQuery_Found(t *testing.T) {
	h, st := newTestHandler(t)
	if _, err := st.CreateContact(store.Contact{
		FirstName: "Test",
		LastName:  "Caller",
		Numbers:   []store.Number{{Type: "mobile", Value: "0614360316"}},
	}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	rawQuery := "command=get_list&type=pb&fn=*&ln=*&ct=*&st=*&hm=0614360316&nr=*&mb=*&fx=*&sip=*&zc=*&em=*&in=*&bp=*&lang=9&first=1&count=1&mac=7C2F80A86924&reqsrc=auto&handsetid=02B6BB023A&limit=2048"
	_, decoded := doRequest(t, h, rawQuery)

	if decoded.Total != 1 || len(decoded.Entries) != 1 {
		t.Fatalf("decoded = %+v, want exactly 1 entry", decoded)
	}
	if decoded.Entries[0].FirstName != "Test" || decoded.Entries[0].LastName != "Caller" {
		t.Errorf("entry = %+v, want Test Caller", decoded.Entries[0])
	}
}

func TestReverseLookup_UnknownNumber_EmptyResult(t *testing.T) {
	h, _ := newTestHandler(t)

	rawQuery := "command=get_list&type=pb&fn=*&ln=*&hm=0699999999&first=1&count=1&reqsrc=auto"
	_, decoded := doRequest(t, h, rawQuery)

	if decoded.Total != 0 || len(decoded.Entries) != 0 {
		t.Errorf("decoded = %+v, want an empty result for an unknown number", decoded)
	}
}

func TestSearch_RealCapturedQuery_PrefixMatch(t *testing.T) {
	h, st := newTestHandler(t)
	for _, c := range []store.Contact{
		{FirstName: "Alice", LastName: "Testerman"},
		{FirstName: "Bob", LastName: "Martin"},
	} {
		if _, err := st.CreateContact(c); err != nil {
			t.Fatalf("CreateContact: %v", err)
		}
	}

	// Real capture: searching name="Test" city="Test" from the handset's
	// White Pages search form sends ln=Test* (trailing "*" = prefix
	// match intent - see docs/protocol-notes.md).
	rawQuery := "command=get_list&type=pb&fn=*&ln=Test*&ct=Test*&st=*&hm=*&nr=*&mb=*&fx=*&sip=*&zc=*&em=*&in=*&bp=*&lang=9&first=1&count=16&mac=7C2F80A86924&reqsrc=user&limit=2048"
	_, decoded := doRequest(t, h, rawQuery)

	if decoded.Total != 1 || len(decoded.Entries) != 1 {
		t.Fatalf("decoded = %+v, want exactly 1 entry (Testerman, not Martin)", decoded)
	}
	if decoded.Entries[0].LastName != "Testerman" {
		t.Errorf("matched %+v, want Testerman", decoded.Entries[0])
	}
}

func TestBrowse_AllWildcards_ReturnsEveryContact(t *testing.T) {
	h, st := newTestHandler(t)
	for _, c := range []store.Contact{
		{FirstName: "Alice", LastName: "A"},
		{FirstName: "Bob", LastName: "B"},
		{FirstName: "Carol", LastName: "C"},
	} {
		if _, err := st.CreateContact(c); err != nil {
			t.Fatalf("CreateContact: %v", err)
		}
	}

	rawQuery := "command=get_list&type=pb&fn=*&ln=*&ct=*&hm=*&first=1&count=50&reqsrc=user"
	_, decoded := doRequest(t, h, rawQuery)

	if decoded.Total != 3 || len(decoded.Entries) != 3 {
		t.Fatalf("decoded = %+v, want all 3 contacts", decoded)
	}
}

func TestPagination_WindowsResults(t *testing.T) {
	h, st := newTestHandler(t)
	for _, name := range []string{"A", "B", "C", "D", "E"} {
		if _, err := st.CreateContact(store.Contact{FirstName: name, LastName: name}); err != nil {
			t.Fatalf("CreateContact: %v", err)
		}
	}

	_, decoded := doRequest(t, h, "command=get_list&type=pb&ln=*&hm=*&first=2&count=2")

	if decoded.Total != 5 {
		t.Errorf("Total = %d, want 5 (the full result count, not the page size)", decoded.Total)
	}
	if decoded.First != 2 || decoded.Last != 3 {
		t.Errorf("First/Last = %d/%d, want 2/3", decoded.First, decoded.Last)
	}
	if len(decoded.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(decoded.Entries))
	}
}

func TestPagination_FirstBeyondResults_EmptyPage(t *testing.T) {
	h, st := newTestHandler(t)
	if _, err := st.CreateContact(store.Contact{FirstName: "Only", LastName: "One"}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	_, decoded := doRequest(t, h, "command=get_list&type=pb&ln=*&hm=*&first=99&count=10")

	if len(decoded.Entries) != 0 {
		t.Errorf("Entries = %+v, want none (first is past the end)", decoded.Entries)
	}
	if decoded.Total != 1 {
		t.Errorf("Total = %d, want 1 (still reports the real total)", decoded.Total)
	}
}

func TestRequireBasicAuth(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	protected := RequireBasicAuth("admin", "s3cret", inner)

	t.Run("no credentials", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/directory", nil)
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("wrong password", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/directory", nil)
		req.SetBasicAuth("admin", "wrong")
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("correct credentials", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/directory", nil)
		req.SetBasicAuth("admin", "s3cret")
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want 200", rec.Code)
		}
	})
}
