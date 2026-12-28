# 0024. One file per API resource in internal/api

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

All HTTP handlers lived in one `handlers.go` (about 340 lines), and auth, sessions and the login limiter shared `auth.go`. The maintainer asked for handlers to be split into separate files by concern. Milestones 2 and 3 add rollback, logs and shell endpoints, so a single file would only grow.

## Decision

`internal/api` is organised as one file per resource or concern:

| File | Contents |
|---|---|
| `api.go` | `Server`, route table, error handler, security headers, shared helpers (`decodeJSON`, `badRequest`, `appOf`) |
| `apps.go` | app CRUD and restart |
| `env.go` | app env vars |
| `registry.go` | registry pull credentials |
| `tokens.go` | deploy tokens |
| `deploys.go` | deploy, deploy history, single deploy |
| `session.go` | login and logout |
| `middleware.go` | admin and deploy-token auth, app loading, client IP |
| `login_limiter.go` | login throttling |

- Constants live in the file that uses them (`COUNT_DEPLOYS_LISTED` in `deploys.go`, `NAME_COOKIE_SESSION` in `session.go`).
- The route table stays in one place (`App()` in `api.go`), so every route and its auth middleware can be reviewed together.
- New endpoints go into the file of their resource, or into a new file (for example `logs.go`, `shell.go` in M3), never back into a catch-all.

## Alternatives considered

- **One package per resource** (`internal/api/apps`, …). This means more ceremony: exported handler types, and wiring shared helpers and the `Server` dependencies across packages, all for code that shares one Fiber app and one auth model.
- **Keep `handlers.go`.** It only grows, and the maintainer asked for the split.

## Consequences

- Each file reads on its own. Reviewers can jump from a route in `App()` straight to its file.
- Route registration and middleware order are still centralised. Splitting files does not scatter the security-relevant wiring.
