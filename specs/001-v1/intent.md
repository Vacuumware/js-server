# 001 — js-server v1: Intent

## Problem
Static sites need small bits of behaviour (interaction counters, a feedback popover, a contact form) and a safe place to send what visitors submit. Adding each snippet by hand means rebuilding and redeploying every site, and every form needs its own backend, spam defence, and storage.

## Goal
One small, self-hosted Go + SQLite binary that:

1. Serves one cacheable script per site, `/s/<site>.js`, made of the plain JavaScript modules the operator switched on for that site.
2. Accepts small, cookie-free, zero-captcha submissions from those modules at `/in/<site>/<module>`, stores them in SQLite, and later forwards them to an optional webhook.
3. Lets the operator manage sites, origins, and module switches through a private admin listener (HTML, JSON API, CLI) that has no login because the network is the access control.

Everything is generic. Business logic lives in private modules (`--modules-dir`) and private webhook consumers, never in this repo.

## Users
- **Operator**: runs the binary, owns the module folder, registers sites, flips switches, reads the inbox or consumes webhooks/exports. Trusted.
- **Site owner**: adds one `<script src=".../s/<site>.js" defer>` tag. Often the operator.
- **Visitor**: a member of the public using a static site. Untrusted. Must not be tracked, must not get cookies, must not have to solve captchas.
- **Private consumer**: a script, cron job, or agent that reads webhooks or JSONL exports. Trusted by the operator; outside this repo.

## Key Flows
Operator actions (managing sites and switches, reloading modules, reading the inbox) work the same through admin HTML, the admin JSON API, and the CLI. Exact commands, flags, and routes are defined in `spec.md`.

1. **First run.** The operator starts the binary, pointing it at a modules folder (for example `./examples`) and a SQLite file. By default the public and admin listeners both bind to loopback on separate ports.
2. **Register a site.** Through admin HTML, API, or CLI the operator adds site `blog` with origin `https://blog.example.com` and switches on `beacon` and `popover`. The server rebuilds `/s/blog.js` and its `ETag`.
3. **Embed.** The site owner adds `<script src="https://js.example.com/s/blog.js" defer></script>`. Cloudflare and browsers cache it by `ETag`.
4. **Submit.** A visitor opens the popover. The runtime fetches a fresh timing token from `/t/blog` (uncached). After the visitor types and sends, the runtime POSTs the message with the token to `/in/blog/popover`. The server checks origin, rate limits, body size, honeypot, and token, stores the row, answers `202`, and then delivers the webhook in the background.
5. **Change a module.** The operator edits `popover.js` in the modules folder and triggers a reload through admin HTML, API, or CLI. Scripts and `ETag`s are rebuilt; if configured, the changed script URLs are purged from Cloudflare. No static site is rebuilt.
6. **Read the inbox.** The operator views recent submissions through admin HTML, API, or CLI, or a consumer exports new rows as JSONL or JSON, starting after the last id it has seen.

## Non-Goals (v1)
- Built-in modules in the binary. Modules come only from `--modules-dir`.
- Built-in MCP endpoint and repeatable `--modules-dir` (deferred).
- Any login, user, password, session, role, or admin authentication.
- Ad-tech, cross-site tracking, visitor identifiers, cookies, consent banners.
- CMS, general database API, ORM, or business workflows (notifications, moderation, payments).
- JavaScript build tools, bundlers, transpilers, or module syntax checking.
- Clustering, serverless, or network filesystems.
- Automatic deletion or retention of stored submissions.
- Per-site webhook targets, webhook replay UI, or submission editing.

## Acceptance Criteria
1. `CGO_ENABLED=0 go build ./...` produces one binary; the only third-party dependency is `modernc.org/sqlite` (and its own dependencies).
2. The public listener answers only `/s/<site>.js`, `/t/<site>`, `/in/<site>/<module>`, and `/healthz`; every admin path returns `404` there.
3. The admin listener binds only to loopback or Tailscale addresses (wildcard, LAN, and public addresses are refused), rejects unexpected `Host` headers, rejects cross-site writes, and never changes state on `GET`. Browser admin forms work over loopback or HTTPS (e.g. `tailscale serve`); over plain-HTTP non-loopback they are rejected, as documented.
4. `/s/<site>.js` contains the runtime header plus every enabled, loaded module, each in its own IIFE, ordered by module name, with a strong `sha256` `ETag`; `If-None-Match` returns `304`; the `ETag` changes after a toggle or a reload that changes content.
5. `/t/<site>` and `/in/<site>/<module>` accept only registered origins and reject missing, `null`, and unlisted ones, never sending `*` or an unlisted origin back.
6. Submissions are rejected when over the size cap, missing or carrying a bad or too-young or expired token, or over per-IP or per-token rate limits; honeypot hits are not stored.
7. Accepted submissions are committed to SQLite before the `202` response; webhooks are delivered afterwards, signed when a secret is configured, and never reach link-local or metadata addresses.
8. The inbox can be exported as JSONL and JSON, incrementally by `after_id`.
9. Cloudflare purge is off by default; when on, it purges only the changed `/s/<site>.js` URLs.
10. Admin HTML, JSON API, and CLI produce the same results because they call the same internal functions (the CLI calls the JSON API).
11. No secret ever appears in SQLite, exports, logs, or the repo.
12. All tests run offline and `go test -race ./...`, `go vet ./...`, `gofmt -l .`, `CGO_ENABLED=0 go build ./...`, and `govulncheck ./...` pass cleanly.
