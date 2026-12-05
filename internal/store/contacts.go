package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// validTypes is the small set of number types the admin UI offers today.
// The Gigaset wire protocol accepts a wider vocabulary (see
// docs/protocol-notes.md) - this is intentionally smaller and easy to
// grow in one place as real needs surface.
var validTypes = map[string]bool{
	"home":   true,
	"mobile": true,
	"work":   true,
	"fax":    true,
}

func ValidType(t string) bool {
	return validTypes[t]
}

type Number struct {
	Type  string
	Value string
}

type Contact struct {
	ID        int64
	FirstName string
	LastName  string
	Numbers   []Number
}

var ErrNotFound = errors.New("contact not found")

// digitsOnly strips everything but 0-9, used both to populate
// number_digits on write and to normalize a lookup/search number.
func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// canonicalDigits turns a digits-only number into its international form
// (country code + subscriber number, no prefix) so that national and
// international spellings of the same number compare equal:
//
//	"0031612345678" -> "31612345678"  (international "00" prefix dropped)
//	"0612345678"    -> "31612345678"  (national trunk "0" -> countryCode)
//	"31612345678"   -> unchanged      (already international; "+" was
//	                                   already stripped by digitsOnly)
//
// With an empty countryCode only the "00" rule applies, so a national
// number is left alone - the upstream behavior.
func canonicalDigits(d, countryCode string) string {
	switch {
	case strings.HasPrefix(d, "00"):
		return d[2:]
	case countryCode != "" && strings.HasPrefix(d, "0"):
		return countryCode + d[1:]
	}
	return d
}

func (s *Store) ListContacts() ([]Contact, error) {
	return s.queryContacts("SELECT id, first_name, last_name FROM contacts ORDER BY last_name, first_name")
}

// SearchContacts does a case-insensitive substring match against first
// or last name. The Gigaset protocol's own search is prefix-only (see
// docs/protocol-notes.md), but this method is also the admin UI's search
// box, where substring matching is the friendlier default; a superset of
// prefix-match results is harmless if this method ends up reused by the
// real directory handler too.
func (s *Store) SearchContacts(query string) ([]Contact, error) {
	like := "%" + escapeLike(query) + "%"
	return s.queryContacts(
		`SELECT id, first_name, last_name FROM contacts
		 WHERE first_name LIKE ? ESCAPE '\' COLLATE NOCASE
		    OR last_name  LIKE ? ESCAPE '\' COLLATE NOCASE
		 ORDER BY last_name, first_name`,
		like, like,
	)
}

// escapeLike escapes a query's own literal %/_ so it can be embedded in
// a LIKE pattern without those characters acting as wildcards.
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (s *Store) queryContacts(query string, args ...any) ([]Contact, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query contacts: %w", err)
	}
	defer rows.Close()

	var contacts []Contact
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.ID, &c.FirstName, &c.LastName); err != nil {
			return nil, fmt.Errorf("scan contact: %w", err)
		}
		contacts = append(contacts, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate contacts: %w", err)
	}
	// See FindByNumber for why this can't wait for the deferred Close:
	// MaxOpenConns(1) would deadlock numbersFor's own query below
	// against this cursor's still-held connection.
	rows.Close()

	for i := range contacts {
		numbers, err := s.numbersFor(contacts[i].ID)
		if err != nil {
			return nil, err
		}
		contacts[i].Numbers = numbers
	}
	return contacts, nil
}

func (s *Store) numbersFor(contactID int64) ([]Number, error) {
	rows, err := s.db.Query(
		`SELECT type, number FROM contact_numbers
		 WHERE contact_id = ? ORDER BY position`, contactID)
	if err != nil {
		return nil, fmt.Errorf("query numbers: %w", err)
	}
	defer rows.Close()

	var numbers []Number
	for rows.Next() {
		var n Number
		if err := rows.Scan(&n.Type, &n.Value); err != nil {
			return nil, fmt.Errorf("scan number: %w", err)
		}
		numbers = append(numbers, n)
	}
	return numbers, rows.Err()
}

func (s *Store) GetContact(id int64) (Contact, error) {
	var c Contact
	c.ID = id
	err := s.db.QueryRow(
		"SELECT first_name, last_name FROM contacts WHERE id = ?", id,
	).Scan(&c.FirstName, &c.LastName)
	if errors.Is(err, sql.ErrNoRows) {
		return Contact{}, ErrNotFound
	}
	if err != nil {
		return Contact{}, fmt.Errorf("get contact: %w", err)
	}
	numbers, err := s.numbersFor(id)
	if err != nil {
		return Contact{}, err
	}
	c.Numbers = numbers
	return c, nil
}

// FindByNumber looks up a contact by an incoming caller-ID number. The
// base station's exact formatting (spacing, punctuation) isn't something
// the admin controls, so this compares digits-only and treats a match as
// either string being a suffix of the other - e.g. a stored "614360316"
// matches an incoming "0614360316" without the admin needing to enter
// numbers in any particular form.
//
// National/international pairs like "0612345678" vs "+31612345678" are
// a leading-0-replaced-by-country-code *substitution*, not a suffix
// relationship. When s.CountryCode is set (PHONEBOOK_COUNTRY_CODE), both
// sides are first rewritten by canonicalDigits, which resolves exactly
// that case for one home country - not full E.164 parsing (e.g. Italian
// numbers that keep their leading 0 internationally aren't handled), but
// enough for a household phonebook. Unset, such pairs don't match.
//
// Fetches all numbers rather than an indexed exact match because the
// comparison isn't a fixed-length equality; fine at this app's scale
// (a household phonebook, not a call center).
func (s *Store) FindByNumber(number string) (Contact, bool, error) {
	needle := canonicalDigits(digitsOnly(number), s.CountryCode)
	if needle == "" {
		return Contact{}, false, nil
	}

	rows, err := s.db.Query("SELECT contact_id, number_digits FROM contact_numbers")
	if err != nil {
		return Contact{}, false, fmt.Errorf("query numbers: %w", err)
	}
	defer rows.Close()

	var matchID int64
	found := false
	for rows.Next() {
		var contactID int64
		var digits string
		if err := rows.Scan(&contactID, &digits); err != nil {
			return Contact{}, false, fmt.Errorf("scan number: %w", err)
		}
		if digits == "" {
			continue
		}
		digits = canonicalDigits(digits, s.CountryCode)
		if strings.HasSuffix(needle, digits) || strings.HasSuffix(digits, needle) {
			matchID, found = contactID, true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return Contact{}, false, fmt.Errorf("iterate numbers: %w", err)
	}
	// Close explicitly (Close is idempotent; defer above is just the
	// error-path safety net) - MaxOpenConns(1) means the GetContact call
	// below would otherwise deadlock waiting for this cursor's
	// connection to free up.
	rows.Close()
	if !found {
		return Contact{}, false, nil
	}

	c, err := s.GetContact(matchID)
	if err != nil {
		return Contact{}, false, err
	}
	return c, true, nil
}

func (s *Store) CreateContact(c Contact) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	res, err := tx.Exec(
		"INSERT INTO contacts (first_name, last_name, created_at, updated_at) VALUES (?, ?, ?, ?)",
		c.FirstName, c.LastName, now, now,
	)
	if err != nil {
		return 0, fmt.Errorf("insert contact: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("last insert id: %w", err)
	}

	if err := insertNumbers(tx, id, c.Numbers); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return id, nil
}

func (s *Store) UpdateContact(c Contact) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	res, err := tx.Exec(
		"UPDATE contacts SET first_name = ?, last_name = ?, updated_at = ? WHERE id = ?",
		c.FirstName, c.LastName, now, c.ID,
	)
	if err != nil {
		return fmt.Errorf("update contact: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("rows affected: %w", err)
	} else if n == 0 {
		return ErrNotFound
	}

	if _, err := tx.Exec("DELETE FROM contact_numbers WHERE contact_id = ?", c.ID); err != nil {
		return fmt.Errorf("clear numbers: %w", err)
	}
	if err := insertNumbers(tx, c.ID, c.Numbers); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) DeleteContact(id int64) error {
	res, err := s.db.Exec("DELETE FROM contacts WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete contact: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func insertNumbers(tx *sql.Tx, contactID int64, numbers []Number) error {
	for i, n := range numbers {
		if strings.TrimSpace(n.Value) == "" {
			continue
		}
		if _, err := tx.Exec(
			`INSERT INTO contact_numbers (contact_id, position, type, number, number_digits)
			 VALUES (?, ?, ?, ?, ?)`,
			contactID, i, n.Type, n.Value, digitsOnly(n.Value),
		); err != nil {
			return fmt.Errorf("insert number: %w", err)
		}
	}
	return nil
}
