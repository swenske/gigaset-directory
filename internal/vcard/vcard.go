// Package vcard encodes store.Contact values into the vCard 2.1 file
// format the Gigaset base station's own phonebook-transfer page
// (settings_phonebook_transfer.html) accepts. Pure data transform - no
// store or HTTP dependency. Imports store.Contact only as a plain data
// type, the same way internal/directory/xml.go's contactToEntry does;
// see CLAUDE.md's narrow-interface convention, which targets
// *store.Store (the behavior type), not its DTOs.
//
// The exact shape below is not guessed - it's reconstructed from real
// vCard files pulled from a real Gigaset C530 IP base station, including
// two deliberate divergences from strict vCard 2.1 spec made to match
// what that device actually produces/consumes. See docs/vcard-notes.md
// for the full evidence and dated findings.
package vcard

import (
	"strings"

	"github.com/swenske/gigaset-directory/internal/store"
)

// typeTokens maps store.Number.Type to vCard TEL type tokens. home,
// mobile, and work are confirmed against real hardware (see
// docs/vcard-notes.md); fax is this project's own choice of the
// standard vCard token - no real example has been seen yet.
var typeTokens = map[string]string{
	"home":   "HOME",
	"mobile": "CELL",
	"work":   "WORK",
	"fax":    "FAX",
}

// escape backslash-escapes ";", ",", and "\" per vCard's value-escaping
// rule, backslash first so the escaping pass doesn't re-escape itself -
// the same non-overlapping-replace idiom store.escapeLike already uses
// for the same reason. Embedded CR/LF are replaced with a space first:
// this encoder doesn't implement vCard's line-folding/QUOTED-PRINTABLE
// multi-line value support, so a literal newline in a name would
// otherwise corrupt the line-based format.
func escape(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	r := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`)
	return r.Replace(s)
}

// Encode renders contacts as a vCard 2.1 file. Contacts are emitted in
// the given order (callers pass the already-sorted result of
// store.ListContacts - Encode does not re-sort). A contact with no
// non-blank number is skipped entirely: a local-phonebook entry with no
// number serves no purpose on a handset.
//
// Deliberately, and unlike internal/directory/xml.go's contactToEntry,
// every number on a contact is encoded - not just the first per type -
// since vCard naturally supports repeated TEL lines and the confirmed
// real examples in docs/vcard-notes.md show exactly that shape.
//
// Also deliberately, no CHARSET= or ENCODING=QUOTED-PRINTABLE parameter
// is ever emitted: values are raw UTF-8 bytes. This deviates from strict
// vCard 2.1 spec (which technically wants quoted-printable for
// non-ASCII) but matches confirmed real-device behavior - see
// docs/vcard-notes.md before "fixing" this without re-testing against
// real hardware.
func Encode(contacts []store.Contact) []byte {
	var b strings.Builder
	for _, c := range contacts {
		if !hasNumber(c) {
			continue
		}
		b.WriteString("BEGIN:VCARD\r\n")
		b.WriteString("VERSION:2.1\r\n")
		b.WriteString("N:" + escape(c.LastName) + ";" + escape(c.FirstName) + "\r\n")
		for _, n := range c.Numbers {
			if strings.TrimSpace(n.Value) == "" {
				continue
			}
			token, ok := typeTokens[n.Type]
			if !ok {
				// Defensive: store.ValidType already restricts what
				// can be saved, but if a fifth type is ever added
				// there without extending typeTokens in lockstep,
				// skip rather than emit a bogus TEL type.
				continue
			}
			b.WriteString("TEL;" + token + ":" + escape(n.Value) + "\r\n")
		}
		b.WriteString("END:VCARD\r\n")
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

func hasNumber(c store.Contact) bool {
	for _, n := range c.Numbers {
		if strings.TrimSpace(n.Value) != "" {
			return true
		}
	}
	return false
}
