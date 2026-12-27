# 001 — js-server v1: Spec

This spec implements `intent.md` within the limits of `VISION.md` and `AGENTS.md`. Where this spec says "must", tests must prove it.

## 1. Build and Dependencies
- Go 1.25 or newer (needed for `os.Root` and `http.CrossOriginProtection`). `go.mod` pins the `go` version; `go.sum` is committed.
- Only third-party module: `modernc.org/sqlite` (BSD-3-Clause, pure Go). Its transitive dependencies must also be MIT, BSD, Apache-2.0, or ISC.
- Builds with `CGO_ENABLED=0`. One binary: `js-server`.
- Embedded with `embed`: the runtime header (`runtime.js`), admin HTML templates, and `admin.css`. No modules are embedded.
- Suggested layout (not binding): `cmd/js-server/` (flags, CLI), `internal/store/` (SQLite), `internal/modules/` (loading, assembly), `internal/public/`, `internal/admin/`, `internal/antispam/`, `internal/webhook/`, `internal/cfpurge/`, `examples/`.

## 2. Names and Formats
- **Site name** and **module name**: `^[a-z0-9][a-z0-9-]{0,31}$`. Anything else is rejected (public: `404`; admin: `400`).
- **Origin**: `scheme://host[:port]`, scheme `https` or `http`, no userinfo, path (other than empty or `/`), query, or fragment. Stored normalized: lowercase scheme and host, default port (`:443`/`:80`) removed, no trailing slash. `null` and `*` are rejected. At most 20 origins per site, 253 bytes each. A site may have zero origins; then all its `/t` and `/in` requests are rejected.
- **Timestamps**: UTC RFC 3339 with milliseconds, e.g. `2026-12-26T14:14:42.123Z`.
- **Public error body**: `{"error":"<code>"}` with `Content-Type: application/json`. Codes are fixed strings listed below; no other detail is ever returned. Two exceptions use fixed plain-text bodies (`Content-Type: text/plain; charset=utf-8`): the `/s/<site>.js` `404` (`not found`) and `/healthz` (`ok` / `unavailable`).

## 3. Configuration
Flags configure everything except secrets. Secrets come only from environment variables (never flags, so they do not show in process lists), are never logged, and are never written to SQLite or exports.

### `serve` flags
| Flag | Default | Meaning |
|---|---|---|
| `--public-addr` | `127.0.0.1:8080` | Public listener address (put a reverse proxy / Cloudflare in front). |
| `--admin-addr` | `127.0.0.1:8081` | Admin listener address. Must be a literal IP in one of these ranges only: loopback (`127.0.0.0/8`, `::1`) or Tailscale (`100.64.0.0/10`, `fd7a:115c:a1e0::/48`). Everything else is refused at startup: unspecified addresses (`0.0.0.0`, `::`, empty host), hostnames, RFC 1918 LAN addresses (`10/8`, `172.16/12`, `192.168/16`), other IPv6 ULA (`fc00::/7` outside the Tailscale prefix), link-local, and public unicast. IPv4-mapped IPv6 forms are unmapped before the check. See §9 "Browser access" for why browser admin needs loopback or HTTPS. |
| `--admin-hosts` | derived | Comma-separated `Host` values the admin listener accepts. Default: `127.0.0.1:<port>`, `localhost:<port>`, `[::1]:<port>` for loopback binds, or `<ip>:<port>` otherwise. Add MagicDNS or proxy names here. |
| `--db` | `./js-server.db` | SQLite file path on local disk. Created with mode `0600` if missing. |
| `--modules-dir` | (required) | Folder of module `.js` files. Startup fails if missing or not a directory. |
| `--trusted-proxies` | empty | Comma-separated CIDRs of direct TCP peers allowed to set the client-IP header. Must be set for any proxied deployment (e.g. `127.0.0.1/32,::1/128` for a local reverse proxy); otherwise every visitor shares the proxy's address and the per-IP limit acts as one global limit. Startup logs a warning when this is empty and `--public-addr` is a loopback address. |
| `--client-ip-header` | `CF-Connecting-IP` | `CF-Connecting-IP` or `X-Forwarded-For`. Used only when the peer is a trusted proxy. |
| `--max-body-bytes` | `16384` | Max `/in` body. Allowed range 1024–65536 (browser `keepalive` limit is 64 KiB). |
| `--token-min-age` | `2s` | Minimum age of a timing token when used. |
| `--token-max-age` | `2h` | Maximum age of a timing token when used. |
| `--rate-ip` | `60` | Requests per minute per client IP across `/t` and `/in`. |
| `--rate-token` | `20` | Submissions per timing token within its lifetime (bounds token replay). |
| `--rate-max-keys` | `100000` | Max tracked keys per rate limiter (bounds memory). |
| `--script-max-age` | `300` | Seconds for `Cache-Control: public, max-age=N` on `/s/<site>.js`. |
| `--webhook-allow-cidrs` | empty | CIDRs of private consumers the webhook may reach (e.g. `100.64.0.0/10`, `127.0.0.1/32`). |
| `--cf-purge` | `false` | Enable the Cloudflare single-URL purge hook. |
| `--cf-zone-id` | empty | Required when `--cf-purge` is on. |
| `--public-base-url` | empty | e.g. `https://js.example.com`. Required when `--cf-purge` is on; used only to build purge URLs. |

### Environment secrets
| Variable | Required | Meaning |
|---|---|---|
| `JS_SERVER_TOKEN_KEY` | no | Hex, at least 64 hex chars (32 bytes). HMAC key for timing tokens. If unset, 32 random bytes from `crypto/rand` are generated at startup (tokens then expire on restart). |
| `JS_SERVER_WEBHOOK_URL` | no | One `http`/`https` URL that receives every stored submission; unset means webhooks are off. Treated as a secret because URLs often carry credentials in userinfo or the query: it is never logged or stored in full, and logs show only `scheme://host[:port]`. |
| `JS_SERVER_WEBHOOK_SECRET` | no | At least 32 bytes. If set, webhooks are signed. |
| `JS_SERVER_CF_API_TOKEN` | if `--cf-purge` | Cloudflare API token with Cache Purge permission only. |

Invalid configuration (bad CIDR, bad URL, out-of-range value, missing required secret) stops startup with a clear message and exit code `2`. Error messages name the variable but never print its value.

### CLI client settings
Every command that talks to the admin listener (all except `serve`, `version`, and help) uses one admin base URL, taken from the first of:

1. `--admin-url <url>` flag,
2. `JS_SERVER_ADMIN_URL` environment variable,
3. default `http://127.0.0.1:8081`.

The value must be an absolute `http` or `https` URL with a host, no userinfo, query, or fragment, and a path that is empty or `/`; otherwise the command fails with exit code `2` before any request. This lets the CLI reach a custom port (`http://127.0.0.1:9081`) or the HTTPS name published by `tailscale serve` (`https://host.tailnet.ts.net`); that name must also be listed in the server's `--admin-hosts`.

## 4. SQLite
Opened with `modernc.org/sqlite`. On every connection: `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=5000`, `synchronous=NORMAL`. All SQL is parameterized; no SQL string is ever built from input.

Schema version is tracked in `PRAGMA user_version`. Version `0` → apply the v1 schema in one transaction and set `1`. Version `1` → nothing. Higher → refuse to start.

```sql
CREATE TABLE sites (
  name       TEXT PRIMARY KEY,
  created_at TEXT NOT NULL
);

CREATE TABLE site_origins (
  site   TEXT NOT NULL REFERENCES sites(name) ON DELETE CASCADE,
  origin TEXT NOT NULL,
  PRIMARY KEY (site, origin)
);

CREATE TABLE site_modules (
  site   TEXT NOT NULL REFERENCES sites(name) ON DELETE CASCADE,
  module TEXT NOT NULL,
  PRIMARY KEY (site, module)
);  -- a row means "enabled"

CREATE TABLE submissions (
  id              INTEGER PRIMARY KEY,
  site            TEXT NOT NULL,
  module          TEXT NOT NULL,
  origin          TEXT NOT NULL,
  received_at     TEXT NOT NULL,
  data            TEXT NOT NULL,            -- compact JSON object
  webhook_status  TEXT NOT NULL,            -- 'none' | 'pending' | 'delivered' | 'failed'
  webhook_attempts INTEGER NOT NULL DEFAULT 0,
  webhook_next_at TEXT                      -- next attempt time while 'pending'
);
CREATE INDEX submissions_site_id ON submissions(site, id);
CREATE INDEX submissions_pending ON submissions(webhook_status, webhook_next_at);
```

- `submissions` has no foreign key to `sites`. Deleting a site removes its origins and switches but keeps its submissions; this is stated in the admin UI next to the delete button.
- Every admin write that touches more than one table or more than one row runs in a single SQLite transaction and is either fully applied or not at all. In particular, creating a site inserts the `sites` row and all its `site_origins` rows in one transaction, and replacing a site's origins deletes the old rows and inserts the new ones in one transaction. In-memory caches are rebuilt only after the commit succeeds.
- No IP address, user agent, cookie, or other visitor identifier is stored.
- Nothing is deleted automatically. Operators prune with ordinary SQLite tools if they want to.

## 5. Modules (`--modules-dir`)
- A module is a regular file `<name>.js` directly inside `--modules-dir`, where `<name>` matches the module name rule. Subdirectories and non-matching names are ignored and reported as skipped.
- The folder is opened with `os.OpenRoot`; every read goes through that root, so `..` paths and symlinks resolving outside the folder fail. After opening, the file must `Stat` as a regular file. A request never names a file: module names come only from the folder listing and are validated before use.
- Each file must be at most 256 KiB and valid UTF-8. A failing file is skipped with a reason (`too_large`, `not_utf8`, `not_regular`, `outside_dir`, `read_error`); other files still load.
- Modules are trusted operator code and are not parsed or checked. A syntax error in one module breaks that site's whole script; the admin site page links to the assembled script so the operator can check it.
- **Load** happens at startup and on explicit reload only (no file watching). If the folder is missing or unreadable at reload, the reload fails and the previously loaded set stays active.
- Switches for modules that are not currently loaded stay in SQLite, are shown as `missing` in admin, and are left out of scripts and refused by `/in`.

### Script assembly
For each site, the in-memory cache holds `body` and `etag`. The whole cache is rebuilt and swapped atomically after any site create/delete, switch change, or reload. Modules appear in ascending name order. The exact layout:

```js
/* js-server: <site> */
(function () {
var JSS_SITE = "<site>";
<runtime.js>
/* module: <name> */
(function (jss) {
<module source>
})(jss("<name>"));
/* module: <name2> */
...
})();
```

- A newline always follows the runtime and each module source, so a trailing `//` comment cannot swallow the closing `})`.
- `etag` is `"` + lowercase hex `sha256(body)` + `"` (a strong ETag).
- A site with no enabled modules still gets the runtime-only script.

### Runtime header (`runtime.js`)
Plain ES5-compatible JavaScript, no globals, no `eval`, no `new Function`, no inline scripts or styles, no cookies or storage. It reads `document.currentScript.src` once at load to get the server origin, uses `JSS_SITE` (the server writes it as a JSON-encoded string), and declares `var jss = function (moduleName) { ... }`, which returns:

| Member | Behaviour |
|---|---|
| `site`, `module` | Strings. |
| `warm()` | Starts fetching a timing token if there is no fresh one. Never throws. |
| `send(data, opts)` | `data` is a plain JSON-serializable object; `opts.hp` is the honeypot value (default `""`). Waits for a token, waits until the token is at least `min_age_ms` old, then POSTs. Resolves `{ok: boolean, status: number}`; never rejects. |

One token is shared by all modules on the page. It is refreshed when older than `max_age_ms - 60000` or after any `403`/`429` response. No automatic retries.

**Request shape** (so `Referrer-Policy` cannot break the `Origin` check): every request is `fetch()` with `mode: "cors"`, `credentials: "omit"`, `referrerPolicy: "no-referrer"`, and for `/in` additionally `method: "POST"`, `keepalive: true`, and `Content-Type: text/plain;charset=UTF-8`. Cross-origin CORS-mode fetches always carry the real `Origin`, whatever the page's `Referrer-Policy`. `text/plain` keeps the POST a simple request with no preflight. The runtime never uses `navigator.sendBeacon`, HTML form posts, or image pixels: those are no-cors requests whose `Origin` becomes `null` under `Referrer-Policy: no-referrer`.

### Examples
- `examples/beacon.js`: on load calls `warm()`; on click of any element with `data-jss-beacon="<label>"` (label ≤ 64 chars) sends `{"event":"click","label":"<label>","path":location.pathname}`.
- `examples/popover.js`: adds a small fixed-position feedback button; opening it calls `warm()`; the form has a message textarea (≤ 2000 chars) and a visually hidden honeypot input (`tabindex=-1`, `autocomplete=off`, `aria-hidden=true`) passed as `opts.hp`. Sends `{"message":"...","path":location.pathname}`. Builds DOM with `createElement`/`textContent` and sets styles through `element.style` only (no `innerHTML`, no `<style>` elements, no `style` attributes in markup), so it works under a strict CSP. Mobile friendly and keyboard accessible.
- Both are generic and contain no business logic.

## 6. Public Listener
Registered on its own `http.ServeMux`. Only these routes exist; everything else is `404 {"error":"not_found"}`. Every response sets `X-Content-Type-Options: nosniff`. No response sets a cookie.

### `GET|HEAD /s/<site>.js`
- Unknown or invalid site: `404`, `Cache-Control: no-store`, text body `not found`.
- Otherwise served with `http.ServeContent` (handles `If-None-Match` → `304` and `HEAD`) and headers `Content-Type: application/javascript; charset=utf-8`, `ETag`, `Cache-Control: public, max-age=<script-max-age>`.
- Not rate limited and needs no `Origin` (it is a cacheable `<script>`). Never contains a timing token.

### `GET /t/<site>`
1. Invalid or unknown site → `404 not_found`.
2. `Origin` missing, `null`, or not registered for the site → `403 origin`.
3. Client IP derived (see below) → `400 bad_request` on failure; per-IP limit → `429 rate_limited`.
4. `200` with `{"token":"...","min_age_ms":2000,"max_age_ms":7200000}`.

Headers: `Cache-Control: no-store`, `Vary: Origin`, and, only when step 2 passed, `Access-Control-Allow-Origin: <exact request origin>`. Never `*`, never credentials headers.

### `POST /in/<site>/<module>`
Checks run in this order; the first failure answers:

| # | Check | Failure |
|---|---|---|
| 1 | Valid names; site exists; module is enabled for the site and loaded | `404 not_found` |
| 2 | `Origin` registered for the site (missing, `null`, unlisted rejected) | `403 origin` |
| 3 | Client IP derived (see below), then per-IP rate limit | `400 bad_request` / `429 rate_limited` |
| 4 | Media type is `text/plain` (charset absent or `utf-8`) | `415 content_type` |
| 5 | Body ≤ `--max-body-bytes` (`http.MaxBytesReader`) | `413 too_large` |
| 6 | Body is a JSON object `{"t": string, "hp": string, "data": object}`; unknown top-level keys rejected | `400 bad_request` |
| 7 | `hp` is empty | `202 {"ok":true}` but **nothing stored** (silent drop, logged as `honeypot`) |
| 8 | Token valid for this site and origin and age within bounds | `403 token` |
| 9 | Per-token rate limit | `429 rate_limited` |
| 10 | Insert row in a committed transaction | `500 internal` |
| 11 | Respond `202 {"ok":true}`, then wake the webhook worker | — |

Other methods on `/in/...` (including `OPTIONS`) → `405` with `Allow: POST`; no preflight is supported because the runtime only sends simple requests. Responses set `Cache-Control: no-store`, `Vary: Origin`, and the exact `Access-Control-Allow-Origin` only when check 2 passed. `data` is stored as the received object passed through `json.Compact`: insignificant whitespace is removed, while keys, key order, and values stay exactly as sent.

### `GET /healthz`
`200` text `ok` if a SQLite ping succeeds, else `503` text `unavailable`. `Cache-Control: no-store`.

### Timing token
Format: `v1.<issued_unix_ms>.<nonce>.<mac>` where `nonce` is 16 bytes from `crypto/rand` and `nonce` and `mac` are unpadded base64url. `mac = HMAC-SHA256(key, "v1|" + site + "|" + origin + "|" + issued + "|" + nonce)`. Verification recomputes the MAC from the request's site and normalized `Origin` and compares with `hmac.Equal`, then checks `min_age ≤ now − issued ≤ max_age`. Any parse error fails. The server keeps no token state except the per-token rate counter.

### Client IP and rate limits
- **Client IP**: if the TCP peer address is inside `--trusted-proxies`, read `--client-ip-header`. For `CF-Connecting-IP`, the value must be one valid IP. For `X-Forwarded-For`, join all header values, walk entries right to left, skip entries inside `--trusted-proxies`, and take the first other entry, which must be a valid IP. Missing or invalid → `400 bad_request`. If the peer is not trusted, its address is used and headers are ignored. IPv6 addresses are keyed by their `/64`.
- **Operator note** (in README and `--help`): when trusting a local reverse proxy, that proxy must only accept traffic from Cloudflare or must overwrite the header, otherwise visitors can choose their own IP.
- **Limiters**: fixed one-minute windows for IP; for tokens, a counter per nonce that lives until the token's `max_age` ends. Each limiter is a mutex-guarded map capped at `--rate-max-keys`. When a new key arrives and the map is full, the limiter sweeps expired entries only if its last sweep was at least one minute ago (it records the sweep time); otherwise it does not scan the map. If no sweep is due, or the map is still full after the sweep, the request is rejected with `429` (fail closed rather than grow memory or burn CPU scanning every request). Existing keys are always updated without a sweep. Rate state is in memory only and resets on restart.

## 7. Webhooks
Off unless `JS_SERVER_WEBHOOK_URL` is set; then new rows get `webhook_status='pending'`, `webhook_next_at=received_at`; otherwise `'none'`.

- **Worker**: one goroutine. It is woken after each insert and also checks every 30 s. It loads `pending` rows with `webhook_next_at <= now` in `id` order (batch of 50) and delivers them one at a time. Rows left `pending` by a restart are picked up the same way. This is the only background writer and it only changes `webhook_*` columns.
- **Attempts**: up to 3. A `2xx` response → `delivered`. Otherwise the next attempt is 30 s, then 5 min later; after the 3rd failure → `failed`. Failed rows stay visible in admin and exports; there is no automatic replay.
- **Request**: `POST`, `Content-Type: application/json`, `User-Agent: js-server`, body:
  `{"id":1,"site":"blog","module":"popover","origin":"https://blog.example.com","received_at":"...","data":{...}}`
- **Signing** (when `JS_SERVER_WEBHOOK_SECRET` is set): headers `X-JS-Server-Timestamp: <unix seconds>` and `X-JS-Server-Signature: sha256=<hex HMAC-SHA256(secret, timestamp + "." + body)>`. Consumers should compare in constant time and reject old timestamps.
- **HTTP client**: total timeout 10 s; dial timeout 5 s; `Proxy: nil` (environment proxies ignored so the IP check applies to the real peer); response body read at most 64 KiB then discarded; at most 3 redirects, `http`/`https` only.
- **SSRF guard**: the `net.Dialer.Control` hook checks the actual IP being dialed after DNS resolution, so every connection, including each redirect hop, is checked.
  - Always blocked: unspecified, link-local (`169.254.0.0/16` including `169.254.169.254`, `fe80::/10`), multicast, broadcast, `fd00:ec2::254`, IPv4-mapped forms of these.
  - Blocked unless inside `--webhook-allow-cidrs`: loopback, private (`10/8`, `172.16/12`, `192.168/16`, `fc00::/7`), CGNAT `100.64.0.0/10` (Tailscale), and other non-global addresses.
  - Allowed: global unicast.
  - `--webhook-allow-cidrs` cannot unblock the always-blocked ranges; startup fails if it overlaps them.
- Logs record submission id, attempt, and HTTP status or error class only — never the body, the full URL, the secret, or signatures.

## 8. Cloudflare Purge Hook
Off by default. When `--cf-purge` is on, after each cache rebuild the server compares old and new `ETag`s and, for each site whose script changed or was removed, sends `POST https://api.cloudflare.com/client/v4/zones/<zone>/purge_cache` with `{"files":["<public-base-url>/s/<site>.js"]}` and `Authorization: Bearer <token>`. It runs asynchronously, with a 10 s timeout, and logs only the site and HTTP status. Failures do not undo the change. The API base URL is a package-internal value that tests replace with an `httptest` server.

## 9. Admin Listener
Its own `http.ServeMux`, its own `http.Server`. Never registered on the public mux.

### Middleware (applies to every admin route, in order)
0. **Common headers**: every admin response — HTML, JSON API, exports, `/admin.css`, redirects, and every error (`403`, `404`, `405`, `415`, `500`) — sets `X-Content-Type-Options: nosniff`. This is set before any other check so rejected requests carry it too.
1. **Host check**: `Host` must case-insensitively equal one of `--admin-hosts`, else `403` (blocks DNS rebinding).
2. **Cross-origin write check**: `http.CrossOriginProtection` — unsafe methods are rejected with `403` if `Sec-Fetch-Site` is present and not `same-origin`/`none`, or, when it is absent, if `Origin` is present and does not match `Host`. `Origin: null` never matches. Requests with neither header (CLI, curl) pass. No bypass or exception is configured.
3. **Method rule**: `GET`/`HEAD` routes never change state; state changes use `POST`, `PUT`, or `DELETE` only. Wrong method → `405`.
4. Request bodies capped at 64 KiB.

A `403` from steps 1–2 on an HTML route returns a short plain-text page that names the reason (`host not allowed` or `cross-origin request rejected; open the admin over loopback or HTTPS`). JSON routes return `{"error":"forbidden"}`.

### Browser access (loopback or HTTPS only)
Admin HTML pages send `Referrer-Policy: no-referrer` (required by `AGENTS.md`). Under that policy a browser HTML form `POST` sends `Origin: null`. Browsers send `Sec-Fetch-Site` only to potentially trustworthy origins (HTTPS, `localhost`, `127.0.0.0/8`, `::1`). So:

| How the browser reaches admin | `Sec-Fetch-Site` | Form `POST` result |
|---|---|---|
| `http://127.0.0.1:8081` / `http://localhost:8081` (directly or via SSH tunnel) | `same-origin` | accepted |
| `https://<name>` via `tailscale serve` or another TLS reverse proxy to the loopback admin listener | `same-origin` | accepted |
| plain `http://<tailscale-ip-or-name>:8081` | absent; `Origin: null` | `403` (fails closed) |

This is the intended, documented behaviour: browser admin requires a loopback or HTTPS origin; the plain-HTTP non-loopback case is rejected rather than weakened. The JSON API and CLI send neither header and work over any allowed admin address. Operator docs (README and `--help` for `--admin-addr`/`--admin-hosts`) state this and give the recommended Tailscale setup: keep `--admin-addr 127.0.0.1:8081`, run `tailscale serve` to publish it over HTTPS on the tailnet, and add the MagicDNS name (e.g. `host.tailnet.ts.net`) to `--admin-hosts`. If the proxy rewrites `Host`, list the value that actually arrives. Startup logs a warning when `--admin-addr` is not loopback, saying browser forms will be rejected unless reached through HTTPS.

### Admin HTML
Server-rendered with `html/template` (auto-escaping); no JavaScript. Headers on every HTML response:
`Content-Security-Policy: default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`.

| Route | Purpose |
|---|---|
| `GET /` | Sites list, loaded modules, skipped files from last load, Reload button. |
| `GET /admin.css` | Embedded stylesheet, `Content-Type: text/css; charset=utf-8`. |
| `GET /sites/{site}` | Origins, module switches (with `missing` markers), script URL path and `ETag`, last 50 submissions. |
| `POST /sites` | Form `name`, `origins` (one per line). |
| `POST /sites/{site}/origins` | Form `origins` (replaces the list). |
| `POST /sites/{site}/modules/{module}` | Form `enabled=on|off`. |
| `POST /sites/{site}/delete` | Delete site (submissions kept). |
| `POST /reload` | Reload `--modules-dir`. |
| `GET /submissions` | Query `site`, `module`, `after_id`, `limit` (≤ 500). Submission data shown as escaped JSON text in `<pre>`. |

Successful `POST`s redirect with `303` to the relevant page. Validation errors re-render the page with `400` and a plain message.

### Admin JSON API
Writes require `Content-Type: application/json` (else `415`); unknown JSON fields are rejected. Errors are `{"error":"<message>"}` with `400`, `404`, `405`, `409` (site exists), `415`, or `500` (generic message; details only in logs).

| Method and path | Body / query | Success |
|---|---|---|
| `GET /api/sites` | — | `200 [{"name","origins":[],"modules":[],"etag"}]` |
| `POST /api/sites` | `{"name","origins":[]}` | `201` site object |
| `GET /api/sites/{site}` | — | `200` site object |
| `PUT /api/sites/{site}/origins` | `{"origins":[]}` | `200` site object |
| `PUT /api/sites/{site}/modules/{module}` | `{"enabled":true}` | `200` site object (enabling a module that is not loaded → `400`) |
| `DELETE /api/sites/{site}` | — | `204` |
| `GET /api/modules` | — | `200 {"modules":[{"name","bytes","sha256"}],"skipped":[{"file","reason"}]}` |
| `POST /api/reload` | — (no body) | `200 {"modules":[...],"skipped":[...],"changed_sites":[]}` |
| `GET /api/submissions` | `site`, `module`, `after_id`, `limit` (default 100, max 1000) | `200 [submission]` |
| `GET /api/export` | `format=jsonl|json` (default `jsonl`), `site`, `module`, `after_id` | streamed |

A submission object: `{"id","site","module","origin","received_at","data","webhook_status","webhook_attempts"}`.

**Export**: rows in ascending `id`. `jsonl` → `Content-Type: application/jsonl`, one object per line. `json` → `application/json`, one array. Both set `Content-Disposition: attachment; filename="submissions.<ext>"` and stream from the database cursor.

### One data path
A single internal service type (e.g. `app.Service`) owns all actions: `CreateSite`, `SetOrigins`, `SetModule`, `DeleteSite`, `Reload`, `ListSites`, `GetSite`, `ListModules`, `ListSubmissions`, `Export`. Admin HTML and JSON handlers are thin adapters over it. The CLI calls the JSON API (not the database), so the running server's caches always rebuild.

### CLI
Every client command calls exactly one admin JSON API endpoint, using the base URL from §3 "CLI client settings". `--admin-url` is accepted by each client command (after the command name).

| Command | API call |
|---|---|
| `js-server serve [flags]` | — (runs the server; §3) |
| `js-server site list` | `GET /api/sites` |
| `js-server site show <name>` | `GET /api/sites/{site}` |
| `js-server site add <name> [--origin <origin>]...` | `POST /api/sites` |
| `js-server site origins <name> <origin>...` | `PUT /api/sites/{site}/origins` |
| `js-server site origins <name> --clear` | `PUT /api/sites/{site}/origins` with `{"origins":[]}` |
| `js-server site remove <name>` | `DELETE /api/sites/{site}` |
| `js-server module list` | `GET /api/modules` |
| `js-server module enable <site> <module>` | `PUT /api/sites/{site}/modules/{module}` `{"enabled":true}` |
| `js-server module disable <site> <module>` | `PUT /api/sites/{site}/modules/{module}` `{"enabled":false}` |
| `js-server reload` | `POST /api/reload` |
| `js-server submissions list [--site <s>] [--module <m>] [--after-id <n>] [--limit <n>]` | `GET /api/submissions` |
| `js-server export [--format jsonl\|json] [--site <s>] [--module <m>] [--after-id <n>]` | `GET /api/export` |
| `js-server version` | — (local only) |

- **Origins**: `site origins <name>` replaces the whole list. It needs either one or more origins or `--clear` (which sets zero origins). Giving neither, or both, is a usage error (exit `2`) and sends no request, so the list is never emptied by accident.
- **Submissions**: `--limit` defaults to the API default (100) and must be 1–1000; `--after-id` must be a non-negative integer. Bad values are usage errors (exit `2`).
- **Output**: client commands print the API's JSON response (indented) to stdout; `site remove` prints nothing on `204`; `export` writes the stream unchanged.
- **Version**: `js-server version` prints one line, `js-server <version>`, to stdout and exits `0`. `<version>` is the main module version from `runtime/debug.ReadBuildInfo` (e.g. `v1.0.0`, or `(devel)` for local builds). It never contacts the server.
- **Help**: `-h` or `--help` prints usage to stdout and exits `0`. At the top level (`js-server -h`) it lists all commands; after a command (`js-server site add -h`) it shows that command's arguments and flags. `js-server` with no command, an unknown command, an unknown flag, or a wrong argument count prints a one-line error plus short usage to stderr and exits `2`.
- **Exit codes**: `0` success; `1` API error (non-`2xx`; the API's `error` message is printed to stderr) or network error; `2` usage error, including an invalid `--admin-url` or `JS_SERVER_ADMIN_URL`.

## 10. HTTP Servers and Shutdown
| Setting | Public | Admin |
|---|---|---|
| `ReadHeaderTimeout` | 5 s | 5 s |
| `ReadTimeout` | 10 s | 30 s |
| `WriteTimeout` | 15 s | 120 s (exports) |
| `IdleTimeout` | 60 s | 60 s |
| `MaxHeaderBytes` | 16 KiB | 64 KiB |

No `pprof`, `expvar`, or other debug routes. On `SIGINT`/`SIGTERM` both servers `Shutdown` with a 10 s deadline, the webhook worker stops after its current attempt, and the database is closed. Pending webhooks remain `pending` in SQLite.

## 11. Logging
`log/slog` text to stderr. Logged: startup config (no secret values; the webhook target only as `scheme://host[:port]`), startup warnings (empty `--trusted-proxies` with a loopback public listener; non-loopback `--admin-addr`), admin state changes (site created/deleted, origins set, module toggled, reload results), public rejections by reason code with site and module, webhook outcomes, purge outcomes, internal errors with detail. Never logged: secrets, tokens, submission data, visitor IPs, or request bodies.

## 12. Errors (fail closed)
- Every security check that cannot complete (bad header, parse failure, full rate map, unknown token version) rejects the request.
- Public responses carry only the fixed codes above; SQL errors, file paths, and stack traces go only to logs. Handlers recover panics and answer `500 internal`.
- Startup fails on invalid config, unreadable `--modules-dir`, unknown schema version, or failure to bind either listener.

## 13. OWASP Top 10:2025 Controls
| Risk | Controls |
|---|---|
| A01 Broken Access Control | Separate admin mux and listener; admin bind limited to loopback and Tailscale ranges (no LAN or public addresses); browser admin only over loopback or HTTPS (no CSRF bypass); admin `Host` allowlist; `CrossOriginProtection`; no state change on `GET`; module files confined with `os.Root`; names validated; `Origin` allowlist on `/t` and `/in`. |
| A02 Security Misconfiguration | Safe defaults (loopback binds, webhook and purge off); explicit server timeouts and header limits; no debug routes; security headers; exact CORS origin, never `*`, no credentials. |
| A03 Software Supply Chain Failures | One approved dependency with committed `go.sum`; licence check; `govulncheck ./...` in verification; no frontend toolchain. |
| A04 Cryptographic Failures | HMAC-SHA256 tokens and webhook signatures; `crypto/rand` for keys and nonces; `hmac.Equal`; secrets only from env, never stored or logged. |
| A05 Injection | Parameterized SQL only; `html/template` escaping; JSON encoding for exports and webhooks; site name embedded in scripts only after strict validation. |
| A06 Insecure Design | Cacheable script never holds tokens; stateless tokens with min/max age bound to site and origin; honeypot; per-IP and per-token limits with bounded memory and throttled sweeps; multi-table admin writes in one transaction; store-then-respond-then-webhook. |
| A07 Authentication Failures | No authentication by design; the network is the boundary (documented). Visitor submissions are anonymous and rate limited. |
| A08 Software or Data Integrity Failures | Optional signed webhooks with timestamp; strong `ETag` over exact bytes; modules only from the operator's folder. |
| A09 Security Logging and Alerting Failures | Rejections, admin changes, webhook and purge outcomes logged without secrets or visitor data. |
| A10 Mishandling of Exceptional Conditions | Fail-closed checks; generic public errors; panic recovery; reload failure keeps last good module set; webhook SSRF guard on every dial. |

## 14. Verification and Test Plan
All tests use `httptest`, `t.TempDir()`, and temp SQLite files. No test touches the network beyond loopback `httptest` servers; Cloudflare and webhook endpoints are local fakes.

**Listener isolation**
- Every admin route (`/`, `/api/sites`, `/api/export`, `/reload`, …) returns `404` on the public handler.
- Admin startup refuses `0.0.0.0:8081`, `[::]:8081`, `:8081`, a hostname, RFC 1918 addresses (`10.0.0.5`, `172.16.0.1`, `192.168.1.10`), a non-Tailscale ULA (`fd00::1`), link-local (`169.254.1.1`, `fe80::1`), and a public unicast IP (e.g. `203.0.113.5:8081`); accepts `127.0.0.1`, `127.0.0.2`, `::1`, `100.101.102.103`, and `fd7a:115c:a1e0::1`.
- A non-loopback `--admin-addr` and an empty `--trusted-proxies` with a loopback `--public-addr` each log their startup warning.

**Origin allowlist (`/t` and `/in`)**
- Registered origin accepted and echoed exactly in `Access-Control-Allow-Origin`; `Vary: Origin` present.
- Missing, `null`, unlisted, and a registered origin of a different site → `403 origin`, no ACAO header.
- Token issued for one origin fails on another origin of the same site.

**Admin Host and CSRF**
- Unexpected `Host` → `403` on `GET` and `POST`.
- `POST`/`PUT`/`DELETE` with `Sec-Fetch-Site: cross-site` → `403`; with foreign `Origin` and no `Sec-Fetch-Site` → `403`; with neither → allowed.
- Browser form shapes from §9 "Browser access": `POST` with `Sec-Fetch-Site: same-origin` and `Origin: null` → accepted; `POST` with `Origin: null` and no `Sec-Fetch-Site` (plain-HTTP non-loopback) → `403` with the plain-text "open the admin over loopback or HTTPS" message and no state change.
- `GET` on every state-changing path → `405` and no state change.
- API write without `application/json` → `415`.
- Admin HTML responses carry CSP, `X-Frame-Options`, `Referrer-Policy`, `nosniff`; submission data containing `<script>` is rendered escaped.
- `X-Content-Type-Options: nosniff` is present on every admin response: HTML, JSON API, both export formats, `/admin.css`, `303` redirects, and `403` (bad `Host`, cross-site), `404`, `405`, and `415` errors.

**Anti-spam**
- Body over `--max-body-bytes` → `413`; wrong media type → `415`; malformed envelope or extra keys → `400`.
- Non-empty honeypot → `202` and no row stored.
- `/t` sets `Cache-Control: no-store`; `/s/<site>.js` body never contains a token.
- Token: valid accepted; too young, expired, tampered MAC, wrong site, wrong version → `403 token` (with an injectable clock).
- Per-IP limit hit → `429`; per-token limit hit → `429`; full limiter map with no expired entries → `429`.
- Sweep throttling (injectable clock): with a full map, the first new key triggers a sweep that frees expired entries; another new key on a full map less than a minute later does not sweep and gets `429`, even if entries have since expired; after a minute a sweep runs again. Existing keys keep counting while the map is full.
- Client IP: untrusted peer with forged `CF-Connecting-IP`/`X-Forwarded-For` uses the peer address; trusted peer uses the header; `X-Forwarded-For` right-to-left skipping trusted hops; trusted peer with missing or invalid header → `400`; IPv6 grouped by `/64`.

**Scripts and ETag**
- Assembly matches the exact layout; modules ordered by name; trailing `//` comment in a module does not break the wrapper.
- `If-None-Match` with current `ETag` → `304`; `Content-Type` and `nosniff` set.
- `ETag` changes after enable, disable, and after a reload with an edited file; unchanged content keeps the same `ETag`.

**`--modules-dir`**
- Missing directory at startup → error; at reload → error and previous set still served.
- Invalid names, oversized files, invalid UTF-8, subdirectories → skipped with reasons.
- Symlink to a file outside the folder → skipped `outside_dir`; symlink inside the folder → loaded.
- Public paths like `/in/blog/..%2f..%2fetc%2fpasswd` and `/s/../x.js` → `404`.

**Submissions, webhooks, export**
- Accepted submission is in SQLite before the `202` is observed; webhook arrives afterwards at a fake server with correct body and valid signature.
- Slow or failing webhook does not delay the `202`; retries follow the schedule (injectable clock) and end `failed` after 3 attempts; `pending` rows are delivered after a simulated restart.
- SSRF guard blocks `169.254.169.254`, `fe80::1`, loopback and private addresses unless allowed; redirect to a blocked address is blocked; allow-list overlapping link-local is refused at startup.
- JSONL and JSON export: correct content types, ascending ids, `after_id`/`site`/`module` filters, data round-trips, no IP fields.

**Cloudflare purge**
- Off by default (fake server receives nothing). On: exactly the changed site URLs are purged after toggle and reload; token sent only in `Authorization`; not logged.

**Other**
- Schema migration from empty DB sets `user_version=1`; higher version refuses to start.
- Secrets never appear in logs (capture `slog` output in tests) or in SQLite (scan the file bytes). A `JS_SERVER_WEBHOOK_URL` with userinfo and a query string is logged only as `scheme://host[:port]`.
- `/s/<site>.js` `404` and `/healthz` return their fixed plain-text bodies; every other public error is the JSON `{"error":...}` form.
- Stored `data` equals `json.Compact` of the received object (whitespace-padded input stored compact, key order kept).
- CLI commands against an `httptest` admin server produce the same state as the HTML and API paths, including `site show` and `submissions list` with `--site`, `--module`, `--after-id`, and `--limit`.
- CLI admin URL: `--admin-url` beats `JS_SERVER_ADMIN_URL`, which beats the default; an `https://` URL works against an `httptest` TLS server; invalid values (no scheme, `ftp://`, userinfo, query, fragment, non-root path) exit `2` with no request sent.
- CLI `site origins <name>` with no origins and no `--clear`, or with both, exits `2` and sends no request; `--clear` leaves the site with zero origins.
- CLI `version` prints one line and exits `0` without a server; `-h`/`--help` at top level and after a command print usage to stdout and exit `0`; no command, unknown command, unknown flag, or wrong argument count exit `2`; API error exits `1`.
- Transactions: with a test-only SQLite trigger that aborts on a given origin insert, `CreateSite` leaves no `sites` row and `SetOrigins` keeps the previous origin list unchanged; the script cache and `ETag`s are not rebuilt.

**Required commands (fresh output reported before claiming done)**
```
go test -race ./...
go vet ./...
gofmt -l .                 # must print nothing
CGO_ENABLED=0 go build ./...
govulncheck ./...
```
