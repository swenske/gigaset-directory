package directory

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/swenske/gigaset-directory/internal/store"
)

func TestContactToEntryMapsFieldsByType(t *testing.T) {
	c := store.Contact{
		ID:        7,
		FirstName: "Sebastien",
		LastName:  "Wenske",
		Numbers: []store.Number{
			{Type: "mobile", Value: "0614360316"},
			{Type: "home", Value: "0123456789"},
			{Type: "work", Value: "0198765432"},
			{Type: "fax", Value: "0100000000"},
		},
	}
	e := contactToEntry(c)

	if e.ID != "7" {
		t.Errorf("ID = %q, want 7", e.ID)
	}
	if e.FirstName != "Sebastien" || e.LastName != "Wenske" {
		t.Errorf("names = %q %q, want Sebastien Wenske - fn/ln mapping confirmed against real hardware, see docs/protocol-notes.md", e.FirstName, e.LastName)
	}
	if e.Mobile != "0614360316" {
		t.Errorf("Mobile = %q, want 0614360316", e.Mobile)
	}
	if e.Home != "0123456789" {
		t.Errorf("Home = %q, want 0123456789", e.Home)
	}
	if e.Work != "0198765432" {
		t.Errorf("Work = %q, want 0198765432", e.Work)
	}
	if e.Fax != "0100000000" {
		t.Errorf("Fax = %q, want 0100000000", e.Fax)
	}
}

func TestContactToEntryFirstNumberOfEachTypeWins(t *testing.T) {
	c := store.Contact{
		Numbers: []store.Number{
			{Type: "mobile", Value: "first"},
			{Type: "mobile", Value: "second"},
		},
	}
	e := contactToEntry(c)
	if e.Mobile != "first" {
		t.Errorf("Mobile = %q, want %q (documented limitation: only the first same-type number is encoded)", e.Mobile, "first")
	}
}

func TestMarshalListWellFormedAndEscaped(t *testing.T) {
	contacts := []store.Contact{
		{ID: 1, FirstName: "A & B", LastName: `"Quoted" <Name>`, Numbers: []store.Number{{Type: "mobile", Value: "0600000000"}}},
	}
	out := marshalList(contacts, "get_list", 1, 1, 1)

	if !strings.HasPrefix(string(out), xml.Header) {
		t.Errorf("output doesn't start with the XML declaration: %s", out)
	}
	var decoded listResponse
	if err := xml.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("output isn't well-formed XML: %v\n%s", err, out)
	}
	if decoded.Resp != "get_list" || decoded.Type != "pb" || decoded.Total != 1 {
		t.Errorf("decoded attrs = %+v, want response=get_list type=pb total=1", decoded)
	}
	if len(decoded.Entries) != 1 {
		t.Fatalf("len(Entries) = %d, want 1", len(decoded.Entries))
	}
	if decoded.Entries[0].FirstName != "A & B" || decoded.Entries[0].LastName != `"Quoted" <Name>` {
		t.Errorf("round-tripped name = %+v, want the original special characters preserved", decoded.Entries[0])
	}
}

func TestMarshalListEmpty(t *testing.T) {
	out := marshalList(nil, "get_list", 0, 0, 0)
	var decoded listResponse
	if err := xml.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("empty list isn't well-formed XML: %v\n%s", err, out)
	}
	if decoded.Total != 0 || len(decoded.Entries) != 0 {
		t.Errorf("decoded = %+v, want an empty, well-formed list", decoded)
	}
}

func TestMarshalErrorWellFormed(t *testing.T) {
	out := marshalError("get_list", 1, "internal error")
	var decoded errorResponse
	if err := xml.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("error output isn't well-formed XML: %v\n%s", err, out)
	}
	if decoded.ErrorID != 1 || decoded.Message != "internal error" {
		t.Errorf("decoded = %+v, want errorid=1 message=\"internal error\"", decoded)
	}
}
