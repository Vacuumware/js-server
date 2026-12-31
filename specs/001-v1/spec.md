# 001 — js-server v1: Spec

This spec implements `intent.md` within the limits of `VISION.md` and `AGENTS.md`. Where this spec says "must", tests must prove it.

**Scope.** v1 is exactly what `intent.md` lists, and nothing else: `jss up` with a public and a loopback-only status listener; the public routes in §7; the CLI commands in §3; the read-only status page and `/export.jsonl` in §8. Anything not listed is out of scope.

## 1. Build and Dependencies
- Go 1.24 or newer (for `os.Root`). `go.mod` pins the `go` version; `go.sum` is committed.
- Only third-party module: `modernc.org/sqlite` (BSD-3-Clause, pure Go). Its transitive dependencies must also be MIT, BSD, Apache-2.0, or ISC.
- Builds with `CGO_ENABLED=0`. One binary: `jss`. The project, repo, and Go module path stay `js-server` (`Vacuumware/js-server`).
- Embedded with `embed`: the runtime header (`runtime.js`), the status page template, and the vendored S-Bahn stylesheet. No modules are embedded.
- Suggested layout (not binding): `cmd/jss/` (flags, CLI), `internal/store/` (SQLite, shared read/write functions), `internal/modules/`, `internal/public/`, `internal/status/`, `internal/antispam/`, `examples/popover.js`.

## 2. Names, Formats, Constants
- **Site name** and **module name**: `^[a-z0-9][a-z0-9-]{0,31}$`. Anything else is rejected (public: `404`; CLI: exit `2`).
- **Accepted syntax** (every CLI flag and operator-supplied value). Every value is ASCII only and is stored and compared exactly as given: never trimmed, case-folded, canonicalized, or stripped of default ports or slashes. A value that does not match is rejected with exit `2` before the database is opened or created. An explicitly empty value is invalid unless stated; an omitted optional flag uses its default.
  - Building blocks: **Port** is decimal `1`–`65535`, no sign, no leading zeros. **Hostname** is lowercase RFC 1123: dot-separated labels of 1–63 characters from `[a-z0-9-]`, no leading or trailing hyphen, at most 253 bytes in total, and its last label is not all digits. **IPv4** is a dotted quad of four decimal octets `0`–`255`, no leading zeros. **Bracketed IPv6** is `[` IPv6 address `]`, lowercase hex, no zone. **Host** is a hostname, IPv4, or bracketed IPv6.
  - Commands and flags: command names exactly as listed in §3; flags after the command as `--flag <value>` or `--flag=<value>`; each flag at most once except `--origin`; `-h`/`--help` take no value.
  - `<name>`, `<site>`, `<module>`: the site and module name rule above.
  - **Origin** (`--origin` on `site add`, and the arguments of `site origins`): `http://<host>[:<port>]` or `https://<host>[:<port>]`. No default port (`http` 80, `https` 443), trailing slash, path, query, fragment, or userinfo, because browsers never send them in an `Origin` header. At most 253 bytes each, at most 20 per site, no repeats within a site. Incoming `Origin` headers are compared byte for byte with the stored origins.
  - `--db`, `--modules-dir`: a non-empty path of printable ASCII (`0x20`–`0x7E`, spaces allowed), no NUL or control characters.
  - `--public-addr`: `<host>:<port>` where host is an IPv4, a bracketed IPv6, or `localhost`. Other hostnames, an empty host, and port `0` are rejected.
  - `--status-addr`: `<host>:<port>` where host is an IPv4 address in `127.0.0.0/8`, `[::1]`, or a bracketed IPv6 that is an IPv4-mapped address in `127.0.0.0/8` in any valid lowercase spelling (e.g. `[::ffff:127.0.0.1]` or `[::ffff:7f00:1]`); the mapped form is bound as IPv4 loopback.
  - `--status-hosts`: one or more `<host>[:<port>]` entries separated by single commas, no spaces. The incoming `Host` header is still compared case-insensitively (§8).
  - `--trusted-proxies`: omitted means no trusted proxies; an explicitly empty value is invalid. Otherwise one or more CIDRs separated by single commas, no spaces: `<IPv4>/<prefix>` (prefix `0`–`32`) or `<IPv6>/<prefix>` (unbracketed lowercase IPv6, no zone, prefix `0`–`128`); prefix in decimal without leading zeros; no host bits set (`127.0.0.1/32` and `10.0.0.0/8` are valid, `10.1.2.3/8` is not).
  - `--client-ip-header`: exactly `CF-Connecting-IP` or `X-Forwarded-For`.
  - `--public-url`: `https://<host>[:<port>]`, with no path, trailing slash, query, fragment, or userinfo.
  - `jss export --after-id <n>`: decimal integer `0` to `9223372036854775807`, no sign or leading zeros.
  - `jss version`: no arguments and no flags other than `-h`/`--help`.
  - Any value not matching this syntax is invalid.
- **Timestamps**: stored in SQLite and written by exports as UTC RFC 3339 with milliseconds, e.g. `2026-12-30T08:51:03.123Z`. The status page and `jss status` display them in the process's local time zone (set by `TZ`, e.g. `TZ=Africa/Johannesburg`) followed by the zone abbreviation, e.g. `30 Dec 2026, 10:51 SAST`.
- **Public error body**: `{"error":"<code>"}`, `Content-Type: application/json`, fixed codes only. Exceptions with fixed plain-text bodies: `/s/<site>.js` `404` (`not found`) and `/healthz` (`ok` / `unavailable`).
- **Safe text** (the one escaping rule for CLI and export output): every C0 or C1 control character (U+0000–U+001F, U+007F–U+009F), U+2028, U+2029, and every Unicode format character (category Cf, including bidi controls such as U+202E) is written as `\uXXXX` (lowercase hex; characters above U+FFFF as a UTF-16 surrogate pair). It applies to every untrusted string, including object keys and values at every nesting level of submission `data`. Inside JSON these are standard string escapes, so the output stays valid JSON and decodes back to the original text. `jss export`, `GET /export.jsonl`, `jss status`, `jss site list`, and the status page all use this rule.

Fixed constants:

| Name | Value |
|---|---|
| Max `/in` body | 16 KiB |
| Token min / max age | 2 s / 2 h |
| Per-IP limit (shared by `/t` and `/in`) | 60 requests per minute |
| Per-token limit | 20 submissions per token lifetime |
| Max tracked keys per limiter | 100 000 |
| `/s/<site>.js` `Cache-Control` | `public, max-age=300` |
| Change check interval | 1 s |
| Max module file size | 256 KiB |

## 3. Commands
Every command except `version` takes `--db <path>` (default `./js-server.db`). Flags follow the command name.

| Command | Effect |
|---|---|
| `jss up [flags]` | Runs the server (§4). |
| `jss site add <name> [--origin <origin>]...` | Creates a site with zero or more origins. |
| `jss site list` | One line per site: `name<TAB>origins<TAB>enabled modules` (lists comma-separated). |
| `jss site origins <name> <origin>...` | Replaces the site's origins; at least one origin is required. |
| `jss module enable <site> <module>` | Switches a module on. The module must be in the server's last recorded loaded set. |
| `jss module disable <site> <module>` | Switches a module off. |
| `jss reload` | Requests a module reload and prints the result (§5). |
| `jss export [--after-id <n>]` | Writes submissions with `id > n` (default `0`) as JSONL to stdout (§8). |
| `jss status` | Prints the status page data (§8) as plain text. |
| `jss version` | Prints one line, e.g. `jss v1.0.0 (7cae61c+dirty, 2026-12-31T12:00:00Z)`, from Go's build info: the main module version, then the short `vcs.revision` (with `+dirty` once if modified) and `vcs.time` when recorded. Takes no `--db` and never opens the database. |

- **Help**: `-h`/`--help` prints usage to stdout and exits `0` (top level lists all commands; after a command shows its arguments and flags).
- **Exit codes**: `0` success; `1` runtime error (database missing or unreadable, unknown site, site exists, module not loaded, reload not picked up); `2` usage error (no command, unknown command or flag, wrong argument count, any value not matching the accepted syntax in §2), with a one-line error and short usage on stderr. Usage errors never touch the database.
- Non-`up` commands never create or migrate the database. For commands other than `version`, a missing file or a schema version other than the current one exits `1` ("run `jss up` first").
- Run CLI commands as the same OS user as `up` (e.g. `sudo -u js-server jss site list`).
- **Terminal safety**: `status`, `site list`, and `export` write every untrusted value (origins, file names, submission data keys and values) using the safe-text rule (§2), so stored data cannot send terminal escape sequences or reorder displayed text.

## 4. `up`
Runs in the foreground under systemd (e.g. a `jss.service` unit) or tmux.

| Flag | Default | Meaning |
|---|---|---|
| `--public-addr` | `127.0.0.1:8080` | Public listener address. |
| `--status-addr` | `127.0.0.1:8081` | Status listener. Must be a literal loopback IP (`127.0.0.0/8` or `::1`) with a port. Everything else is refused: unspecified (`0.0.0.0`, `::`, empty host), hostnames (including `localhost`), and all non-loopback IPs. IPv4-mapped IPv6 is unmapped before the check. |
| `--status-hosts` | derived | Comma-separated `Host` values the status listener accepts. Default: `127.0.0.1:<port>`, `localhost:<port>`, and `[::1]:<port>`, where `<port>` is the `--status-addr` port. Any other loopback IP used in `--status-addr` (e.g. `127.0.0.2`) must be added explicitly. Add the `tailscale serve` name (e.g. `phone-host.tailnet.ts.net`) here. |
| `--db` | `./js-server.db` | SQLite file on local disk. |
| `--modules-dir` | (required) | Folder of module `.js` files. |
| `--trusted-proxies` | none | Comma-separated CIDRs of direct TCP peers allowed to set the client-IP header (e.g. `127.0.0.1/32,::1/128` for a local reverse proxy). Without it every proxied visitor shares the proxy's address. A warning is logged when it is omitted and `--public-addr` is loopback. |
| `--client-ip-header` | `CF-Connecting-IP` | `CF-Connecting-IP` or `X-Forwarded-For`. Used only when the peer is a trusted proxy. |
| `--public-url` | unset | Optional, e.g. `https://js.example.com`. An absolute `https` URL with a host and optional port; no userinfo, path, query, or fragment (invalid → exit `2`). Used only to render each site's embed tag (§8); never fetched. |

Startup, in order: set the process umask to `077`; validate flags (invalid → exit `2`, message names the flag); open or create the database (§5); generate the 32-byte token HMAC key with `crypto/rand` (memory only; a restart invalidates open forms); load `--modules-dir` (missing or not a directory → exit `1`); record the load result; build caches; bind both listeners (failure → exit `1`); start the change checker.

On `SIGINT`/`SIGTERM` both servers `Shutdown` with a 10 s deadline, the checker stops, and the database is closed.

| Server setting | Public | Status |
|---|---|---|
| `ReadHeaderTimeout` | 5 s | 5 s |
| `ReadTimeout` | 10 s | 10 s |
| `WriteTimeout` | 15 s | 120 s (export) |
| `IdleTimeout` | 60 s | 60 s |
| `MaxHeaderBytes` | 16 KiB | 16 KiB |

No `pprof`, `expvar`, or other debug routes on either listener.

## 5. SQLite and Change Detection
- Opened with `modernc.org/sqlite`. Every connection: `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=5000`, `synchronous=NORMAL`. Write transactions take the write lock at `BEGIN` (`_txlock=immediate`) so concurrent writers wait instead of failing. All SQL is parameterized.
- **File permissions**: `up` creates a missing database file itself with `O_CREATE|O_EXCL` and mode `0600` before SQLite opens it; the `077` umask keeps the `-wal` and `-shm` files private too. Every command refuses (exit `1`) a database file whose mode grants any group or other permission. Keep the file on local disk in a directory owned by the service user.
- **Schema**: version in `PRAGMA user_version`. `up`: `0` → apply the schema below in one transaction and set `1`; `1` → nothing; higher → refuse to start.

```sql
CREATE TABLE sites (name TEXT PRIMARY KEY, created_at TEXT NOT NULL);
CREATE TABLE site_origins (
  site TEXT NOT NULL REFERENCES sites(name), origin TEXT NOT NULL,
  PRIMARY KEY (site, origin));
CREATE TABLE site_modules (                -- a row means "enabled"
  site TEXT NOT NULL REFERENCES sites(name), module TEXT NOT NULL,
  PRIMARY KEY (site, module));
CREATE TABLE submissions (
  id INTEGER PRIMARY KEY, site TEXT NOT NULL, module TEXT NOT NULL,
  origin TEXT NOT NULL, received_at TEXT NOT NULL,
  data TEXT NOT NULL);                     -- compact JSON object
CREATE TABLE module_reload (               -- exactly one row, id = 1
  id INTEGER PRIMARY KEY CHECK (id = 1),
  requested INTEGER NOT NULL DEFAULT 0, done INTEGER NOT NULL DEFAULT 0,
  loaded_at TEXT, error TEXT);             -- error: NULL or a fixed code
CREATE TABLE module_files (                -- result of the last successful load
  file TEXT PRIMARY KEY, status TEXT NOT NULL,  -- 'loaded' or a skip reason
  bytes INTEGER NOT NULL, sha256 TEXT NOT NULL);
```

- `site add` inserts the site and all its origins in one transaction; `site origins` deletes and inserts origins in one transaction. Either is fully applied or not at all.
- No IP address, user agent, cookie, or other visitor identifier is stored. Nothing is deleted automatically.
- **Change checker**: `up` keeps one dedicated connection and runs `PRAGMA data_version` on it every second. When the value changes (any commit by another connection, including the CLI), it reads sites, origins, switches, and the reload row in one read transaction, and:
  1. if `requested > done`, reloads `--modules-dir` (§6) and, in one transaction, replaces `module_files`, sets `done = requested`, `loaded_at`, and `error = NULL`; if the folder is missing or unreadable it keeps the previous module set and sets `done = requested` and `error = 'modules_dir_unreadable'`;
  2. rebuilds all site scripts, `ETag`s, and origin allowlists from that snapshot and swaps them in atomically.
  The server's own writes also change `data_version`; the resulting rebuild produces identical `ETag`s. If a check fails, the error is logged and the last good caches keep serving.
- **`reload`** increments `requested` and remembers the new value `n`, then polls every 200 ms for up to 5 s until `done >= n`. It then prints each loaded module (`name bytes sha256`) and each skipped file with its reason, and exits `0`, or prints the error and exits `1`. If the server does not pick it up in time it prints "reload requested; is `jss up` running?" and exits `1`; the request stays recorded and runs on the next check or start (startup also sets `done = requested`).

## 6. Modules and Scripts
- A module is a regular file `<name>.js` directly inside `--modules-dir` where `<name>` matches the name rule. Subdirectories and non-matching names are skipped.
- The folder is opened with `os.OpenRoot`; every read goes through that root, so `..` paths and symlinks resolving outside it fail. A file must `Stat` as regular, be at most 256 KiB, and be valid UTF-8. Failures are skipped with a reason (`bad_name`, `not_regular`, `too_large`, `not_utf8`, `outside_dir`, `read_error`); other files still load. No request ever names a file.
- Modules are trusted operator code and are not parsed. Load happens at startup and on a recorded reload request only (no file watching).
- Switches for modules not currently loaded stay in SQLite, are shown as `missing` in status output, and are left out of scripts and refused by `/in`.

### Script assembly
Modules appear in ascending name order, in this exact layout; a newline always follows the runtime and each module source so a trailing `//` comment cannot swallow the closing `})`:

```js
/* js-server: <site> */
(function () {
var JSS_SITE = "<site>";
<runtime.js>
/* module: <name> */
(function (jss) {
<module source>
})(jss("<name>"));
})();
```

`ETag` is `"` + lowercase hex `sha256(body)` + `"`. A site with no enabled modules gets the runtime-only script.

### Runtime header (`runtime.js`)
Plain ES5-compatible JavaScript, no globals, no `eval`, no `new Function`, no inline scripts or styles, no cookies or storage. It reads `document.currentScript.src` once to get the server origin and declares `var jss = function (moduleName) {...}` returning `{site, module, warm(), send(data, opts)}`:
- `warm()` starts fetching a timing token if there is no fresh one; never throws.
- `send(data, opts)` takes a plain JSON object and `opts.hp` (honeypot value, default `""`), waits for a token at least `min_age_ms` old, then POSTs. Resolves `{ok, status}`; never rejects; no automatic retries.
- One token per page, refreshed when older than `max_age_ms − 60000` or after a `403`/`429`.
- Every request is `fetch()` with `mode: "cors"`, `credentials: "omit"`, `referrerPolicy: "no-referrer"`; `/in` adds `method: "POST"`, `keepalive: true`, `Content-Type: text/plain;charset=UTF-8` (a simple request, no preflight). CORS-mode fetches always carry the real `Origin`. Never `sendBeacon`, form posts, or pixels (their `Origin` can be `null`).

### Example
`examples/popover.js`: a small fixed-position feedback button; opening it calls `warm()`; a message textarea (≤ 2000 chars) and a visually hidden honeypot input (`tabindex=-1`, `autocomplete=off`, `aria-hidden=true`) passed as `opts.hp`; sends `{"message":"...","path":location.pathname}`. DOM built with `createElement`/`textContent`, styles only through `element.style` (works under a strict CSP). Mobile friendly, keyboard accessible, generic.

## 7. Public Listener
Its own `http.ServeMux`. Only these routes exist; everything else is `404 {"error":"not_found"}`. Every response sets `X-Content-Type-Options: nosniff`. No response sets a cookie.

**`GET|HEAD /s/<site>.js`** — unknown or invalid site: `404`, `Cache-Control: no-store`, body `not found`. Otherwise `http.ServeContent` (handles `If-None-Match` → `304` and `HEAD`) with `Content-Type: application/javascript; charset=utf-8`, `ETag`, `Cache-Control: public, max-age=300`. No rate limit, no `Origin` needed, never contains a token.

**`GET /t/<site>`** — invalid or unknown site → `404 not_found`; `Origin` missing, `null`, or not registered for the site → `403 origin`; client IP not derivable → `400 bad_request`; per-IP limit → `429 rate_limited`; else `200 {"token":"...","min_age_ms":2000,"max_age_ms":7200000}`. Other methods (including `HEAD` and `OPTIONS`) → `405 method_not_allowed` with `Allow: GET`. Headers: `Cache-Control: no-store`, `Vary: Origin`, and `Access-Control-Allow-Origin: <exact request origin>` only when the origin passed. Never `*` or credentials headers.

**`POST /in/<site>/<module>`** — the first failing check answers:

| # | Check | Failure |
|---|---|---|
| 1 | Valid names; site exists; module enabled for the site and loaded | `404 not_found` |
| 2 | `Origin` registered for the site | `403 origin` |
| 3 | Client IP derived, then per-IP limit | `400 bad_request` / `429 rate_limited` |
| 4 | Media type `text/plain` (charset absent or `utf-8`) | `415 content_type` |
| 5 | Body ≤ 16 KiB (`http.MaxBytesReader`) | `413 too_large` |
| 6 | Body is `{"t": string, "hp": string, "data": object}`, no other keys | `400 bad_request` |
| 7 | `hp` is empty | `202 {"ok":true}`, **nothing stored** (logged as `honeypot`) |
| 8 | Token valid for this site and origin, age within bounds | `403 token` |
| 9 | Per-token limit | `429 rate_limited` |
| 10 | Insert row in a committed transaction | `500 internal` |
| 11 | Respond `202 {"ok":true}` | — |

Other methods (including `OPTIONS`) → `405 method_not_allowed` with `Allow: POST`. Responses set `Cache-Control: no-store`, `Vary: Origin`, and exact `Access-Control-Allow-Origin` only when check 2 passed. `data` is stored via `json.Compact` (keys, order, and values unchanged).

**`GET /healthz`** — `200` `ok` if a SQLite ping succeeds, else `503` `unavailable`; `Cache-Control: no-store`.

### Timing token
`v1.<issued_unix_ms>.<nonce>.<mac>`; `nonce` is 16 bytes from `crypto/rand`; `nonce` and `mac` are unpadded base64url; `mac = HMAC-SHA256(key, "v1|" + site + "|" + origin + "|" + issued + "|" + nonce)`. Verification recomputes the MAC from the request's site and exact `Origin`, compares with `hmac.Equal`, then checks `2 s ≤ now − issued ≤ 2 h`. Any parse error fails. No token state is kept except the per-token counter.

### Client IP and rate limits
- If the TCP peer is inside `--trusted-proxies`, read `--client-ip-header`: `CF-Connecting-IP` must be one valid IP; for `X-Forwarded-For`, join all values, walk right to left, skip entries inside `--trusted-proxies`, and take the first other entry, which must be a valid IP. Missing or invalid → `400 bad_request`. An untrusted peer's own address is used and headers are ignored. IPv6 is keyed by `/64`.
- README and `--help` warn: a trusted local reverse proxy must only accept traffic from the CDN or overwrite the header, otherwise visitors choose their own IP.
- Limiters: one-minute fixed windows per IP; per-token counters per nonce that live until the token's max age ends. Each is a mutex-guarded map capped at 100 000 keys. When a new key arrives and the map is full, expired entries are swept only if the last sweep was at least a minute ago; if no sweep is due or the map is still full, the request gets `429` (fail closed). Existing keys update without a sweep. State is in memory only.

## 8. Status Listener (loopback, read-only)
Submissions contain personal data typed by visitors, so they must never be reachable from the internet, and js-server refuses to add a login. The status listener is therefore separate from the public one, bound to loopback only, and read-only, so it has no CSRF surface. The operator reaches it from a phone through `tailscale serve` (HTTPS on the tailnet to `127.0.0.1:8081`). Anyone who can reach that name can read submissions: restrict it with tailnet ACLs. Any local process on the host can also reach loopback, so do not run js-server on a host with untrusted local users.

Its own `http.ServeMux` and `http.Server`. Every response, including errors, sets `X-Content-Type-Options: nosniff`, `Cross-Origin-Resource-Policy: same-origin`, and `Cache-Control: no-store`. Then, in order:
1. `Host` must case-insensitively equal one of `--status-hosts`, else `403` (blocks DNS rebinding).
2. Method must be `GET` or `HEAD`, else `405` with `Allow: GET, HEAD`. Request bodies are never read.

| Route | Response |
|---|---|
| `GET /` | Status page (HTML). |
| `GET /style.css` | Vendored stylesheet, `text/css; charset=utf-8`. |
| `GET /export.jsonl?after_id=<n>` | JSONL export (below). `after_id` must be a non-negative integer (default `0`), else `400`. |

Other paths → `404`. Errors are short fixed plain-text bodies with no detail.

**Status page**: one page at `GET /`, rendered with `html/template` (auto-escaping); mobile first, no JavaScript, no forms, no buttons, no external requests. It is a single plain scrolling page with no navigation, tabs, or back-to-top links. The `<title>` is "JS Server status" (the CLI name stays `jss`). The page starts with a header row `<header class="sb-navbar">` holding one brand link to `/` with an inline SVG lamp and the text "JS Server". The lamp (`viewBox="0 0 64 64"`, no animation) is, in order:
- a ring `<circle r="29" fill="none" stroke="#f08a24" stroke-width="6">`, drawn only when the page has any warning;
- a bulb `<circle r="24">` with `fill="#2fbf5a"`, or `fill="#d94040"` when the last module load had an error;
- the J glyph `<path fill="#F6F3F2" transform="translate(32 32) scale(0.15) translate(-128 -128)" d="M100 26L196 26L196 184L150 230L106 230L60 184L60 150L92 150L92 198L164 198L164 58L100 58Z">`.

Both circles are centred at `cx="32" cy="32"`. Colours are SVG attributes, never inline styles (the CSP forbids them). The SVG is `aria-hidden`; the link carries a visually hidden label: "running" or "error", plus ", needs attention" when the ring is shown. The visual target is the approved mockup in `specs/001-v1/status-mockup/` (`index.html`, `style.css`, and the PNGs, including `lamp-states.png`). Sections, in order:
- **Warnings** (only when present): skipped module files (file name, reason); enabled modules that are missing (site, module); sites with no origins.
- **Overview**: server status (running), up since, database path, modules dir, last reload time; total submissions and a list of sites with today's (since local midnight) and total submissions.
- **Sites**: one card per site with name; origins; each loaded module as on or off, plus each enabled module that is not loaded as missing; script path `/s/<site>.js`, script size in bytes, and short ETag; embed tag `<script src="<public-url>/s/<site>.js" defer></script>`. With `--public-url` unset, the embed tag uses the literal placeholder `https://PUBLIC-HOST`.
- **Modules**: last reload time and load error (or none); loaded modules (name, bytes, short sha256); each missing enabled module with the sites that enable it; skipped files (file name, reason).
- **Submissions**: the 50 newest submissions across all sites (descending `id`) and the total count; each shows id, time, site, module, origin, and `data` as one label/value row per top-level key (strings as text, empty strings as `—`, other values as compact JSON). Ends with a link to `/export.jsonl`. No paging or filters.

Every untrusted string on the page, including submission data keys and values at every nesting level, uses the safe-text rule (§2) and then `html/template` escaping. HTML headers add `Content-Security-Policy: default-src 'none'; style-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `<meta name="color-scheme" content="light dark">`. `jss status` prints the same data from the same internal function, but omits server status, up since, modules dir, script size, ETag, and the embed tag, because those belong only to the running `up` process. Runtime facts of `up` are never stored in the database; the status page is where to check liveness.

**Stylesheet**: the S-Bahn CSS design system (`onlinecron/s-bahn-stuttgart`, MIT) is vendored into the repo and embedded, with its MIT copyright and permission notice kept at the top of the file. No CDN, no build step, no `@import`, external `url()`, or `data:` URI (vendoring strips them so the strict CSP above needs no `font-src` or `img-src`; the upstream `dist/s-bahn.css` has no `data:` URIs and only a Google Fonts `@import`). Light and dark themes follow `prefers-color-scheme`.

**Export** (shared by `/export.jsonl` and `jss export`): rows with `id > after_id` in ascending `id`, one compact JSON object per line: `{"id","site","module","origin","received_at","data"}`. Every string, including keys and values at every nesting level of `data`, is written with the safe-text rule (§2); the output stays valid JSONL. Streamed from the database cursor. HTTP sets `Content-Type: application/jsonl; charset=utf-8`. Consumers remember the last `id` they processed.

## 9. Logging
`log/slog` text to stderr. Logged: startup config, startup warnings, cache rebuilds and reload results, public rejections by reason code with site and module, internal errors with detail. Site and module are logged only after they pass the name rule (otherwise as `invalid`), so request data cannot inject log lines. Never logged: the HMAC key, tokens, submission data, visitor IPs, or request bodies.

## 10. Errors (fail closed)
- Every security check that cannot complete (bad header, parse failure, full rate map, unknown token version) rejects the request.
- Public and status responses carry only fixed codes or messages; SQL errors, file paths, and stack traces go only to logs. Handlers recover panics and answer `500` with the fixed body (public `{"error":"internal"}`, status `internal error`).
- Startup fails on invalid flags, a non-loopback `--status-addr`, an unsafe database file mode, an unknown schema version, an unreadable `--modules-dir`, or failure to bind either listener.

## 11. OWASP Top 10:2025 Controls
| Risk | Controls |
|---|---|
| A01 Broken Access Control | No write path over HTTP; separate status mux and loopback-only bind; `Host` allowlist; `GET`/`HEAD` only; database mode `0600` and refused if wider; module files confined with `os.Root`; names validated; `Origin` allowlist on `/t` and `/in`. |
| A02 Security Misconfiguration | Loopback defaults; fixed limits; explicit timeouts and header caps; no debug routes; security headers; exact CORS origin, never `*`, no credentials. |
| A03 Software Supply Chain Failures | One approved dependency with committed `go.sum`; vendored MIT CSS with its notice; `govulncheck`; no frontend toolchain or CDN. |
| A04 Cryptographic Failures | HMAC-SHA256 tokens; key and nonces from `crypto/rand`, key in memory only; `hmac.Equal`. |
| A05 Injection | Parameterized SQL; `html/template` escaping; one safe-text rule (§2) for `export`, `/export.jsonl`, `status`, and `site list`, keys included; site name embedded in scripts only after validation. |
| A06 Insecure Design | Cacheable script never holds tokens; tokens bound to site and origin with min/max age; honeypot; bounded per-IP and per-token limits with throttled sweeps; store-then-respond; multi-row CLI writes in one transaction. |
| A07 Authentication Failures | No authentication by design: OS file permissions guard writes, loopback plus tailnet ACLs guard reads. Visitor submissions are anonymous and rate limited. |
| A08 Software or Data Integrity Failures | Strong `ETag` over exact bytes; modules only from the operator's folder. |
| A09 Security Logging and Alerting Failures | Rejections, rebuilds, and reloads logged without secrets or visitor data. |
| A10 Mishandling of Exceptional Conditions | Fail-closed checks; generic errors; panic recovery; failed reload or change check keeps the last good state. |

## 12. Test Plan
All tests use `httptest`, `t.TempDir()`, and temp SQLite files, with no network beyond loopback. Clocks are injectable where timing matters.

- **Listener isolation**: `/`, `/style.css`, and `/export.jsonl` return `404` on the public handler. `--status-addr` refuses `0.0.0.0:8081`, `[::]:8081`, `:8081`, `localhost:8081`, `10.0.0.5:8081`, `100.101.102.103:8081`, `203.0.113.5:8081`, `[fe80::1]:8081`; accepts `127.0.0.1:8081`, `127.0.0.2:8081`, `[::1]:8081`, `[::ffff:127.0.0.1]:8081`.
- **Status listener**: unexpected `Host` → `403`; `POST`, `PUT`, `DELETE`, `PATCH`, `OPTIONS` on every route → `405` and the database is unchanged; HTML carries CSP, `X-Frame-Options`, `Referrer-Policy`; every response (including `403`, `404`, `405`, CSS, export) carries `nosniff` and CORP; submission data containing `<script>` renders escaped; the vendored CSS contains the MIT notice and no `@import`, `http:`, `https:`, or `data:` URL; bad `after_id` → `400`; with default `--status-hosts`, `Host` values `127.0.0.1:<port>`, `localhost:<port>`, and `[::1]:<port>` are accepted and `127.0.0.2:<port>` is rejected unless listed. With 51 submissions, `/` shows the 50 newest as label/value rows; keys and values containing U+202E render as `\u202e`. `--public-url https://js.example.com` renders the full embed tag; unset renders the placeholder; `http://js.example.com`, `js.example.com`, `https://js.example.com/x`, `https://js.example.com?x=1`, and `https://js.example.com#x` exit `2`. With `TZ=Africa/Johannesburg`, times show `SAST` while storage and exports stay UTC. The lamp has no ring and a `#2fbf5a` bulb with label "running" when all is well; a ring and label "running, needs attention" when a site has no origins; a `#d94040` bulb with label "error" after a failed module load; and the page has no `style=` attribute.
- **Origin allowlist (`/t` and `/in`)**: registered origin accepted and echoed exactly with `Vary: Origin`; missing, `null`, unlisted, and another site's origin → `403 origin` with no ACAO; a token issued for one origin fails on another origin of the same site.
- **Anti-spam**: body over 16 KiB → `413`; wrong media type → `415`; malformed envelope or extra keys → `400`; non-empty honeypot → `202` and no row; `/t` has `Cache-Control: no-store`; `/s/<site>.js` never contains a token; token valid accepted, too young, expired, tampered, wrong site, wrong version → `403 token`; per-IP and per-token limits → `429`; full map with nothing expired → `429`; sweep throttling (sweep frees expired keys, no second sweep within a minute, sweep again after); existing keys keep counting when full.
- **Client IP**: untrusted peer with forged `CF-Connecting-IP`/`X-Forwarded-For` uses the peer address; trusted peer uses the header; `X-Forwarded-For` right-to-left skipping trusted hops; trusted peer with missing or invalid header → `400`; IPv6 grouped by `/64`; omitted `--trusted-proxies` with loopback `--public-addr` logs the warning.
- **Scripts and ETag**: exact layout, name order, trailing `//` comment safe; `If-None-Match` → `304`; `Content-Type` and `nosniff`; `ETag` changes after enable, disable, and a reload with an edited file; unchanged content keeps the same `ETag`.
- **Two-process pickup**: with `up` running on a temp database, the CLI runs as a separate process (the test binary re-executed) against the same file. Within 2 s of `site add`, `site origins`, `module enable`, and `module disable`, the public listener reflects the change (new origin accepted, removed origin rejected, script and `ETag` updated); the 2 s allowance is CI slack for the 1 s check interval. `reload` after editing a module prints loaded and skipped files and the new script is served. `reload` with no server running exits `1` with the hint.
- **`--modules-dir`**: missing at startup → exit `1`; unreadable at reload → `error` recorded, `reload` exits `1`, previous set still served; bad names, oversized files, invalid UTF-8, subdirectories → skipped with reasons; symlink outside the folder → `outside_dir`; symlink inside → loaded; `/in/blog/..%2f..%2fetc%2fpasswd` and `/s/../x.js` → `404`.
- **Database and CLI**: new database file is `0600` and its `-wal`/`-shm` files have no group or other bits; a `0644` database is refused by `up` and by CLI commands; non-`up` commands other than `version` on a missing database exit `1` and create no file; migration sets `user_version=1`; a higher version is refused. With a test-only trigger that aborts one origin insert, `site add` leaves no `sites` row and `site origins` keeps the old list. `site origins <name>` with no origins exits `2`; `module enable` of an unloaded module exits `1`; `-h` exits `0`; unknown command or flag exits `2`. `status` and `site list` follow the safe-text rule: ESC (U+001B), U+009B, DEL, U+2028, and U+202E in submission data keys (including nested) and values, and in an origin inserted directly into the test database, appear as `\uXXXX` with no raw bytes in the output.
- **Submissions and export**: the row is committed before the `202` is observed; stored `data` equals `json.Compact` of the input; CLI and HTTP export produce identical bytes, ascending ids, `after_id` respected, no IP fields; submission data containing ESC (U+001B), U+009B, DEL, U+2028/U+2029, and U+202E in both keys and values (including nested objects) is exported as `\uXXXX` escapes (no raw control, separator, or format characters in the output) and each line still decodes back to the original keys and values.
- **Server hardening**: the `http.Server` values built by `up` have the §4 `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, and `MaxHeaderBytes` on both listeners; `/debug/pprof/` and `/debug/vars` → `404` on both; a handler that panics, and a store forced to return an SQL error, give `500` with only the fixed body (no SQL text, path, or stack trace) on both listeners; `HEAD`, `POST`, and `OPTIONS` on `/t/<site>` → `405` with `Allow: GET`; a rejection with an invalid site name logs `invalid`, not the raw path.
- **Other**: the HMAC key, tokens, submission data, and visitor IPs never appear in captured `slog` output, and the key never appears in the database file bytes; `/s/<site>.js` `404` and `/healthz` return their fixed plain-text bodies; every other public error is JSON.

**Required commands (fresh output reported before claiming done)**
```
go test -race ./...
go vet ./...
gofmt -l .                 # must print nothing
CGO_ENABLED=0 go build ./...
govulncheck ./...
```
