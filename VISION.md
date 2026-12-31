# js-server — Vision

## North Star
js-server is a tiny, standalone, MIT-licensed, free and open-source Go + SQLite server that acts as a **script switchboard and safe submission inbox for static sites**. Each static site adds one tag:

```html
<script src="https://js.example.com/s/<site>.js" defer></script>
```

That one file contains exactly the vanilla JavaScript snippets the operator has switched on for that site. The same server receives the small, cookie-free, zero-captcha messages those snippets send back (for example a "report this listing" form) and stores them safely. Turning a capability on or off for a site, or fixing a snippet, needs no rebuild or redeploy of the static site.

## Public FOSS Engine vs Private Modules

js-server is a generic engine for any static site. It contains **zero business- or domain-specific logic**.

- **Public `Vacuumware/js-server`** owns only the generic engine (plus a tiny shared browser runtime header) and a plain starter snippet in `examples/`.
- **Modules** are plain `.js` files in a folder on the server, loaded with `--modules-dir`. There are no built-in modules baked into the Go binary — an operator can point `--modules-dir` at `./examples` to try it out, or at their own private folder of site snippets. Private modules are never committed to the public repo, and they can change without rebuilding any static site.
- **Private consumers** pull what js-server received through its JSONL export. Business workflows (verification, notifications, moderation, syncing to external systems) live there, not in js-server.

## Core Engine

- **One binary, `jss`, with one `jss up` command.** The project and repo are named js-server; the binary and its CLI are `jss`. It runs as one process (under systemd, tmux, or similar) with two separate HTTP listeners.
  - **Public listener**, for the whole world (behind any reverse proxy or CDN). It serves only `/s/<site>.js`, `/t/<site>` (uncached timing-token endpoint), `/in/<site>/<module>`, and `/healthz`.
  - **Status listener**, bound to loopback only and reached privately (for example through `tailscale serve`). It is strictly read-only: one HTML status page and a JSONL export. It has no forms, no buttons, and no state-changing routes. It is separate from the public listener because submissions contain personal data typed by visitors, so they must never be reachable from the internet, and js-server refuses to add a login.
- **The CLI is the switchboard.** Operator commands (register sites and origins, switch modules on or off per site, request a module reload, export, status) write and read the SQLite file directly. There is no HTTP or JSON admin API. Access control is ordinary file permissions on the database. The running server notices database changes within about a second and rebuilds its scripts.
- **Strict `Origin` allowlist.** The server checks the `Origin` header itself on browser submissions and rejects missing, `null`, or unregistered origins. Because non-browser clients can forge `Origin`, it acts as a browser filter rather than authentication; anti-spam and rate limits still apply.
- **Cookie-free, zero-captcha anti-spam.** A payload size cap, a honeypot field, a stateless HMAC timing token, and per-IP and per-token rate limits. Because `/s/<site>.js` is cached by CDNs and browsers, it never embeds a per-visitor token; the snippet fetches a fresh token on demand from the uncached `/t/<site>` endpoint (`Cache-Control: no-store`). Behind a CDN or reverse proxy, per-IP limits use the visitor's real address from a header set by a configured trusted proxy, never the proxy's address and never an untrusted header.
- **Cache-friendly scripts.** `/s/<site>.js` is assembled in memory from the site's enabled snippets, carries a content-hash `ETag`, and is served with cache headers for CDNs and browsers.
- **SQLite in WAL mode.** One database file on local disk, using pure-Go SQLite (`modernc.org/sqlite`). No separate database server.
- **JSONL export.** Accepted submissions are stored before the visitor gets an answer. Consumers pull new rows as JSONL, starting after the last id they have seen.

**v1 scope.** v1 is exactly `jss up` (one public and one loopback-only status listener), the four public routes above, the CLI commands `site add`, `site list`, `site origins`, `module enable`, `module disable`, `reload`, `export`, `status`, and `version`, and the read-only status page with `/export.jsonl`, and nothing else. Anything not listed is out of scope; `specs/001-v1/spec.md` has the details.

## Modules & Examples

- **One module mechanism (`--modules-dir`)**: every module is a plain `.js` file in `--modules-dir`, wrapped in its own scope when concatenated into `/s/<site>.js` and able to post to `/in/<site>/<module>`. An explicit reload (`jss reload` or a restart) re-reads the folder and rebuilds affected site scripts and `ETag`s.
- **Starter `examples/` in the repo**: `examples/popover.js`, a small, readable feedback popover that works directly with `--modules-dir ./examples` or can be copied and customized freely.

## Core Philosophy

- **Minimal, boring, zero magic.** Small, readable code and explicit behaviour. Nothing mutates or deletes stored data in the background unless the operator configured it.
- **One static binary.** Pure Go, no CGO, no Node/npm build step, no external database, no login or auth framework.
- **Plain, inspectable state.** The SQLite file and the `--modules-dir` folder are the state. Both can be backed up, copied, or inspected with ordinary tools.
- **Zero lock-in.** Self-hosted, MIT licensed, standard HTTP and JSON, plain JavaScript snippets, not tied to one hosting or CDN provider.
- **Kind to visitors.** Mobile-first, lightweight vanilla JavaScript, safe under a strict Content-Security-Policy, no cookies, no cross-site tracking.
- **Secure wherever it is hosted.** Writes happen only through the CLI with file-permission access to the database; private data is readable only on loopback.

## Permanent Non-Goals

- **Never a user-auth system.** No logins, passwords, sessions, accounts, or roles. Access is controlled by OS file permissions on the database and by keeping the read-only status listener on loopback.
- **Never a marketing or ad-tech tag manager.** No third-party ad pixels, no cross-site tracking cookies, no consent-banner machinery.
- **Never a full backend-as-a-service, CMS, ORM, or general database API.** No PocketBase- or Supabase-style sprawl.
- **Never business-specific workflows.** No messaging campaigns, payment or tier logic, or domain-specific moderation in the core. Those belong to private consumers of the export.
- **Never a JavaScript bundler, transpiler, or Node toolchain.** Snippets are plain JavaScript concatenated directly as written.
- **Never a multi-node cluster or a serverless/network-filesystem deployment target.** js-server is single-node and stores its SQLite WAL database on local disk by design.
