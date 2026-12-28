# 0025. The web shell is enabled by default

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

Milestone 3 adds a shell into a running container from the browser terminal (Docker exec over WebSocket). The brief requires:

- It is behind admin auth.
- It is audit-logged.
- It can be disabled entirely with a config flag.

The brief did not say whether it starts on or off. That is a security trade-off. Off by default shrinks the attack surface of a fresh install. On by default delivers the "tty moment" the product is named for, without hunting for a setting first.

## Decision

- The web shell is **on by default**. It is turned off with `--enable-web-shell=false` / `DTY_ENABLE_WEB_SHELL=false`. The flag follows the kind-first naming in [0016](./0016-config-naming.md).
- When it is off, the shell routes are not registered at all, rather than returning 403. Nothing is listening that could be misconfigured.
- Opening a shell always requires the admin session ([0022](./0022-admin-auth.md)). Deploy tokens can never open one.
- Every shell session is written to an audit log table: who (admin), when it started and ended, which app and container, and the client IP. The log is not editable through the API.

## Alternatives considered

- **Off by default, opt-in.** Safer on paper. But the admin can already run arbitrary images on the host via deploys, so the shell adds convenience, not new power. And making the product's headline feature opt-in hides it. Rejected by the maintainer.

## Consequences

- A stolen admin session means a shell in every app container. The admin session is already equivalent to root on the host ([0022](./0022-admin-auth.md)), so this does not change the trust model. The README's security section must say so plainly.
- Operators with stricter requirements turn it off with one env var.
