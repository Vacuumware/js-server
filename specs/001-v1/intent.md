# 001 — js-server v1: Intent

## Problem
Static sites need small bits of behaviour (a feedback popover, a "report this listing" form) and a safe place to send what visitors submit. Adding each snippet by hand means rebuilding and redeploying every site, and every form needs its own backend, spam defence, and storage.

The first real use: a private `report.js` module on four static directory sites. Visitors report a listing (reason, note, optional contact, listing id, page path). A private bot pulls new reports and acts on them.

## Goal
One small, self-hosted Go + SQLite binary that:

1. Serves one cacheable script per site, made of the plain JavaScript modules the operator switched on for that site.
2. Accepts small, cookie-free, zero-captcha submissions from those modules, protected by an origin allowlist, a timing token, a honeypot, and rate limits, and stores them in SQLite.
3. Lets the operator manage sites, origins, and module switches with a few CLI commands that write the database directly.
4. Shows a read-only status page, reachable only on loopback (for example from a phone through `tailscale serve`), and lets private consumers pull new submissions as JSONL.

Keep it as small as possible, but never weaken security, wherever it is hosted. Everything is generic; business logic lives in private modules and private consumers, never in this repo.

## Scope
v1 is exactly the following, and nothing else; anything not listed here is out of scope:
- `jss up`: one process with a public listener and a loopback-only status listener.
- Public routes `/s/<site>.js`, `/t/<site>`, `/in/<site>/<module>`, and `/healthz`.
- CLI commands: `jss up`, `site add`, `site list`, `site origins`, `module enable`, `module disable`, `reload`, `export`, `status`, and `version`.
- The read-only status page and `/export.jsonl` on the loopback status listener.

## Users
- **Operator**: runs the server, owns the module folder and the database file, uses the CLI and the status page. Trusted.
- **Site owner**: adds one script tag. Often the operator.
- **Visitor**: a member of the public using a static site. Untrusted. Must not be tracked, must not get cookies, must not have to solve captchas.
- **Private consumer**: a bot or script that pulls the JSONL export. Trusted by the operator; outside this repo.

## Key Flows
Exact commands, flags, and routes are defined in `spec.md`.

1. **Start.** The operator starts the server with a modules folder and a database file. It runs one public listener and one loopback-only status listener.
2. **Register a site.** The operator adds a site with its origins and switches on a module, using the CLI. The running server notices within about a second and serves the new script.
3. **Embed.** The site owner adds the script tag. CDNs and browsers cache it by `ETag`.
4. **Submit.** A visitor opens a form; the script fetches a fresh timing token, then sends the message. The server checks origin, rate limits, size, honeypot, and token, stores the row, and answers.
5. **Change a module.** The operator edits a module file and asks for a reload with the CLI. The server re-reads the folder, rebuilds scripts, and records what loaded or was skipped; the CLI prints that result. No static site is rebuilt.
6. **Read the inbox.** The operator opens the status page or runs the status command. A consumer pulls rows newer than the last id it has seen, as JSONL.

## Non-Goals (v1)
- Any HTTP or JSON admin API, admin forms, or other way to change state over HTTP.
- Any outbound network call.
- Built-in modules in the binary. Modules come only from `--modules-dir`.
- Any login, user, password, session, role, or authentication.
- Ad-tech, cross-site tracking, visitor identifiers, cookies, consent banners.
- CMS, general database API, ORM, or business workflows.
- JavaScript build tools, bundlers, transpilers, or module syntax checking.
- Clustering, serverless, or network filesystems.
- Automatic deletion or retention of stored submissions.

## Acceptance Criteria
1. `CGO_ENABLED=0 go build ./...` produces one binary, `jss` (the project stays js-server); the only third-party dependency is `modernc.org/sqlite` (and its own dependencies).
2. One command starts the server. The public listener answers only the script, token, submission, and health routes; every status route returns `404` there.
3. The status listener refuses to start on a non-loopback address, rejects unexpected `Host` headers, answers only `GET`/`HEAD`, and changes nothing.
4. Site scripts contain the runtime plus every enabled, loaded module, each in its own scope, with a strong `ETag`; `If-None-Match` returns `304`; the `ETag` changes after a CLI toggle or reload that changes content, within about a second, while the server keeps running.
5. Token and submission routes accept only registered origins and reject missing, `null`, and unlisted ones, never echoing an unlisted origin or `*`.
6. Submissions are rejected when over the size cap, carrying a bad, too-young, or expired token, or over per-IP or per-token rate limits; honeypot hits are not stored.
7. Accepted submissions are committed to SQLite before the response.
8. The inbox can be pulled as JSONL incrementally by id, from the CLI and from the status listener, without visitor-typed text being able to send terminal escape sequences.
9. The database file is private to its OS user; the CLI is the only way to change sites, origins, and switches.
10. No secret ever appears in SQLite, exports, logs, or the repo.
11. All tests run offline and `go test -race ./...`, `go vet ./...`, `gofmt -l .`, `CGO_ENABLED=0 go build ./...`, and `govulncheck ./...` pass cleanly.
