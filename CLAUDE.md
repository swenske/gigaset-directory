# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`gigaset-directory` is a self-hosted online phonebook for Gigaset DECT
base stations: the phone-facing XML directory endpoint a Gigaset base
queries (contact browse, name search, reverse caller-ID lookup on
incoming calls), and an authenticated single-admin web UI for managing
contacts. Standalone Go project, single binary, SQLite via
`modernc.org/sqlite` (no cgo).

## The protocol is reverse-engineered, not spec-derived — read this first

The official Gigaset online-directory protocol spec is a PDF gated
behind a Gigaset SSO login that could not be reached during development.
Everything `internal/directory` implements comes from reading three
third-party open-source implementations of the same/sibling protocol,
cross-checked against real traffic captured from an actual Gigaset C530
IP base station. **[`docs/protocol-notes.md`](docs/protocol-notes.md) is
the source of truth** for what's confirmed on real hardware vs. still a
working hypothesis - read it before changing anything in
`internal/directory`, and update it (with a source: prior art, or a new
real capture) if you learn something it doesn't already say. Known open
questions living there right now: how a second number of the same type
on one contact should be represented, and whether `<entry>` needs an
`id` attribute other than what this app already emits by convention.

## Commands

```sh
go build -o gigaset-directory .   # build the binary
go vet ./...
gofmt -l .                         # must be empty; gofmt -w . to fix
go test ./...
PHONEBOOK_ADMIN_PASSWORD=changeme ./gigaset-directory   # run locally, listens on :8080
```

Docker (see README.md for the full first-time setup, including the
`data/` bind-mount ownership step):

```sh
docker compose up -d --build
docker compose ps                 # expect "healthy"
docker compose logs -f gigaset-directory
```

**Any change to a `.go` file, `internal/web/templates/*.html`, or
`internal/web/static/*`** requires `--build`, not just `up -d` or a
restart - see "go:embed means no hot-reload" below.

## Architecture

### Package boundaries are narrow interfaces, not concrete types

`internal/store`, `internal/auth`, `internal/web`, and
`internal/directory` never import each other's concrete types where a
one- or few-method interface will do - e.g. `web.ContactSource`,
`web.ContactFormSource`, `directory.ContactSource` are each sized to
exactly what that file calls on `*store.Store`, not the whole thing.
`internal/web/login.go` similarly defines its own tiny `sessionChecker`
interface rather than importing `internal/auth` for one method -
`routes.go` is the file that wires concrete types (`*auth.Authenticator`,
`*store.Store`) together via `web.Deps`. `main.go` does the equivalent
at the top level, wiring `*store.Store` into all three consumers plus
`*auth.Authenticator` into `web.Deps`, and building the optional
Basic-Auth-wrapped `directory.Handler`. When adding a new cross-package
dependency, define the interface at the consumer, sized to exactly what
that consumer calls.

### Two independent auth mechanisms - don't conflate them

`internal/auth` (session cookie, PBKDF2 password) protects the *admin
UI* only. `internal/directory/basicauth.go` (HTTP Basic Auth,
constant-time compare, off by default) optionally protects the
*phone-facing endpoint* only, and intentionally does not import
`internal/auth` - they're different credential spaces protecting
different things for different reasons (a human admin vs. a base
station on the same LAN). `main.go`'s `run()` is where both get wired
in; it fails fast at startup if only one of
`PHONEBOOK_DIRECTORY_BASIC_AUTH_USER`/`_PASSWORD` is set, since a
half-configured pair is never intentional.

### go:embed means no hot-reload

`internal/web/templates.go` (`//go:embed templates/*.html`) and
`internal/web/static.go` (`//go:embed static`) compile every template
and static asset **into the binary**. There is no filesystem read at
runtime for any of them - every deploy is `docker compose up -d
--build`, never a bind-mount-and-restart.

Templates are parsed **per-page**, not all together (`templates.go`'s
`pages` map): every page file defines a block named `"content"`, and
parsing all of them into one `*template.Template` would let the
last-parsed page's `"content"` silently win for every page.
`layout.html` defines the outer `"layout"` template (and a `"title"`
block pages can override); `render(w, pageName, data)` always executes
`"layout"` on that page's own parsed set.

### Auth: one admin account, hashed once at boot, never persisted

`internal/auth/secrethash.go` is a verbatim port of gotochanger-www's
own `internal/auth/secrethash.go` (itself from `gotochanger`'s
`internal/secrethash`): PBKDF2-HMAC-SHA256, RFC 8018, 600k iterations,
16-byte salt, stdlib-only. Kept as an intentional duplication rather
than a shared dependency - there's no shared module between this
project and either of those. `auth.NewAuthenticator` hashes
`PHONEBOOK_ADMIN_PASSWORD` exactly once at process startup and holds
only the hash in memory - never written to disk, so changing the
password means restarting with a new `.env` value, not an admin UI
action (there is no user-management UI at all, by design - one account,
one env var).

Sessions (`internal/auth/session.go`) are an in-memory
`map[string]time.Time`, lost on every restart. Cookie name
`gigaset_directory_session`, `SameSite=Strict` (the CSRF defense - no
separate token system), `Secure` set from `X-Forwarded-Proto: https`
since this app never terminates TLS itself.

### Directory query dispatch has no explicit "mode" field

`internal/directory/handler.go` decides reverse-lookup vs. search vs.
browse purely from which query params are filled vs. `*` (the
protocol's wildcard for "unused") - there's no reliable `command`/`type`
value to switch on instead (both are constant across all three request
kinds in every real capture so far). `hm` filled → reverse lookup;
else `ln` filled → search (its trailing `*` is a prefix-match signal
from the handset, stripped before being passed to
`store.SearchContacts`, which does a substring match - a harmless
superset, not an exact translation of "starts with"); else → full
browse. If you add a new query param the base station turns out to
send, extend this dispatch, don't add a parallel one.

### Store: SQLite, one connection, digits-only number matching

`internal/store/store.go`'s `Store.Open` pins `db.SetMaxOpenConns(1)`
and applies WAL/busy_timeout/foreign_keys pragmas - expected load is a
handful of admin edits plus occasional directory lookups, so serializing
all access sidesteps concurrent-access tuning entirely. **A query
function must fully drain/close its own `*sql.Rows` before this `Store`
makes another call on the same goroutine** (e.g. `queryContacts` calling
`numbersFor` per row, or `FindByNumber` calling `GetContact` on a match)
- with `MaxOpenConns(1)`, an unclosed cursor holding the only connection
while a nested query tries to acquire it is a real, previously-hit
deadlock, not a hypothetical one. `rows.Close()` is called explicitly
before any such nested call, not left to the deferred close.

`store.FindByNumber` compares digits-only, either-is-a-suffix-of-the-other
- by default it does **not** resolve a national/international pair
like `0614360316` vs `+33614360316` (that's a leading-0-replaced-
by-country-code substitution, not a suffix relationship). Setting
`PHONEBOOK_COUNTRY_CODE` (→ `Store.CountryCode`) makes both sides go
through `canonicalDigits` first (`00`-prefix dropped, national `0` →
country code), which handles that for one home country. It is not full
E.164 parsing; see the function's doc comment before extending it.

### `internal/vcard` is a from-scratch encoder, not a reuse of `xml.go`

Two different consumers, two different wire formats, two independently
reverse-engineered protocols with different confirmed constraints - see
`docs/vcard-notes.md` vs `docs/protocol-notes.md`. `internal/vcard`
deliberately diverges from `internal/directory/xml.go`'s
`contactToEntry` in two ways that must **not** be "fixed" into
consistency with each other: it encodes every number on a contact
(`xml.go` keeps only the first per type - a real, separate limitation of
the XML protocol, not something `internal/vcard` inherited by mistake),
and it never emits a charset/encoding parameter even for non-ASCII text
(confirmed correct for this device in `docs/vcard-notes.md` - vCard 2.1
spec would technically want quoted-printable here, but that's not what
the real hardware does).

### `internal/basesync` talks to the base, in the opposite direction from `internal/directory`

`internal/directory` *serves* requests the base station sends this app.
`internal/basesync` is the mirror image: it's an HTTP *client* that logs
into the base station's own admin web interface
(`settings_phonebook_transfer.html`, undocumented, reverse-engineered
from a captured real browser session - see
[`docs/basesync-notes.md`](docs/basesync-notes.md)) and drives it the
same way a browser would, to push the `internal/vcard`-encoded phonebook
into each handset's local contact list. The `status.html` completion
signal is fully resolved by live testing (2026-08-12): `pollStatus`
parses that page's own embedded `var status = N;`, finalizing on any of
the real terminal codes it documents - see the `transferStatus*`
constants in `client.go` and the status-code table in
`docs/basesync-notes.md`.

**`UploadPhonebook` merges; `DeletePhonebook` wipes; `ReplacePhonebook`
does both, in that order, and is what the shipped "Sync handsets" button
actually calls.** `UploadPhonebook` alone (confirmed live) merges into a
handset's existing local phonebook rather than replacing it - safe, but
it means a contact deleted in this app never disappears from a handset,
since a merge-only upload has no way to express removal.
`internal/web/sync.go`'s `SyncHandler` deliberately trades that safety
away: it calls `ReplacePhonebook`, so every sync wipes a handset's
entire local phonebook first. This is a real, household-level decision
(see `docs/basesync-notes.md`'s "Design change" section and
`README.md`'s "Syncing contacts"), not a default to casually restore -
if a future change reintroduces plain `UploadPhonebook` as the sync
path, the deletion-doesn't-propagate limitation comes back with it.
`DeletePhonebook`'s own request/response shape is **not yet
live-verified** against the real base (unlike everything else in this
package) - see `docs/basesync-notes.md`'s open questions before trusting
it blindly on a change to `client.go`.

**Session auth is cookie-based, not IP-based** - a real correction made
2026-08-12 after live testing contradicted the original HAR-only
finding. `Client.Login` POSTs `password` **and** `language` (both
required - omitting `language` looks harmless, `var error = 0;`, but
never actually authenticates) and the base replies with `Set-Cookie:
key=<token>`, carried automatically by the `*http.Client`'s
`cookiejar.Jar` (`New`) for every later request on that `Client`. See
`docs/basesync-notes.md`'s "Auth" section for the full story, including
why the HAR alone was misleading (no request in that one captured
session ever needed a second login).

**Single global admin session - never parallelize per-handset
uploads.** The base station allows exactly one authenticated admin
client at a time regardless of the mechanism above: a login attempt
while a session (anyone's - the same client's un-logged-out previous
session included) is still active gets `var error = 2;` back instead of
a fresh cookie. `internal/basesync.Client` reuses one `*http.Client`
(cookie jar included) for an entire `Login` → `Handsets` →
`UploadPhonebook`-per-handset run and performs the uploads **strictly
sequentially**. If a future change makes this concurrent (e.g. a
goroutine per handset to "speed up" a sync), every upload after the
first will fail with the base's session-busy error - this isn't a race
to fix, it's a hard constraint of the real device. For the same reason,
a sync can legitimately fail if a household member has the base's own
admin page open in a browser at the same moment; that's an expected,
retryable failure, not a bug.

`internal/web/sync.go` is the only caller: it drives
`web.BaseSyncClient` (a narrow interface, not `*basesync.Client`
directly - see the package-boundary rule above) synchronously inside
the `POST /admin/sync-handsets` request handler, flushing one log line
per step so the admin UI's modal can show live progress without
WebSockets or SSE. `web.Deps.Sync` is a real nil interface (not a
nil-but-typed pointer) when `PHONEBOOK_GIGASET_BASE_URL`/`_PIN` aren't
set, and that nil-ness alone is what hides the "Sync handsets" button
and route - don't add a second on/off flag.

## Layout

- `internal/store` - SQLite schema/queries: contact CRUD, name search,
  reverse number lookup.
- `internal/auth` - the single admin account: password hashing,
  sessions, login/logout.
- `internal/web` - the admin UI: contact list/add/edit/delete, login -
  templates and static assets, all `go:embed`-ed into the binary.
- `internal/directory` - the phone-facing protocol handler: query
  dispatch, XML encoding (`xml.go`), optional Basic Auth
  (`basicauth.go`).
- `internal/vcard` - encodes contacts as a vCard 2.1 file
  (`docs/vcard-notes.md`) for a handset's local phonebook.
- `internal/basesync` - a client for the base station's own admin
  interface (`docs/basesync-notes.md`), used to push the vCard phonebook
  into each handset's local contacts automatically.
- `internal/ratelimit` - the per-IP token-bucket rate limiter, shared by
  `internal/auth`'s login endpoint (and available to
  `internal/directory` if it ever needs one).
