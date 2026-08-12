package vcard

import (
	"strings"
	"testing"

	"github.com/swenske/gigaset-directory/internal/store"
)

func TestEncodeSingleContactSingleNumber(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "Alice", LastName: "Martin", Numbers: []store.Number{{Type: "mobile", Value: "0600000000"}}},
	}))
	for _, want := range []string{"BEGIN:VCARD\r\n", "VERSION:2.1\r\n", "N:Martin;Alice\r\n", "TEL;CELL:0600000000\r\n", "END:VCARD\r\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestEncodeMultipleNumbersSameTypeBothEmitted(t *testing.T) {
	// Deliberate divergence from directory.contactToEntry, which only
	// keeps the first number per type - see
	// TestContactToEntryFirstNumberOfEachTypeWins in internal/directory.
	out := string(Encode([]store.Contact{
		{FirstName: "Dd", Numbers: []store.Number{
			{Type: "mobile", Value: "0600000001"},
			{Type: "mobile", Value: "0600000002"},
		}},
	}))
	if n := strings.Count(out, "TEL;CELL:"); n != 2 {
		t.Errorf("TEL;CELL: count = %d, want 2:\n%s", n, out)
	}
	if !strings.Contains(out, "TEL;CELL:0600000001\r\n") || !strings.Contains(out, "TEL;CELL:0600000002\r\n") {
		t.Errorf("both numbers not present verbatim:\n%s", out)
	}
}

func TestEncodeAllFourTypeTokens(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "Nom", LastName: "Prenom", Numbers: []store.Number{
			{Type: "home", Value: "111"},
			{Type: "mobile", Value: "222"},
			{Type: "work", Value: "333"},
			{Type: "fax", Value: "444"},
		}},
	}))
	for _, want := range []string{"TEL;HOME:111\r\n", "TEL;CELL:222\r\n", "TEL;WORK:333\r\n", "TEL;FAX:444\r\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestEncodeEscapesSpecialCharacters(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: `A;B,C\D`, LastName: "Test", Numbers: []store.Number{{Type: "home", Value: "111;222"}}},
	}))
	if !strings.Contains(out, `N:Test;A\;B\,C\\D`+"\r\n") {
		t.Errorf("name not escaped as expected:\n%s", out)
	}
	if !strings.Contains(out, `TEL;HOME:111\;222`+"\r\n") {
		t.Errorf("number not escaped as expected:\n%s", out)
	}
}

func TestEncodeUTF8PassthroughUnescaped(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "Hélène", Numbers: []store.Number{{Type: "mobile", Value: "0626034605"}}},
	}))
	if !strings.Contains(out, "N:;Hélène\r\n") {
		t.Errorf("accented name not passed through raw:\n%s", out)
	}
	if strings.Contains(out, "CHARSET") || strings.Contains(out, "ENCODING") {
		t.Errorf("output should never contain CHARSET=/ENCODING= parameters:\n%s", out)
	}
}

func TestEncodeEmptyNameFieldShapes(t *testing.T) {
	tests := []struct {
		name string
		c    store.Contact
		want string
	}{
		{"only first name", store.Contact{FirstName: "Aux Randonneurs", Numbers: []store.Number{{Type: "home", Value: "1"}}}, "N:;Aux Randonneurs\r\n"},
		{"only last name", store.Contact{LastName: "Mam Seb", Numbers: []store.Number{{Type: "mobile", Value: "1"}}}, "N:Mam Seb;\r\n"},
		{"both filled", store.Contact{FirstName: "Prenom", LastName: "Nom", Numbers: []store.Number{{Type: "home", Value: "1"}}}, "N:Nom;Prenom\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := string(Encode([]store.Contact{tt.c}))
			if !strings.Contains(out, tt.want) {
				t.Errorf("output missing %q:\n%s", tt.want, out)
			}
		})
	}
}

func TestEncodeSkipsContactsWithNoNumbers(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "NoNumber", LastName: "Test"},
		{FirstName: "BlankNumber", LastName: "Test", Numbers: []store.Number{{Type: "mobile", Value: "   "}}},
		{FirstName: "HasNumber", LastName: "Test", Numbers: []store.Number{{Type: "mobile", Value: "0600000000"}}},
	}))
	if strings.Contains(out, "NoNumber") {
		t.Errorf("contact with no numbers should be skipped entirely:\n%s", out)
	}
	if strings.Contains(out, "BlankNumber") {
		t.Errorf("contact with only blank-value numbers should be skipped entirely:\n%s", out)
	}
	if !strings.Contains(out, "HasNumber") {
		t.Errorf("contact with a real number should be present:\n%s", out)
	}
	if n := strings.Count(out, "BEGIN:VCARD"); n != 1 {
		t.Errorf("BEGIN:VCARD count = %d, want 1:\n%s", n, out)
	}
}

func TestEncodeCRLFOnlyLineEndings(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "A", LastName: "B", Numbers: []store.Number{{Type: "home", Value: "1"}, {Type: "mobile", Value: "2"}}},
	}))
	stripped := strings.ReplaceAll(out, "\r\n", "")
	if strings.ContainsAny(stripped, "\r\n") {
		t.Errorf("found a bare CR or LF not part of a CRLF pair:\n%q", out)
	}
}

func TestEncodeReconstructsRealCarineDavidExample(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "Carine David", Numbers: []store.Number{{Type: "mobile", Value: "0659206263"}}},
	}))
	want := "BEGIN:VCARD\r\nVERSION:2.1\r\nN:;Carine David\r\nTEL;CELL:0659206263\r\nEND:VCARD\r\n\r\n"
	if out != want {
		t.Errorf("output =\n%q\nwant\n%q", out, want)
	}
}

func TestEncodeReconstructsRealDdExample(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "Dd", Numbers: []store.Number{
			{Type: "home", Value: "0986184827"},
			{Type: "mobile", Value: "0652311400"},
		}},
	}))
	want := "BEGIN:VCARD\r\nVERSION:2.1\r\nN:;Dd\r\nTEL;HOME:0986184827\r\nTEL;CELL:0652311400\r\nEND:VCARD\r\n\r\n"
	if out != want {
		t.Errorf("output =\n%q\nwant\n%q", out, want)
	}
}

func TestEncodeReconstructsRealAllFieldsExample(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "Prenom", LastName: "Nom", Numbers: []store.Number{
			{Type: "home", Value: "123456789"},
			{Type: "work", Value: "123456789"},
			{Type: "mobile", Value: "123456789"},
		}},
	}))
	want := "BEGIN:VCARD\r\nVERSION:2.1\r\nN:Nom;Prenom\r\nTEL;HOME:123456789\r\nTEL;WORK:123456789\r\nTEL;CELL:123456789\r\nEND:VCARD\r\n\r\n"
	if out != want {
		t.Errorf("output =\n%q\nwant\n%q", out, want)
	}
}

func TestEncodeMultipleContactsOrderPreserved(t *testing.T) {
	out := string(Encode([]store.Contact{
		{FirstName: "First", Numbers: []store.Number{{Type: "home", Value: "1"}}},
		{FirstName: "Second", Numbers: []store.Number{{Type: "home", Value: "2"}}},
	}))
	iFirst := strings.Index(out, "First")
	iSecond := strings.Index(out, "Second")
	if iFirst == -1 || iSecond == -1 || iFirst > iSecond {
		t.Errorf("contacts not emitted in given order:\n%s", out)
	}
}
