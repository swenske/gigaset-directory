# gigaset-directory

A self-hosted online phonebook for Gigaset DECT base stations (tested
against a **Gigaset C530 IP**, firmware `42.263.00.000.000`): contacts
show up in the handset's directory, and incoming calls from a stored
number display the caller's name instead of just their number.

Single Go binary, SQLite (via `modernc.org/sqlite`, no cgo),
server-rendered `html/template` admin UI, vanilla CSS/JS (no CDN, no
build step). Runs as one Docker container.

> The Gigaset directory protocol's official spec is gated behind a
> Gigaset SSO login this project's author couldn't reach. Everything
> here is reverse-engineered from three third-party open-source
> implementations plus traffic captured from a real device during
> development - see [`docs/protocol-notes.md`](docs/protocol-notes.md)
> for exactly what's confirmed vs. still a working hypothesis, and for
> credit to the prior art this leans on.

## Running locally

```sh
go build -o gigaset-directory .
PHONEBOOK_ADMIN_PASSWORD=changeme ./gigaset-directory
```

Open <http://localhost:8080/> for the admin UI. The phone-facing
directory endpoint is at `/directory`.

## Configuration (environment variables)

| Var | Required | Default | Purpose |
|---|---|---|---|
| `PHONEBOOK_ADMIN_PASSWORD` | yes | - | The single admin account's password. Hashed once in memory at startup (PBKDF2-HMAC-SHA256, 600k iterations) - never written to disk. |
| `PHONEBOOK_LISTEN_ADDR` | no | `:8080` | HTTP listen address. |
| `PHONEBOOK_DB_PATH` | no | `/data/phonebook.db` | SQLite database path. |
| `PHONEBOOK_DIRECTORY_PATH` | no | `/directory` | Path the phone-facing endpoint is mounted at. |
| `PHONEBOOK_DIRECTORY_BASIC_AUTH_USER` / `_PASSWORD` | no, but paired | - | Optional HTTP Basic Auth for the phone-facing endpoint. **Off by default, and it should stay off if you own a Gigaset C530 IP: tested against a real one and confirmed broken** - the base has no username/password fields for its "additional provider" directory and never sends an `Authorization` header, so enabling this just makes every real request fail. See [`docs/protocol-notes.md`](docs/protocol-notes.md). Might work on other Gigaset models (untested); setting only one of the two vars fails the app at startup either way. |
| `PHONEBOOK_COUNTRY_CODE` | no | - | Home country calling code, digits only (e.g. `31`, `33`). When set, caller-ID lookup treats national and international spellings of a number as equal (`0612345678` = `+31612345678` = `0031612345678`), however the number was stored. Unset: only digits-only suffix matching, as before. |
| `PHONEBOOK_GIGASET_BASE_URL` / `_PIN` | no, but paired | - | Enables the admin UI's **"Sync handsets"** button (see below), which pushes contacts to each handset's local phonebook via the base station's own admin interface. `_URL` is e.g. `http://10.1.0.252`, `_PIN` is the base's 4-digit admin PIN. Unset (the default): the button is hidden entirely, no dead UI. See [`docs/basesync-notes.md`](docs/basesync-notes.md) for what's confirmed on real hardware (this is a reverse-engineered, unofficial feature). Setting only one of the two vars fails the app at startup. |

## Deploying with Docker

```sh
cp .env.example .env    # set a real PHONEBOOK_ADMIN_PASSWORD
mkdir -p data && sudo chown 65532:65532 data   # distroless-nonroot's fixed UID/GID
docker compose up -d --build
curl -s http://localhost:8080/healthz
```

This app only ever speaks plain HTTP - put it behind a TLS-terminating
reverse proxy for anything beyond a trusted LAN, and see the Basic Auth
note above.

## Setting up the Gigaset base station

1. In the base station's admin web UI, find the online-directory /
   "additional provider" settings (on the C530 IP: under the same
   section as the White Pages / Yellow Pages toggles).
2. Set the **Server address** to `http://<this-server>:8080/directory`
   (adjust host/port). Leave Basic Auth disabled on the server if you
   own a C530 IP - see the config table above.
3. **Enable at least one of White Pages / Yellow Pages** - on this
   model, the custom provider doesn't get its own menu entry and is
   simply unreachable from the handset if both are disabled, even
   though the server address is saved. See
   [`docs/protocol-notes.md`](docs/protocol-notes.md) for more on this.
4. From a handset, **long-press** the Directory key (a short press opens
   the local phonebook instead) to reach the online-directory menu.

If a number doesn't resolve after a config change, and you're sure the
server itself is answering correctly, try rebooting the base station -
it (or the handsets) appear to cache a negative result for a number that
previously got a bad response, even across this server's own restarts.

## Syncing contacts to a handset's local phonebook (optional)

The live online-directory search above works, but some handsets require
filling in extra fields (e.g. a city) just to search by name - if that's
annoying, you can instead push contacts directly into each handset's
**local** phonebook, either automatically or by hand.

### Automatically, with the "Sync handsets" button

Set `PHONEBOOK_GIGASET_BASE_URL` and `PHONEBOOK_GIGASET_BASE_PIN` (see
the config table above) and a **"Sync handsets"** button appears in the
admin UI. Clicking it opens a modal showing live progress while this app
logs into the base station's own admin interface, discovers every
registered handset, and for each one: **wipes its entire local
phonebook, then uploads the current contact list.**

**This is destructive - read this before your first use.** A contact
added directly on a handset (not through this app) is erased on every
sync, with no way to get it back. This is a deliberate trade-off, not a
bug: the base's upload-only action *merges* rather than replaces (see
[`docs/basesync-notes.md`](docs/basesync-notes.md)), which is safe but
means a contact deleted in this app never disappears from a handset -
merging can only add or update, never remove. Wiping first is the only
way to make deletions actually propagate. If you'd rather never risk a
handset-only contact, don't use this button - use the manual export
below on just the handsets you mean to update, or keep every contact you
care about entered in this app instead of directly on a handset.

This drives an undocumented, reverse-engineered part of the base
station's admin interface (not the phone-facing protocol the rest of
this app implements) - see [`docs/basesync-notes.md`](docs/basesync-notes.md)
for exactly what's confirmed on real hardware. Also note: only one
client can be logged into the base's admin interface at a time, so a
sync can fail if someone else has the base's own web UI open at that
moment; just retry.

### Manually, via the base station's own page

1. In the admin UI, click **"Export .vcf for handsets"** to download
   `contacts.vcf`.
2. On the base station's own admin web page (not this app), go to
   `http://<base-ip>/settings_phonebook_transfer.html`.
3. Upload the downloaded file there, selecting the target handset.
4. Repeat per handset (once for each handset registered on the base).

Useful if you'd rather not give this app your base station's PIN, want
to sync just one handset without the rest, or specifically want the
safer **merge** behavior (add/update only, never wipe) instead of what
the "Sync handsets" button does - the base's own page merges when you use
its "Transfert" button directly, only wiping if you separately use its
"Effacer" button yourself. Same underlying `.vcf` format either way -
see [`docs/vcard-notes.md`](docs/vcard-notes.md) for exactly how the
format was confirmed against real hardware.

## What it deliberately doesn't do

No multi-admin/RBAC, no CDN dependency, no frontend build step, no TLS
in the app itself, no address/city fields (the online-directory protocol
supports them; this app's contact model doesn't yet), no support for a
second phone number of the same type on one contact **in the
online-directory feed specifically** (the vCard export has no such
limit - see [`docs/vcard-notes.md`](docs/vcard-notes.md) vs.
[`docs/protocol-notes.md`](docs/protocol-notes.md)), only tested against
one Gigaset model/firmware. The "Sync handsets" button doesn't preserve
anything handset-local - it's a full wipe-and-replace on every run, not
a merge; see "Syncing contacts" above before enabling it.

## Layout

- `internal/store` - SQLite schema/queries: contact CRUD, name search,
  reverse number lookup.
- `internal/auth` - the single admin account: password hashing,
  sessions, login/logout.
- `internal/web` - the admin UI: contact list/add/edit/delete, login -
  templates and static assets, all `go:embed`-ed into the binary.
- `internal/directory` - the phone-facing protocol handler: query
  dispatch (reverse lookup / search / browse), XML encoding, optional
  Basic Auth.
- `internal/vcard` - encodes contacts as a vCard 2.1 file for a
  handset's local phonebook (see "Syncing contacts..." above).
- `internal/basesync` - drives the base station's own admin interface to
  automatically push a phonebook to each handset (`docs/basesync-notes.md`).
- `internal/ratelimit` - the per-IP rate limiter shared by the admin
  login endpoint and (available for, if ever needed) the directory
  endpoint.
