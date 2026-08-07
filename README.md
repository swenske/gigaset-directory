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

## What it deliberately doesn't do

No multi-admin/RBAC, no CDN dependency, no frontend build step, no TLS
in the app itself, no address/city fields (the protocol supports them;
this app's contact model doesn't yet), no support for a second phone
number of the same type on one contact (see
[`docs/protocol-notes.md`](docs/protocol-notes.md)), only tested against
one Gigaset model/firmware.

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
- `internal/ratelimit` - the per-IP rate limiter shared by the admin
  login endpoint and (available for, if ever needed) the directory
  endpoint.
