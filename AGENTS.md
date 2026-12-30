# js-server — Agent Instructions

## What This Repo Is
js-server is a tiny, MIT-licensed, free and open-source Go + SQLite server: a script switchboard and safe submission inbox for static sites. See `VISION.md` for what it does, the public/private boundary, and permanent non-goals. When this file and `VISION.md` disagree, `VISION.md` wins.

## Parts
- **Server**: one Go binary, `jss` (the project stays js-server); `jss up` runs one process with a public listener and a separate loopback-only, read-only status listener.
- **CLI**: the same binary's other commands. They read and write the SQLite file directly; there is no HTTP or JSON admin API.
- **Core browser runtime**: a tiny vanilla JS helper header embedded in the binary and prepended to each site's `/s/<site>.js`.
- **Modules**: plain `.js` files in the operator's `--modules-dir` (no built-in modules baked into the Go binary).
- **Examples**: `examples/popover.js`, a starter plain `.js` module that works directly with `--modules-dir ./examples`.
- **Status page**: server-rendered, read-only HTML (no JavaScript) styled with the vendored S-Bahn CSS, plus a read-only JSONL export.

## Core Principles
- **Minimal & boring**: Keep code small, readable, and easy to audit. Prefer the standard library and plain solutions over clever ones. Build only what a ticket asks for.
- **Go standard library first**: Use `net/http`, `encoding/json`, `database/sql`, `crypto/hmac`, `embed`, and so on. The only expected third-party dependency is `modernc.org/sqlite` (pure Go, no CGO). Any other dependency needs explicit owner approval.
- **License hygiene**: MIT license. Any approved dependency or vendored file must be MIT, BSD, Apache-2.0, or ISC licensed, and vendored files keep their license notice.
- **No heavy layers**: No CGO, no ORM, no web frameworks, no auth/session frameworks.
- **No frontend toolchain**: Browser snippets and status HTML/CSS are plain files — no Node, npm, bundler, transpiler, or TypeScript build step, and no CDN. Snippets must be vanilla JavaScript, mobile-friendly, and safe under a strict Content-Security-Policy (no `eval`, no `new Function`, no inline scripts).
- **Single source of truth**: Persistent state lives only in the SQLite database file (WAL mode) and in the explicit `--modules-dir` folder. In-memory caches (assembled site scripts, `ETag`s, origin allowlists) are derived from these and rebuilt when the database changes or a module reload is requested.
- **One data path**: The CLI commands and the status page call the same internal functions. Only the CLI changes sites, origins, and switches; the server only inserts submissions and records module-load results.
- **Nothing hidden**: No silent background cleanup, retention, or mutation unless explicitly configured and documented.
- **Generic only**: Never add business- or domain-specific workflows to this repo. Those belong in private `--modules-dir` snippets or private consumers of the export.

## Listener Separation Invariant
- The public listener serves only `/s/<site>.js`, `/in/<site>/<module>`, `/t/<site>`, and `/healthz`. Status routes are registered only on the status `http.ServeMux` — never on the public mux.
- The status listener binds to a loopback address only (refuse anything else at startup) and has no login. It is read-only: `GET`/`HEAD` only, no forms, no state-changing routes. Do not add authentication, write routes, or a non-loopback bind.
- The status listener validates the `Host` header against the configured status hosts (against DNS rebinding).
- Set explicit HTTP server timeouts (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`) and `MaxHeaderBytes` on both listeners. Never register `pprof` or other debug routes.

## Security & Privacy Invariants
- Enforce the same strict `Origin` allowlist on the server for both `/in/<site>/<module>` and `/t/<site>`: accept only origins registered for that site, reject missing, `null`, or unlisted origins, and never reflect arbitrary origins or use `*`.
- Response security headers: `X-Content-Type-Options: nosniff` everywhere, with explicit `application/javascript; charset=utf-8` on `/s/<site>.js`; plus a strict `Content-Security-Policy`, `X-Frame-Options: DENY`, and `Referrer-Policy: no-referrer` on status HTML.
- Set no cookies and add no visitor identifiers or cross-site tracking.
- Enforce anti-spam on every submission: bounded request bodies, honeypot, stateless HMAC timing token (compared in constant time), and per-IP and per-token rate limits.
- Never embed a per-visitor timing token in `/s/<site>.js` (it is cacheable); issue fresh tokens only from the uncached `/t/<site>` endpoint (`Cache-Control: no-store`).
- Behind a CDN or reverse proxy, derive the client IP for rate limiting from `CF-Connecting-IP` or `X-Forwarded-For` only when the direct TCP peer is a configured trusted proxy, never from an untrusted header or the proxy's own socket address. Bound in-memory rate-limit state so many distinct IPs cannot exhaust memory.
- Store each submission in SQLite before returning the public HTTP response.
- The database file is created with mode `0600`; refuse to open a database file that grants group or other access. CLI write commands that touch more than one row or table use a single transaction.
- Use parameterized SQL only. Validate and bound all untrusted inputs, escape all untrusted values in status HTML, and print to a terminal or write the JSONL export only through the single safe-text rule in `specs/001-v1/spec.md` §2 (control, line/paragraph separator, and format/bidi characters as `\uXXXX`, in keys as well as values).
- Serve only module files inside `--modules-dir`; never let a request choose an arbitrary file path, and reject symlinks that resolve outside `--modules-dir` (use `os.Root`).
- Never log or store secrets (such as the timing-token HMAC key) in SQLite, exports, or logs, and keep secrets out of the repo. Generate secrets and tokens with `crypto/rand`.
- Fail closed on every security check. Never leak SQL errors, file paths, or stack traces in public responses.

## Readable Code & Comments
- Write clean, self-explanatory Go, JavaScript, and HTML with clear names and small functions.
- Comments explain only current state and non-obvious "why" — never restate obvious code and never include chat or code-evolution history.
- Keep documentation short and in plain English.

## Testing & Verification
- Write tests for every new feature and bug fix.
- Tests run offline with zero external network calls (use `httptest` and temp dirs/DBs).
- Cover at least:
  - public/status listener isolation (status routes return 404 on the public listener) and the loopback-only status bind;
  - `Origin` allowlist on both `/in/<site>/<module>` and `/t/<site>` (registered accepted; missing, `null`, and unlisted rejected);
  - status listener `Host` rejection and rejection of every non-`GET`/`HEAD` method;
  - anti-spam (payload cap, honeypot, uncached `/t/<site>` timing token, and proxy-aware IP + per-token rate limits);
  - `ETag` caching and invalidation after a CLI toggle or `jss reload`, including two-process tests (the CLI writes, the running server picks up the change within about a second);
  - `--modules-dir` loading (missing, invalid, path-traversal attempts, or symlinks escaping the folder);
  - database file permissions, CLI transactions, and JSONL export.
- Before claiming work is done, run and report fresh output of:
  - `go test -race ./...`
  - `go vet ./...`
  - `gofmt -l .` (must return empty)
  - `CGO_ENABLED=0 go build ./...`
  - `govulncheck ./...`

## Workflow
1. Read `VISION.md`, `AGENTS.md`, and the relevant `specs/<id>-<slug>/intent.md`, `spec.md`, and `plan.md` before changing code.
2. Non-trivial changes follow `intent.md` → `spec.md` → `plan.md` under `specs/<id>-<slug>/`.
3. All work goes through `gm` tickets. One ticket, one focused change; keep diffs small and on topic. Never add unrequested features.
4. Never merge to `main`, change the repository's visibility, publish releases, or change infrastructure or DNS without explicit owner approval.

## Protected Paths
Do not modify these without explicit owner approval:
- `VISION.md`
- `AGENTS.md`
- `LICENSE`
- `.gitomat/`
