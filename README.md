# js-server

JS Server (the `jss` binary) is a tiny Go + SQLite server that acts as a script switchboard and safe submission inbox for static sites: each site loads one `/s/<site>.js` with the snippets switched on for it, and the server stores what those snippets send back.

## Building

Requires Go 1.27.5 or newer; earlier Go versions have known standard-library vulnerabilities.

```sh
CGO_ENABLED=0 go build -o jss ./cmd/jss
```

## Usage

```sh
jss up --modules-dir ./examples
```

`jss up` creates the database (default `./js-server.db`, mode `0600`) if it does not exist, and runs two listeners:

- **Public** (`--public-addr`, default `127.0.0.1:8080`): serves `/s/<site>.js`, `/t/<site>`, `/in/<site>/<module>`, and `/healthz`. Put it behind your reverse proxy or CDN.
- **Status** (`--status-addr`, default `127.0.0.1:8081`): loopback only and read-only, with a status page and a JSONL export. It has no login, so reach it privately (for example through `tailscale serve`).

Key flags:

| Flag | Meaning |
|---|---|
| `--modules-dir <dir>` | Folder of module `.js` files (required). |
| `--db <path>` | SQLite database (default `./js-server.db`). |
| `--public-addr <addr>` | Public listener address (default `127.0.0.1:8080`). |
| `--status-addr <addr>` | Status listener; a literal loopback IP with a port (default `127.0.0.1:8081`). |
| `--status-hosts <list>` | Comma-separated `Host` values the status listener accepts. |
| `--trusted-proxies <cidrs>` | Comma-separated CIDRs of direct peers allowed to set the client-IP header. |
| `--client-ip-header <name>` | `CF-Connecting-IP` (default) or `X-Forwarded-For`. |
| `--public-url <url>` | `https` URL of the public listener, used only to render embed tags. |

Run `jss version` to print the version and build revision.

Run `jss -h` for the other commands and `jss up -h` for all flags.

**Warning:** a trusted local reverse proxy must only accept traffic from the CDN, or overwrite the client-IP header; otherwise visitors choose their own IP.

## Licence

MIT, see [`LICENSE`](LICENSE).
