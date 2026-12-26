# js-server — Vision

## North Star
js-server is a tiny, standalone, MIT-licensed, free and open-source Go + SQLite server that acts as a **script switchboard and safe submission inbox for static sites**. Each static site adds one tag:

```html
<script src="https://js.example.com/s/<site>.js" defer></script>
```

That one file contains exactly the vanilla JavaScript snippets the operator has switched on for that site. The same server receives the small, cookie-free, zero-captcha messages those snippets send back (interaction beacons and form submissions) and stores them safely. Turning a capability on or off for a site, or fixing a snippet, needs no rebuild or redeploy of the static site.

## Public FOSS Engine vs Private Modules

js-server is a generic engine for any static site. It contains **zero business- or domain-specific logic**.

- **Public `Vacuumware/js-server`** owns only the generic engine (plus a tiny shared browser runtime header) and plain starter snippets in `examples/`.
- **Modules** are plain `.js` files in a folder on the server, loaded with `--modules-dir`. There are no built-in modules baked into the Go binary — an operator can point `--modules-dir` at `./examples` to try it out, or at their own private folder of site snippets. Private modules are never committed to the public repo, and they can change without rebuilding any static site.
- **Private consumers** read what js-server received through its outbound webhooks and JSONL export. Business workflows (verification, notifications, moderation, syncing to external systems) live there, not in js-server.

## Core Engine

- **Multi-domain site registry.** Each registered site has a short name used in URLs and a list of allowed origins (its domains).
- **Two separate HTTP listeners in one binary.**
  - **Public listener**, behind a reverse proxy and Cloudflare, for the whole world. It serves only `/s/<site>.js`, `/in/<site>/<module>`, `/t/<site>` (uncached timing-token endpoint), and `/healthz`. Admin routes do not exist on this port.
  - **Admin listener**, bound to loopback and reached over Tailscale (or a trusted reverse proxy). It has no login, passwords, or session cookies, because the network is the access control. It serves a tiny server-rendered HTML switchboard, a small JSON API, and the same actions through the CLI.
- **Switchboard.** Register sites and their origins, switch each module from `--modules-dir` on or off per site, and trigger an explicit reload when a file in `--modules-dir` changes.
- **Strict `Origin` allowlist.** The server checks the `Origin` header itself on browser submissions and rejects missing, `null`, or unregistered origins. Because non-browser clients can forge `Origin`, it acts as a browser filter rather than authentication; anti-spam and rate limits still apply.
- **Cookie-free, zero-captcha anti-spam.** A payload size cap, a honeypot field, a stateless HMAC timing token, and per-IP and per-key rate limits. Because `/s/<site>.js` is cached by Cloudflare and browsers, it never embeds a per-visitor token; the snippet fetches a fresh token on demand from the uncached `/t/<site>` endpoint (`Cache-Control: no-store`) when a visitor opens a form. Behind Cloudflare or a reverse proxy, per-IP limits use the visitor's real address from `CF-Connecting-IP` or a trusted forwarded header, never the proxy's address.
- **Cloudflare-friendly caching.** `/s/<site>.js` is assembled in memory from the site's enabled snippets, carries a content-hash `ETag`, and is served with cache headers for Cloudflare and browsers. An optional purge hook (off by default) can purge that single URL from Cloudflare after a toggle or module reload.
- **SQLite in WAL mode.** One database file on local disk, using pure-Go SQLite (`modernc.org/sqlite`). No separate database server.
- **Async webhooks and JSONL export.** Accepted submissions are stored and answered immediately; outbound webhooks run afterwards without blocking the visitor's response. The inbox can also be exported as JSONL or JSON for scripts, cron jobs, or agents.

## Modules & Examples

- **One module mechanism (`--modules-dir`)**: every module is a plain `.js` file in `--modules-dir`, wrapped in its own scope when concatenated into `/s/<site>.js` and able to post to `/in/<site>/<module>`. An explicit reload (admin action or restart) re-reads the folder and rebuilds affected site scripts and `ETag`s.
- **Starter `examples/` in the repo**: small, readable vanilla JS examples (such as `examples/beacon.js` for interaction counters and `examples/popover.js` for a lightweight feedback popover) that work directly with `--modules-dir ./examples` or can be copied and customized freely.

## Core Philosophy

- **Minimal, boring, zero magic.** Small, readable code and explicit behaviour. Nothing mutates or deletes stored data in the background unless the operator configured it.
- **One static binary.** Pure Go, no CGO, no Node/npm build step, no external database, no login or auth framework.
- **Plain, inspectable state.** The SQLite file and the `--modules-dir` folder are the state. Both can be backed up, copied, or inspected with ordinary tools.
- **Zero lock-in.** Self-hosted, MIT licensed, standard HTTP and JSON, plain JavaScript snippets.
- **Kind to visitors.** Mobile-first, lightweight vanilla JavaScript, safe under a strict Content-Security-Policy, no cookies, no cross-site tracking.
- **Network is the admin boundary.** Administration happens only on the private listener.

## Permanent Non-Goals

- **Never a user-auth system.** No logins, passwords, sessions, accounts, or roles. Admin access is controlled at the network level (Tailscale, loopback, or a trusted reverse proxy).
- **Never a marketing or ad-tech tag manager.** No third-party ad pixels, no cross-site tracking cookies, no consent-banner machinery.
- **Never a full backend-as-a-service, CMS, ORM, or general database API.** No PocketBase- or Supabase-style sprawl.
- **Never business-specific workflows.** No messaging campaigns, payment or tier logic, or domain-specific moderation in the core. Those belong to private webhook consumers.
- **Never a JavaScript bundler, transpiler, or Node toolchain.** Snippets are plain JavaScript concatenated directly as written.
- **Never a multi-node cluster or a serverless/network-filesystem deployment target.** js-server is single-node and stores its SQLite WAL database on local disk by design.

## Deferred, Not Rejected

- **Built-in MCP endpoint** on the admin listener so AI agents can call the same admin actions directly. Until then, agents use the admin JSON API or CLI over Tailscale.
- **Repeatable `--modules-dir`** flag if operators later want to mount multiple separate module folders without symlinks.
