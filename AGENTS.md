# js-server — Agent Instructions

## What This Repo Is
js-server is a tiny, MIT-licensed, free and open-source Go + SQLite server: a script switchboard and safe submission inbox for static sites. See `VISION.md` for what it does, the public/private boundary, and permanent non-goals. When this file and `VISION.md` disagree, `VISION.md` wins.

## Parts
- **Server**: one small Go program with a public listener and a separate admin listener.
- **Core browser runtime**: a tiny vanilla JS helper header embedded in the binary and prepended to each site's `/s/<site>.js`.
- **Modules**: plain `.js` files in the operator's `--modules-dir` (no built-in modules baked into the Go binary).
- **Examples**: starter plain `.js` modules in `examples/` (such as `beacon.js` and `popover.js`) that work directly with `--modules-dir ./examples`.
- **Admin switchboard**: server-rendered HTML, a small JSON API, and the same actions through the CLI.

## Core Principles
- **Minimal & boring**: Keep code small, readable, and easy to audit. Prefer the standard library and plain solutions over clever ones. Build only what a ticket asks for.
- **Go standard library first**: Use `net/http`, `encoding/json`, `database/sql`, `crypto/hmac`, `embed`, and so on. The only expected third-party dependency is `modernc.org/sqlite` (pure Go, no CGO). Any other dependency needs explicit owner approval.
- **License hygiene**: MIT license. Any approved dependency must be MIT, BSD, Apache-2.0, or ISC licensed.
- **No heavy layers**: No CGO, no ORM, no web frameworks, no auth/session frameworks.
- **No frontend toolchain**: Browser snippets and admin HTML/CSS/JavaScript are plain files — no Node, npm, bundler, transpiler, or TypeScript build step. Snippets must be vanilla JavaScript, mobile-friendly, and safe under a strict Content-Security-Policy (no `eval`, no `new Function`, no inline scripts).
- **Single source of truth**: Persistent state lives only in the SQLite database file (WAL mode) and in the explicit `--modules-dir` folder. In-memory caches (assembled site scripts and `ETag`s) are derived from these and rebuilt on any site/toggle change or explicit module reload.
- **One data path**: Admin HTML, admin JSON API, CLI, and any later MCP endpoint call the same internal functions.
- **Nothing hidden**: No silent background cleanup, retention, or mutation unless explicitly configured and documented.
- **Generic only**: Never add business- or domain-specific workflows to this repo. Those belong in private `--modules-dir` snippets or private webhook consumers.

## Listener Separation Invariant
- Admin routes (switchboard HTML, admin JSON API, and any later `/mcp`) are registered only on the admin `http.ServeMux` — never on the public mux.
- The public listener serves only `/s/<site>.js`, `/in/<site>/<module>`, `/t/<site>`, and `/healthz`.
- The admin listener binds to loopback by default with no login (the network is the access control). Do not add authentication of your own, and do not expose the admin listener publicly.
- Admin CSRF and DNS-rebinding protection (applies to admin HTML, the admin JSON API, and any later `/mcp`): validate the `Host` header against the expected admin hosts, and reject cross-site writes using `Sec-Fetch-Site`, falling back to `Origin` when that header is absent. State changes never happen on `GET`.
- Set explicit HTTP server timeouts (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`) and `MaxHeaderBytes` on both listeners. Never register `pprof` or other debug routes.

## Security & Privacy Invariants
- Enforce the same strict `Origin` allowlist on the server for both `/in/<site>/<module>` and `/t/<site>`: accept only origins registered for that site, reject missing, `null`, or unlisted origins, and never reflect arbitrary origins or use `*`.
- Response security headers: `X-Content-Type-Options: nosniff` everywhere, with explicit `application/javascript; charset=utf-8` on `/s/<site>.js`; plus a strict `Content-Security-Policy`, `X-Frame-Options: DENY`, and `Referrer-Policy: no-referrer` on admin HTML.
- Set no cookies and add no visitor identifiers or cross-site tracking.
- Enforce anti-spam on every submission: bounded request bodies, honeypot, stateless HMAC timing token (compared in constant time), and per-IP and per-key rate limits.
- Never embed a per-visitor timing token in `/s/<site>.js` (it is cacheable); issue fresh tokens only from the uncached `/t/<site>` endpoint (`Cache-Control: no-store`).
- Behind Cloudflare or a reverse proxy, derive the client IP for rate limiting from `CF-Connecting-IP` or a forwarded header only when the direct TCP peer is a configured trusted proxy, never from an untrusted header or the proxy's own socket address. Bound in-memory rate-limit state so many distinct IPs cannot exhaust memory.
- Store submissions and return the public HTTP response before delivering outbound webhooks asynchronously.
- Use parameterized SQL only. Validate and bound all untrusted inputs, and escape all untrusted values when rendering admin HTML.
- Serve only module files inside `--modules-dir`; never let a request choose an arbitrary file path, and reject symlinks that resolve outside `--modules-dir` (use `os.Root` on Go 1.24+ or equivalent real-path confinement).
- Never log or store secrets (HMAC keys, webhook secrets, Cloudflare API tokens) in SQLite, exports, or logs, and keep secrets out of the repo. Generate secrets and tokens with `crypto/rand`.
- Outbound webhook SSRF and integrity: verify the dialed IP after DNS resolution, blocking link-local and cloud metadata addresses (`169.254.169.254`), and re-check redirects, while allowing configured local/tailnet private consumers. Enforce strict HTTP timeouts and response-size caps, and support optional HMAC-SHA256 webhook signing.
- Fail closed on every security check. Never leak SQL errors, file paths, or stack traces in public responses.

## Readable Code & Comments
- Write clean, self-explanatory Go, JavaScript, and HTML with clear names and small functions.
- Comments explain only current state and non-obvious "why" — never restate obvious code and never include chat or code-evolution history.
- Keep documentation short and in plain English.

## Testing & Verification
- Write tests for every new feature and bug fix.
- Tests run offline with zero external network calls (use `httptest` and temp dirs/DBs; never call Cloudflare or external webhooks).
- Cover at least:
  - public/admin listener isolation (admin routes return 404 on the public listener);
  - `Origin` allowlist on both `/in/<site>/<module>` and `/t/<site>` (registered accepted; missing, `null`, and unlisted rejected);
  - admin `Host` and CSRF rejection (unexpected `Host`, cross-site writes, and state changes on `GET`);
  - anti-spam (payload cap, honeypot, uncached `/t/<site>` timing token, and proxy-aware IP + per-key rate limits);
  - `ETag` caching and invalidation after a toggle or `--modules-dir` reload;
  - `--modules-dir` loading (missing, invalid, path-traversal attempts, or symlinks escaping the folder);
  - async webhooks and JSONL export.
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
