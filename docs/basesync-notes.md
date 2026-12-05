# Base station admin sync (`internal/basesync`) - notes

A third, separate reverse-engineered surface, distinct from both
[`protocol-notes.md`](protocol-notes.md) (the XML online-directory
protocol the base *sends* to this app) and
[`vcard-notes.md`](vcard-notes.md) (the vCard *file format*). This one
is the base station's own **admin control plane** -
`internal/basesync` acts as a *client* of it, driving the base's
`settings_phonebook_transfer.html` page the same way a browser would, to
push a phonebook into each handset's local contact list automatically.

Two sources, two dates - both real, nothing guessed:

1. A full browser HAR capture of one real, complete login → navigate →
   upload session against a real Gigaset C530 IP, 2026-08-12.
2. Live testing directly against the same real base station, also
   2026-08-12, using `curl` and then this package's own `Client` (via a
   throwaway `cmd/manualsynctest` program, not committed) - done because
   the HAR alone turned out to be **actively misleading** about the
   session mechanism (see "Auth" below). Don't trust a HAR capture's
   absence of evidence (e.g. "no `Set-Cookie` anywhere in this capture")
   as proof of absence without also checking against a live request/
   response cycle - a HAR only shows what one particular session
   happened to need.

## Confirmed on a second model: Gigaset N300A IP (2026-12-05, fork PiAir/gigaset-directory)

A Gigaset **N300A IP** (web UI titled "COMFORT 5xxA IP", N510 IP PRO-
family firmware, Dutch UI, four Comfort 550HX handsets named
`INT 1`-`INT 4`, handset firmware 133.5) serves a
`settings_phonebook_transfer.html` that is identical to the C530 IP's
apart from two translated alert texts: same `handsets[]` JS literal,
same `tdt_function`/`tdt_handset_port`/`tdt_file` form, same
`start_tdt_*` functions. Its page is the second fixture,
`internal/basesync/testdata/settings_phonebook_transfer_n300a.html`.

Live result with the unmodified `ReplacePhonebook` path ("Sync
handsets" button, all four handsets): every handset was wiped and then
received the app's contact list. Because `ReplacePhonebook` skips the
upload when the delete step fails, a successful upload also means the
delete was accepted. **This answers the open question below for this
model**: the delete shape (`tdt_function=3`, port, empty `tdt_file`)
works on real hardware. Side note: the handset's built-in
"Gigaset.net" entry survives the wipe - a system entry, not removed by
the base's own "Verwijderen" (delete) action either.

## Open questions

**Not yet verified live on the C530 IP: the `Effacer` (delete) request/response shape** (confirmed on the N300A IP, see above).
`Client.DeletePhonebook`/`ReplacePhonebook` (added after the "deletions
don't propagate" finding below prompted a deliberate switch to
wipe-then-upload - see "Design change" below) are built from reading the
base's own JS (`start_tdt_delete()` in
`settings_phonebook_transfer.html`) and unit-tested against a fake base,
but **not yet exercised against the real device** - unlike every other
piece of this package, which was live-tested before being trusted. Test
on one handset first, the same way the original upload-merge behavior
was staged (see "Confirmed: upload merges" below), before relying on
"sync all 3" with the new wipe-first behavior. In particular: confirm
`status == 16` ("Directory deleted.") really is what a real delete
returns, and that the base doesn't require anything beyond
`tdt_function=3` + `tdt_handset_port` (an empty `tdt_file` part is sent
to mirror the real form, but its necessity/shape isn't confirmed either).

Residual, lower-stakes unknowns: whether the merge behavior (still used
internally by `UploadPhonebook`, the second half of `ReplacePhonebook`)
holds for a much larger contact list than the household's
~12-and-growing (untested at scale), and whether re-uploading a contact
that already exists locally on the handset (same name, different
number) updates it in place or creates a duplicate (not tested either
way - the live tests so far only added brand-new names).

## Design change: sync now wipes before uploading (2026-08-12)

The "Sync handsets" button originally only uploaded (merged) - see
"Confirmed: upload merges, does not replace" below. That made it safe by
construction, but meant deleting a contact in the app and syncing never
removed it from a handset (confirmed live: a contact deleted from the
app was still present after a sync - a merge-only upload has no way to
express "and also remove this"). The household explicitly chose to
accept the opposite trade-off instead: `internal/web/sync.go`'s
`SyncHandler` now calls `Client.ReplacePhonebook` (delete, then upload)
per handset, so a sync **wipes a handset's entire local phonebook and
replaces it with exactly this app's contact list** - deletions now
propagate, but so does the loss of anything ever added directly on a
handset and never entered into this app. `UploadPhonebook` (merge-only)
is kept as a lower-level method - `internal/basesync` itself is
unopinionated about which mode to use; the destructive choice lives in
`internal/web/sync.go`, not the client package. See `README.md`'s
"Syncing contacts" section for the user-facing warning.

## Confirmed: upload merges, does not replace (2026-08-12, live test)

The single biggest real risk this doc originally flagged. Live-tested by
uploading one clearly-labeled, easy-to-spot test contact ("ZZTestSync
GigasetDirectory", `TEL;HOME:0600000099`) to the **Salon** handset (port
0), which had 12 pre-existing local contacts noted beforehand (household
member's own memory, not a fresh device dump, but specific: "Aux
Randonneurs", "Bureau", "Carine David", "Dd", "Helene", "Ma Soeur", and
others). Physically checked on the handset afterward: **the test
contact was added, and all 12 original contacts were still present** -
confirmed by the household member directly. **Upload merges into the
existing local phonebook; it does not replace/wipe it.** This was
tested on one handset only, with a one-contact file; "sync all 3" and
larger real contact lists are the next things to exercise (see
`CLAUDE.md`/plan for the staged verification this doc's testing is part
of), but the mechanism-level question - replace vs. merge - is now
answered with real evidence, not a guess. `UploadPhonebook` itself is
unchanged and still merges - it's now just the second step of
`ReplacePhonebook`, called after an explicit `DeletePhonebook`; see
"Design change" above for why the shipped "Sync handsets" button no
longer uses `UploadPhonebook` on its own.

## Confirmed on real hardware (2026-08-12, HAR capture)

**Handset discovery** - `GET /settings_phonebook_transfer.html`
(authenticated) embeds a plain JS array literal:
```js
handsets[0]=new Array();
handsets[0][0]='Salon';       // display name
handsets[0][1]=0;             // port - the value POSTed as tdt_handset_port
handsets[0][2]=1;              // internal extension number (unused here)
...
handsets[1][0]='Delphine'; handsets[1][1]=1; ...
handsets[2][0]='Sébastien'; handsets[2][1]=2; ...
```
Real captured values: **Salon→port 0, Delphine→port 1, Sébastien→port
2** - the same three names as this project's own SIP extensions from the
Asterisk work this whole project grew out of. Re-confirmed live
2026-08-12 (see below), including extra per-handset fields not
previously noted (`[...][10]='C530H'`, `[...][11]='107.37'` - handset
model and firmware version; not used by this package).
`internal/basesync.Client.Handsets` parses this live on every call
(scraped via a tightly-scoped regex, not a general parser - see
`parseHandsets` in `client.go`, tested against a real captured fixture
at `internal/basesync/testdata/settings_phonebook_transfer.html`)
rather than hardcoding these three, so a re-paired or added handset is
picked up automatically.

**Upload/delete** - `POST /settings_phonebook_transfer.html`,
`multipart/form-data`, three fields: `tdt_function` (`2`=upload/
"Transfert", used by `Client.UploadPhonebook`; `3`=delete/"Effacer", used
by `Client.DeletePhonebook` - see "Design change" above; `1`=download/
"Enregistrer" is the only one still not implemented, no use case),
`tdt_handset_port` (from discovery above), `tdt_file` (the `.vcf` bytes
for an upload - the same `internal/vcard.Encode` output the manual
export uses; empty for a delete, mirroring the real form's
`start_tdt_delete()`, which sets `tdt_file.value = ''` rather than
omitting the field - see the open question above, this delete shape
isn't live-verified yet). Response: `303 See Other` →
`Location: /status.html`.

## Confirmed on real hardware (2026-08-12, live testing) - corrections to the HAR-only findings above

**Auth is cookie-based, not IP-based - the HAR capture's absence of a
`Set-Cookie` was a red herring.** `POST /login.html`, form-urlencoded,
**two** required fields: `password` (the 4-digit PIN) and `language`
(the login `<form>`'s own `<select>`, defaulting to `1`=English - it's
part of the same form a real browser always submits both fields
together). Submitting `password` alone - what an earlier version of
this doc/`internal/basesync.Client.Login` did, reasoning from the HAR
alone - was live-tested and confirmed to leave the base in a dead,
misleadingly-harmless-looking state: `200 OK`, body contains
`var error = 0;` (which reads like "no error"), but **no cookie is
issued and no session is actually created**. With `language` included,
a correct PIN gets back `303 See Other` → `Location: /home.html` plus
`Set-Cookie: key=<numeric token>; path=/; expires=<year 2037>`. A wrong
PIN gets `200 OK` / `var error = 1;` (no cookie). An already-active
session (see below) gets `200 OK` / `var error = 2;` (no cookie) - this
is `ErrSessionBusy`.

`internal/basesync.Client` now attaches a `net/http/cookiejar.Jar` to
its `*http.Client` (`New`) and sends `language=1` on every login
(`Login`) - `language`'s value doesn't matter to this client (it only
ever reads status codes/cookies/embedded JS literals, never renders any
base-served page text), and `1` was chosen because it's the form's own
default and therefore the value every unit is guaranteed to already
have cached (a non-default language can trigger a separate transient
"language pack downloading" state, base error codes `0xA0`/`0xA4`/etc.,
that briefly rejects the very next request even with the correct PIN -
this was the original, HAR-only reason the `language` field was being
omitted, which fixed a real problem but broke login entirely as a
side effect).

**A logout endpoint exists**: `GET /logout.html`, confirmed live to
invalidate the session cookie (a subsequent authenticated request
correctly bounces to login afterward). The base otherwise only frees a
session through **its own ~10-minute idle timeout** (seen in
`home.html`'s JS: `setTimeout('...logout.html...', 600000)`).

Originally `internal/basesync.Client` never called it and left its
session cookie live in the jar for the next sync. **Since 2026-12-05
(fork PiAir/gigaset-directory) every sync logs out at the end**
(`Client.Logout`, deferred in `internal/web/sync.go` right after a
successful login, so it also runs after a failed handset or a closed
browser tab), and the jar is emptied. Reason, observed live on a
Gigaset N300A IP: rebuilding the container threw the cookie away while
the base still held the session, so the first sync from the new
container got `error = 2` (session busy) for up to 10 minutes. The same
session also locked the household out of the base's own web UI after
every sync.

**Repeat login with an already-valid cookie succeeds, but via a
different status code** (confirmed live in production, 2026-08-12, on
the real deployed instance at `lgstraefik01`, whose `basesync.Client` is
a single long-lived instance shared across every "Sync handsets" click -
exactly the "two sync runs close together" case flagged as unverified
in an earlier version of this doc). A second `POST /login.html` from a
client whose jar still holds a valid cookie from an earlier login on the
same run gets `302 Found` → `Location: /home.html` - **not** the `303
See Other` a fresh, cookie-less login gets, and with no new `Set-Cookie`
(the existing one's still good). `Client.Login` originally only
recognized `303`; a real second click hit this and failed with "login
response didn't contain the expected status marker (status 302)" even
though the base had, in its own terms, said yes. Fixed by accepting
either `302` or `303` to `home.html` as success - the exact code doesn't
matter, only the redirect target.

**Explanation for earlier apparent flakiness during live testing**: several
back-to-back manual login attempts (via raw `curl`, before the `language`
fix above) intermixed `error=0` (dead, no session) and `error=2`
(session busy) responses in a way that looked like non-deterministic
device behavior. The actual cause: one of the very first attempts (the
one that happened to include `language=1`) *did* succeed and issued a
real cookie - which was then never logged out - so every subsequent
fresh attempt from a *different* client context (a new `curl` invocation
with an empty cookie jar) collided with that still-open session and got
`error=2`. Not a device bug or a race - just a session that outlived the
single request that created it. `GET /logout.html` (see above) resolved
it once identified.

The same thing happened again, worse, right before the "sync all 3"
test below: `error=2` persisted even after confirming no browser tab was
actively logged in. Root cause that time: a **forgotten local dev
server process from earlier in the same work session**, started with
real `PHONEBOOK_GIGASET_BASE_URL`/`_PIN` values for unrelated testing
and never stopped, was still running in the background and evidently
held (or had recently created) a session of its own. Lesson for anyone
debugging "session busy" against this base in the future: it's not just
browsers and one-off scripts that can hold the single session slot - any
forgotten `gigaset-directory` (or `basesync`-based) process configured
against the same real base is a suspect. `ps aux | grep gigaset` (or
equivalent) before assuming the base itself is being flaky.

**Completion - status.html's real status codes (this was open question
2; now fully resolved).** `status.html` is a **shared** page used by
several unrelated admin operations (firmware update, profile restore,
directory transfer, ...) - only some status codes are directory-transfer
codes; the rest belong to those other features and should be ignored by
this client. Read directly from the page's own embedded JS
(`var status = N;` plus a `switch`/`if` chain with inline comments - not
inferred from timing):

| Code | Meaning (base's own wording) | Terminal? |
|---|---|---|
| `0` | still running ("Please wait...") | no - keep polling |
| `16` | "Directory deleted." (all entries removed) | yes - success |
| `18` | "N of M directory entries transferred." | yes - success |
| `19` | "Invalid file, not all directory entries have been transferred." | yes - failure |
| `21` | "File not found!" | yes - failure |
| `22` | "File too big. Not all directory entries have been transfered." | yes - failure |
| `23` | "Mobile device not reachable." | yes - failure |
| `24` | "Directory interface already in use." (base's own comment: "should not happen") | yes - failure |
| `25` | "Connection to Handset lost!" | yes - failure |
| `31` | "Not possible. Please try again." (unknown error) | yes - failure |

The base's own client-side rule: **any** code `16`-`31` means "done,
now call `GET /stoptdt.html` to finalize" - `internal/basesync.Client`
mirrors this exactly (`pollStatus` in `client.go`, the
`transferStatus*` constants), returning `nil` for `16`/`18` and a typed
`*ErrTransferFailed{Code, Reason}` for the rest, and calling `finalize`
(→ `stoptdt.html`) unconditionally afterward either way - not just on
success - matching what a real browser does. `pollAttempts`/
`pollInterval` (10 × 2s) remain as an outer safety bound in case
`status.html` never reaches a terminal code at all, which live testing
did not encounter (see below) but which isn't provably impossible.

**Live single-handset test, 2026-08-12**: uploaded a one-contact test
`.vcf` ("ZZTestSync GigasetDirectory", `TEL;HOME:0600000099`) to the
Salon handset (port 0) via the real, corrected `Client`. Result: `status
== 18`, i.e. **"1 of 1 directory entries transferred"** - matching
exactly. First poll (after ~2s) still read `status == 0`; the second
poll already read `18` - the real transfer itself is fast for a
household-sized contact list; most of the previously-observed ~15s/6-
poll HAR timing was the browser's own polling cadence, not actual
transfer duration. Pre-existing baseline noted before this test (per
the user, from memory - not a fresh device dump): 12 contacts in Salon's
local phonebook, including "Aux Randonneurs", "Bureau", "Carine David",
"Dd", "Helene", "Ma Soeur", and others. Physical on-handset verification
afterward confirmed both the test contact and all 12 originals were
present - see "Confirmed: upload merges, does not replace" above.

**"Sync all 3" test, 2026-08-12**: with the single-handset result
confirmed safe, ran the real production path end-to-end - a locally
running `gigaset-directory` instance, one test contact added through the
actual admin UI ("ZZ SyncAllTest", `TEL;HOME:0600000098`), then the
real **"Sync handsets"** button's handler (`POST /admin/sync-handsets`)
against the real base, not the scratch client used for the single-
handset test. Result: all three handsets (Salon, Delphine, Sébastien)
reported `terminé` in sequence, matching the discovery order, no errors.
The feature works end-to-end as shipped.

## Single-session constraint - do not parallelize

Because the base allows exactly one authenticated admin client at a
time, `internal/basesync.Client` performs handset uploads **strictly
sequentially**, reusing one `*http.Client` (and, since 2026-08-12, its
cookie jar - see "Auth" above). Do not "optimize" this into concurrent
per-handset goroutines - it would just make every upload but the first
fail with the session-busy error (`ErrSessionBusy`, base
`error = 2`).
