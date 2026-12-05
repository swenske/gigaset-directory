package store

import (
	"path/filepath"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCreateGetContact(t *testing.T) {
	s := openTestStore(t)

	id, err := s.CreateContact(Contact{
		FirstName: "Sebastien",
		LastName:  "Wenske",
		Numbers: []Number{
			{Type: "mobile", Value: "0614360316"},
			{Type: "home", Value: "0123456789"},
		},
	})
	if err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	got, err := s.GetContact(id)
	if err != nil {
		t.Fatalf("GetContact: %v", err)
	}
	if got.FirstName != "Sebastien" || got.LastName != "Wenske" {
		t.Errorf("names = %q %q, want Sebastien Wenske", got.FirstName, got.LastName)
	}
	if len(got.Numbers) != 2 {
		t.Fatalf("len(Numbers) = %d, want 2", len(got.Numbers))
	}
	if got.Numbers[0].Value != "0614360316" || got.Numbers[1].Value != "0123456789" {
		t.Errorf("numbers out of order: %+v", got.Numbers)
	}
}

func TestGetContactNotFound(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.GetContact(999); err != ErrNotFound {
		t.Errorf("GetContact(999) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateContactReplacesNumbers(t *testing.T) {
	s := openTestStore(t)
	id, err := s.CreateContact(Contact{
		FirstName: "Alice",
		LastName:  "Dupont",
		Numbers:   []Number{{Type: "home", Value: "0100000000"}},
	})
	if err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	err = s.UpdateContact(Contact{
		ID:        id,
		FirstName: "Alice",
		LastName:  "Martin",
		Numbers: []Number{
			{Type: "mobile", Value: "0600000000"},
			{Type: "work", Value: "0200000000"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateContact: %v", err)
	}

	got, err := s.GetContact(id)
	if err != nil {
		t.Fatalf("GetContact: %v", err)
	}
	if got.LastName != "Martin" {
		t.Errorf("LastName = %q, want Martin", got.LastName)
	}
	if len(got.Numbers) != 2 || got.Numbers[0].Value != "0600000000" {
		t.Errorf("Numbers = %+v, want [0600000000 0200000000]", got.Numbers)
	}
}

func TestUpdateContactNotFound(t *testing.T) {
	s := openTestStore(t)
	err := s.UpdateContact(Contact{ID: 999, FirstName: "X", LastName: "Y"})
	if err != ErrNotFound {
		t.Errorf("UpdateContact err = %v, want ErrNotFound", err)
	}
}

func TestDeleteContactCascadesNumbers(t *testing.T) {
	s := openTestStore(t)
	id, err := s.CreateContact(Contact{
		FirstName: "Bob",
		LastName:  "Martin",
		Numbers:   []Number{{Type: "mobile", Value: "0600000001"}},
	})
	if err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	if err := s.DeleteContact(id); err != nil {
		t.Fatalf("DeleteContact: %v", err)
	}
	if _, err := s.GetContact(id); err != ErrNotFound {
		t.Errorf("GetContact after delete err = %v, want ErrNotFound", err)
	}

	_, found, err := s.FindByNumber("0600000001")
	if err != nil {
		t.Fatalf("FindByNumber: %v", err)
	}
	if found {
		t.Error("FindByNumber found a number that should have cascade-deleted")
	}
}

func TestDeleteContactNotFound(t *testing.T) {
	s := openTestStore(t)
	if err := s.DeleteContact(999); err != ErrNotFound {
		t.Errorf("DeleteContact err = %v, want ErrNotFound", err)
	}
}

func TestFindByNumberFormatVariants(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.CreateContact(Contact{
		FirstName: "Sebastien",
		LastName:  "Wenske",
		Numbers:   []Number{{Type: "mobile", Value: "06 14 36 03 16"}},
	}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	tests := []struct {
		name  string
		query string
		want  bool
	}{
		{"exact digits", "0614360316", true},
		{"with spaces", "06 14 36 03 16", true},
		{"missing leading zero (genuine suffix)", "614360316", true},
		{"international prefix (known limitation, not resolved)", "+33614360316", false},
		{"no match", "0699999999", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, found, err := s.FindByNumber(tt.query)
			if err != nil {
				t.Fatalf("FindByNumber(%q): %v", tt.query, err)
			}
			if found != tt.want {
				t.Errorf("FindByNumber(%q) found = %v, want %v", tt.query, found, tt.want)
			}
			if found && c.LastName != "Wenske" {
				t.Errorf("FindByNumber(%q) matched wrong contact: %+v", tt.query, c)
			}
		})
	}
}

func TestFindByNumberCountryCode(t *testing.T) {
	s := openTestStore(t)
	s.CountryCode = "31"
	if _, err := s.CreateContact(Contact{
		FirstName: "Jan",
		LastName:  "Jansen",
		Numbers: []Number{
			{Type: "mobile", Value: "06-12345678"},
			{Type: "home", Value: "+31 30 123 4567"},
		},
	}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	tests := []struct {
		name  string
		query string
		want  bool
	}{
		{"national stored, national query", "0612345678", true},
		{"national stored, +31 query", "+31612345678", true},
		{"national stored, 0031 query", "0031612345678", true},
		{"national stored, bare 31 query", "31612345678", true},
		{"international stored, national query", "0301234567", true},
		{"international stored, 0031 query", "0031301234567", true},
		{"other country, same subscriber digits", "+32612345678", false},
		{"no match", "0699999999", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, found, err := s.FindByNumber(tt.query)
			if err != nil {
				t.Fatalf("FindByNumber(%q): %v", tt.query, err)
			}
			if found != tt.want {
				t.Errorf("FindByNumber(%q) found = %v, want %v", tt.query, found, tt.want)
			}
		})
	}
}

func TestSearchContactsSubstringCaseInsensitive(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.CreateContact(Contact{FirstName: "Sebastien", LastName: "Wenske"}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}
	if _, err := s.CreateContact(Contact{FirstName: "Delphine", LastName: "Wenske"}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}
	if _, err := s.CreateContact(Contact{FirstName: "Bob", LastName: "Martin"}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	got, err := s.SearchContacts("wensk")
	if err != nil {
		t.Fatalf("SearchContacts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(results) = %d, want 2: %+v", len(got), got)
	}

	got, err = s.SearchContacts("MARTIN")
	if err != nil {
		t.Fatalf("SearchContacts: %v", err)
	}
	if len(got) != 1 || got[0].LastName != "Martin" {
		t.Fatalf("results = %+v, want [Martin]", got)
	}
}

func TestSearchContactsEscapesLikeMetacharacters(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.CreateContact(Contact{FirstName: "A_B", LastName: "Test"}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}
	if _, err := s.CreateContact(Contact{FirstName: "AxB", LastName: "Other"}); err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	// "_" is a LIKE single-char wildcard; unescaped, "a_b" would also
	// match "AxB". It must not.
	got, err := s.SearchContacts("a_b")
	if err != nil {
		t.Fatalf("SearchContacts: %v", err)
	}
	if len(got) != 1 || got[0].LastName != "Test" {
		t.Fatalf("results = %+v, want only [Test]", got)
	}
}

func TestListContactsOrdered(t *testing.T) {
	s := openTestStore(t)
	for _, c := range []Contact{
		{FirstName: "Bob", LastName: "Zebra"},
		{FirstName: "Alice", LastName: "Aardvark"},
	} {
		if _, err := s.CreateContact(c); err != nil {
			t.Fatalf("CreateContact: %v", err)
		}
	}

	got, err := s.ListContacts()
	if err != nil {
		t.Fatalf("ListContacts: %v", err)
	}
	if len(got) != 2 || got[0].LastName != "Aardvark" || got[1].LastName != "Zebra" {
		t.Fatalf("ListContacts order = %+v, want [Aardvark Zebra]", got)
	}
}

func TestCreateContactDropsBlankNumbers(t *testing.T) {
	s := openTestStore(t)
	id, err := s.CreateContact(Contact{
		FirstName: "Carol",
		LastName:  "Test",
		Numbers: []Number{
			{Type: "home", Value: "0100000000"},
			{Type: "mobile", Value: "   "},
			{Type: "work", Value: ""},
		},
	})
	if err != nil {
		t.Fatalf("CreateContact: %v", err)
	}
	got, err := s.GetContact(id)
	if err != nil {
		t.Fatalf("GetContact: %v", err)
	}
	if len(got.Numbers) != 1 {
		t.Fatalf("Numbers = %+v, want exactly 1 (blanks dropped)", got.Numbers)
	}
}
