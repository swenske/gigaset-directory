# vCard export format - notes

This is a separate subsystem from
[`protocol-notes.md`](protocol-notes.md) (the XML online-directory
protocol `internal/directory` serves to the base station). This document
covers the **vCard 2.1 file format** `internal/vcard` produces for
manual or automated import into a handset's *local* phonebook, via the
base station's own `settings_phonebook_transfer.html` page. Same
"confirmed on real hardware, dated, sourced" discipline as
`protocol-notes.md`.

## Confirmed on real hardware (2026-08-12)

Source: the base station's own vCard export (pulled via
`settings_phonebook_transfer.html`) of contacts entered directly on a
handset.

Single-field-name examples:
```
BEGIN:VCARD
VERSION:2.1
N:;Carine David
TEL;CELL:0659206263
END:VCARD

BEGIN:VCARD
VERSION:2.1
N:;Dd
TEL;HOME:0986184827
TEL;CELL:0652311400
END:VCARD

BEGIN:VCARD
VERSION:2.1
N:;Hélène
TEL;CELL:0626034605
END:VCARD
```

An all-fields-filled example (every field a handset's contact form
offers, filled in deliberately for testing):
```
BEGIN:VCARD
VERSION:2.1
N:Nom;Prenom
TEL;HOME:123456789
TEL;WORK:123456789
TEL;CELL:123456789
BDAY:2013-01-01T00:00
END:VCARD
```

Findings:
- `VERSION:2.1`, no `FN` field anywhere - vCard 2.1 doesn't require it,
  and the device's own real exports never include it. `internal/vcard`
  matches this rather than adding one for spec completeness.
- **`N:` field order, confirmed**: `N:<LastName>;<FirstName>` - two
  components only, no trailing `;;;` for middle/prefix/suffix. The
  all-fields example (`N:Nom;Prenom`) confirms standard order when both
  are filled. Real handset-entered single-name contacts mostly put the
  name in the second (FirstName) slot (`N:;Name`) with LastName empty;
  two of the household's own pre-existing entries have it reversed
  (`N:Mam Seb;`) - judged as inconsistent manual entry on the phone, not
  a second valid convention. `internal/vcard.Encode` always emits
  standard order from `store.Contact{FirstName, LastName}`, which
  naturally reproduces `N:;OnlyName` whenever `LastName` is empty, with
  no special-casing needed.
- **`TEL;` type tokens**: `HOME`, `CELL` (not `MOBILE`), and `WORK` are
  all confirmed by real examples above and mapped 1:1 to this project's
  `store.Number.Type` values `home`/`mobile`/`work`. `FAX` is this
  project's own choice of the standard vCard token for `store`'s `fax`
  type - **no real example has been seen yet**, so treat it as
  unconfirmed until one turns up.
- **A contact with two numbers produces two separate `TEL;...:` lines**
  (see "Dd" above, `TEL;HOME:` and `TEL;CELL:` both present).
  `internal/vcard.Encode` deliberately encodes **every** number on a
  contact, unlike `internal/directory/xml.go`'s `contactToEntry`, which
  only keeps the first number per type for the XML online-directory
  protocol (a different, deliberate limitation of that separate
  protocol - see `protocol-notes.md`). Do not port that limitation here.
- **Charset: plain, unescaped UTF-8, confirmed** - a real test contact
  named "Hélène" round-tripped through the base station's own export as
  literal UTF-8 bytes, with **no `CHARSET=` or
  `ENCODING=QUOTED-PRINTABLE` parameter anywhere**. This is a deliberate
  deviation from strict vCard 2.1 spec (which technically wants
  quoted-printable encoding for non-ASCII text) in favor of matching
  exactly what this device produces and is expected to consume.
  `internal/vcard.Encode` never emits a charset/encoding parameter.
  Don't "fix" this into spec purism without re-testing against real
  hardware first.
- Line endings are CRLF throughout, per ordinary vCard convention.
- **`BDAY:2013-01-01T00:00`** - the device supports/exports a birthday
  field, in a datetime-ish format (not plain `YYYY-MM-DD`). This
  project's `store.Contact` has no birthday field, so `internal/vcard`
  emits no `BDAY` line. Recorded here in case a birthday field is ever
  added to `store.Contact` later, so the format doesn't need to be
  reverse-engineered a second time.

## Still unconfirmed

- The `FAX` TEL type token - no real example has ever shown a fax
  number on this device. Standard vCard token, used with reasonable
  confidence but not verified.
- Whether uploading a `.vcf` file via `settings_phonebook_transfer.html`
  **replaces or merges with** a handset's existing local phonebook - see
  [`basesync-notes.md`](basesync-notes.md), which covers the automated
  upload path and leads with this as a data-loss-risk warning.
