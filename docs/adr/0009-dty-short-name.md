# 0009. "dty" as the short name in identifiers

- **Status:** Accepted (amended by 0029)
- **Date:** 2026-12-27

## Context

"daemontty" is long. It shows up in many places users type, read or grep: token prefixes, environment variables, cookies, container names and Docker labels. A short, consistent prefix makes these easier to recognise and to scan for.

## Decision

Use **`dty`** as the short form of daemontty in machine identifiers:

| Where | Form | Example |
|---|---|---|
| Deploy tokens | `dty_` prefix | `dty_3q2-…` |
| Environment variables (config) | `DTY_` prefix | `DTY_ADMIN_DOMAIN` |
| Session cookie | `dty_session` | |
| Container names | `dty-<app>-<deploy id>` | `dty-web-42` |
| Docker labels | `dty.*` | `dty.app=web`, `dty.deploy=42` |
| Caddy server name | `dty` | `apps.http.servers.dty` |

The full name **`daemontty`** stays for the product, the Go module, documentation, systemd unit and filesystem paths (`/var/lib/daemontty`, `/etc/daemontty`), where clarity beats brevity.

## Alternatives considered

- **`daemontty` everywhere.** Clear, but long in tokens and env var names.
- **`dtty`.** Used in the first draft. `dty` is shorter and is the name the maintainer chose.

## Consequences

- Secret scanners can match deploy tokens with `dty_[A-Za-z0-9_-]{43}`.
- Changing these later breaks existing tokens, configs and container discovery, so they should be treated as stable from v0.1.0.
