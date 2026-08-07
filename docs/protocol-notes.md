# Gigaset online directory protocol - notes

This is an **unofficial, reverse-engineered** protocol description. The
official Gigaset spec PDF is gated behind a Gigaset SSO login and could not
be retrieved. This document combines findings from three independent
open-source implementations of the same/sibling protocol, plus real
traffic captured from the target device during development. Treat
anything not marked "confirmed on real hardware" as a working hypothesis.

Tested against: **Gigaset C530 IP, firmware `42.263.00.000.000`** (from
the captured `User-Agent` header).

**End-to-end verification (2026-08-07):** the real `internal/directory`
handler (not the milestone-0 discovery logger) was pointed at by the
real base station. A stored contact's number, called from a real phone,
correctly displayed "LastName FirstName" on the handset's incoming-call
screen - reverse lookup confirmed working end-to-end, not just at the
XML-encoding level. Manual White Pages search from a handset also
correctly returned and displayed a matching contact. One UX note
unrelated to this server: the handset's search form seems to want more
than just a name filled in (e.g. also a city) before it will submit a
search - a device-side form validation quirk, not a directory-protocol
requirement (the server itself works fine with only `ln` filled, per the
Handler tests). One operational note: a base station that received a
malformed/invalid response for a given number during earlier testing
appeared to cache that negative result for a while, surviving even a
fresh server restart - only a base station reboot reliably cleared it
during testing. Worth knowing if a fix during development doesn't seem
to "take effect" on a real device.

## Prior art consulted

- [`mrbidon/go-gigaset-phonebook`](https://github.com/mrbidon/go-gigaset-phonebook) - Go, CSV-backed, specifically for C530-IP.
- [`bseibold/gigaset-online-directory`](https://github.com/bseibold/gigaset-online-directory) - Python/Flask, pluggable backends.
- [`tigerxy/OnlineTelefonbuch`](https://github.com/tigerxy/OnlineTelefonbuch) - PHP, targets the C610/C610A IP; its author references having read the real Gigaset spec.

## Confirmed on real hardware

Captured 2026-08-07 from a live C530 IP base (`10.1.0.252`) pointed at a
raw-request-logging endpoint, triggered by an actual incoming call
(caller number `0614360316`) - **not** a manual directory browse (the
handset UI path for that wasn't found/confirmed during testing):

```
GET /directory?command=get_list&type=pb&fn=*&ln=*&ct=*&st=*&hm=0614360316&nr=*&mb=*&fx=*&sip=*&zc=*&em=*&in=*&bp=*&lang=9&first=1&count=1&mac=7C2F80A86924&reqsrc=auto&handsetid=02B6BB023A&limit=2048
```

Headers:
```
Accept: application/octet-stream, */*
Accept-Language: de
Accept-Charset: iso-8859-1,*,utf-8
Content-Length: 0
Connection: Keep-Alive
User-Agent: C530 IP/42.263.00.000.000
```

Observations:
- **Path is whatever was configured** in the base's "Server address"
  field verbatim (`/directory` here) - it does NOT invent its own fixed
  path. (Earlier testing wrongly suspected this; the real cause of not
  seeing the base's requests initially was that the discovery logger's
  first version only listened on an exact path match and the base's
  first attempts apparently didn't arrive during that window - once
  broadened to catch-all-paths, real traffic showed up on exactly the
  configured path.)
- **One GET request per handset**, not per base - two handsets on the
  same base produced two nearly-simultaneous requests, differing only by
  `handsetid`. Both matched `mac` (the base's MAC). Design implication:
  the server should treat these as idempotent/cheap - no rate limiting
  aggressive enough to reject a legitimate two-handset household within
  the same second.
- Confirms the wildcard convention exactly as hypothesized from prior
  art: reverse lookup = `hm=<number>`, every other field `*`.
- Confirms `command=get_list`, `type=pb`, `first`/`count`/`limit`
  pagination params (`first=1&count=1&limit=2048` on this single-result
  reverse lookup).
- New fields not seen in any prior-art source: `lang` (UI language code,
  `9` = ?, untranslated), `reqsrc` (`auto` for an automatic reverse
  lookup - a manual directory browse/search may send a different value,
  unconfirmed), `mac`, `handsetid`.
- `Accept-Charset: iso-8859-1,*,utf-8` explicitly lists ISO-8859-1 before
  UTF-8. No q-values given, so priority order is ambiguous, but this is
  a signal to test the response encoding against real hardware rather
  than assume UTF-8 is safe by default - if accented characters
  (common in French contact names) render wrong on the handset, try
  ISO-8859-1 first.
- `Content-Length: 0` + `Connection: Keep-Alive` on a GET with no body -
  ordinary, but confirms no request body parsing is ever needed.
- A base station that already made one `hm=<number>` request for a given
  number and got an invalid/non-XML response back appears to **negatively
  cache** that number for a while - a retry with the same number shortly
  after produced no new request at all (raw number just displayed as-is,
  as if no directory were configured). Confirmed real by testing with a
  second, previously-unseen number, which did trigger a fresh request.
  Practical implication: during manual testing, use a number that hasn't
  been queried before if a previous response was wrong/malformed, rather
  than retrying the same number immediately.

**`fn`/`ln` resolved (2026-08-07, real hardware):** the discovery server
returned a crafted entry with `fn=PRENOMTEST`, `ln=NOMTEST` for a fresh
`hm=<number>` reverse lookup. The handset displayed **"NOMTEST
PRENOMTEST"** - i.e. `ln`'s value first, `fn`'s value second. This
confirms **`fn` = first name, `ln` = last name** (matching 2 of the 3
prior-art sources; the Go precedent that had this reversed was wrong for
this device/firmware), and additionally reveals the device's own display
convention is "last name, first name" order - handled entirely by the
handset's rendering, not something the server needs to account for.

**Manual search resolved (2026-08-07, real hardware):**

```
command=get_list&type=pb&fn=*&ln=Test*&ct=Test*&st=*&hm=*&nr=*&mb=*&fx=*&sip=*&zc=*&em=*&in=*&bp=*&lang=9&first=1&count=16&mac=7C2F80A86924&reqsrc=user&limit=2048
```

(from searching name="Test" city="Test" in the handset's White Pages
search form; a second real search for the base owner's actual name/city
produced the identical shape with different values.)

- **`reqsrc=user`** for a manual search vs `reqsrc=auto` for an automatic
  reverse lookup - confirms the two request kinds are distinguishable
  server-side without inferring from which fields are filled, though the
  wildcard pattern alone already made that inferrable too.
- The handset's search form has exactly two fields, **Name** and **City**
  - Name fills `ln` (not `fn` - there is no separate first-name search
    field on the handset), City fills `ct`. Everything else stays `*`.
- Both filled fields carry a **trailing `*`** (`Test*`) - a prefix/
  "starts with" match, not exact or substring. The server's search
  should match this semantic (`LIKE 'value%'`, not `LIKE '%value%'`) to
  behave the way the handset's own UI implies it will.
- **`count=16`** default page size for a browse/search vs `count=1` for
  a single-result reverse lookup - confirms pagination defaults differ
  by request kind, not a fixed constant.

## Handset UI navigation (for the README's setup instructions)

Non-obvious and worth documenting for other self-hosters:
- A **long press** on the handset's Directory key (not a short press,
  which opens the local phonebook) opens the online-directory category
  menu.
- The base's admin UI doesn't expose a distinct "corporate directory"
  slot on this model - there is one "additional provider" slot (name +
  server address), which only becomes reachable from the handset if at
  least one of the **White Pages** / **Yellow Pages** toggles (in that
  same admin section) is enabled. Disabling both hides the custom
  provider entirely, even though its name/URL are still saved. `type=pb`
  in every captured request suggests the custom provider always answers
  as White Pages regardless of which toggle enabled it - Yellow Pages
  behavior (if it differs at the protocol level, e.g. a category filter)
  is untested.
- **HTTP Basic Auth does not work on this model (tested, confirmed
  broken 2026-08-07):** the "additional provider" slot has no
  username/password fields at all on the C530 IP (other Gigaset models'
  manuals document them, per this project's own README credits/research
  - this device just doesn't have them). Enabling
  `PHONEBOOK_DIRECTORY_BASIC_AUTH_USER`/`_PASSWORD` on the server was
  tested against a real C530 IP and broke the directory outright: the
  base never sends any `Authorization` header, so every request gets
  rejected. **Do not enable Basic Auth if you own a C530 IP** - leave
  those two env vars unset. Unknown whether other Gigaset models (the
  ones whose manuals do show those fields) actually work; if you test
  one, please update this note.

## Still unconfirmed

- Whether the XML response's `<entry>` needs an `id` attribute.
- How a second number of the same canonical type (e.g. two mobiles) is
  represented - no prior art source handles this.
- Response encoding preference (see `Accept-Charset` note above).

## Response shape (fn/ln confirmed; other details still hypothesis)

```xml
<?xml version="1.0" encoding="UTF-8" ?>
<list response="get_list" type="pb" reqid="..." total="1" first="1" last="1">
  <entry id="1">
    <fn>...</fn>
    <ln>...</ln>
    <hm>0614360316</hm>
  </entry>
</list>
```

`Content-Type: text/xml; charset=utf-8` (or `iso-8859-1`, pending the
charset question above).
