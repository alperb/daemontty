# 0002. Go, shipped as a single static binary

- **Status:** Accepted (amended by 0032)
- **Date:** 2026-12-27

## Context

daemontty installs onto a fresh VPS with one command. Whatever we ship has to run there with no runtime, no package manager steps beyond Docker and Caddy, and it has to talk to the Docker Engine API, SQLite, Caddy's admin API, and browsers over WebSocket.

## Decision

Write the daemon in **Go** and ship one statically linked binary (`CGO_ENABLED=0`) that contains the daemon, the HTTP API, and the web tty UI (`go:embed`).

Dependency policy: standard library first; every third-party module must be justified in an ADR or the PR that adds it.

Repository layout: `cmd/daemontty/` (entry point), `internal/...` (packages), `web/` (embedded assets), `scripts/install.sh`, `docs/adr/`.

## Alternatives considered

- **Rust.** Comparable binary story and stronger guarantees, but slower to ship for a solo spare-time project; Docker and Caddy ecosystems are Go-native.
- **Node/Python.** Needs a runtime on the host and makes "one binary, one command" install harder.

## Consequences

- Cross-compiling for `linux/amd64` and `linux/arm64` is a `GOOS/GOARCH` switch.
- Any dependency that needs cgo is effectively ruled out (see [0003](./0003-sqlite-pure-go.md)).
