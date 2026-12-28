# Architecture Decision Records

Every decision that is expensive to reverse gets a short record here: the context, the decision, the alternatives and the consequences. Accepted records are not rewritten; a later record supersedes an earlier one. Decisions awaiting the maintainer's call are committed as **Proposed**.

```
# NNNN. Title

- **Status:** Proposed | Accepted | Superseded by NNNN
- **Date:** YYYY-MM-DD

## Context
## Decision
## Alternatives considered
## Consequences
```

| # | Title | Status |
|---|---|---|
| [0001](./0001-record-decisions.md) | Record decisions as ADRs | Accepted |
| [0002](./0002-go-single-binary.md) | Go, single static binary | Accepted (amended by 0032) |
| [0003](./0003-sqlite-pure-go.md) | SQLite via pure-Go driver | Accepted (amended by 0015, 0027) |
| [0004](./0004-secrets-at-rest.md) | Secrets at rest | Accepted |
| [0005](./0005-config-flags-and-env.md) | Config via flags and env | Accepted (amended by 0016, 0023) |
| [0006](./0006-input-validation.md) | Input validation, never a shell | Accepted |
| [0007](./0007-git-workflow.md) | Git workflow and rulesets | Accepted |
| [0008](./0008-pr-size-limit.md) | PR size limit, stacked PRs | Accepted |
| [0009](./0009-dty-short-name.md) | "dty" short name in identifiers | Accepted (amended by 0029) |
| [0010](./0010-caddy-routing.md) | Caddy routing, loopback ports | Accepted |
| [0011](./0011-docker-client.md) | Docker via moby client | Accepted |
| [0012](./0012-deploy-pipeline.md) | Deploy pipeline | Accepted (amended by 0026, 0028, 0031) |
| [0013](./0013-registry-credentials.md) | Registry credentials per app | Accepted |
| [0014](./0014-comment-policy.md) | Comments only carry missing context | Accepted |
| [0015](./0015-migrations.md) | SQL migrations + migrate package | Accepted |
| [0016](./0016-config-naming.md) | Kind-first config names | Accepted (amended by 0031, 0035) |
| [0017](./0017-named-constants.md) | Named constants, SCREAMING_SNAKE | Accepted |
| [0018](./0018-ci-required-tests.md) | CI tests gate merges to main | Accepted |
| [0019](./0019-fiber-http-server.md) | Fiber v3 HTTP server | Accepted (amended by 0034) |
| [0020](./0020-two-binaries.md) | Two binaries: dtyd + dty | Accepted (amended by 0023) |
| [0021](./0021-deploy-api-contract.md) | Deploy API contract | Accepted |
| [0022](./0022-admin-auth.md) | Admin auth and token scoping | Accepted |
| [0023](./0023-urfave-cli.md) | urfave/cli for commands and flags | Accepted |
| [0024](./0024-api-file-per-resource.md) | One file per API resource | Accepted |
| [0025](./0025-web-shell-default-on.md) | Web shell enabled by default | Accepted |
| [0026](./0026-health-check-gate.md) | Health-check gate before switch | Accepted |
| [0027](./0027-sqlc.md) | sqlc on SQLite, portable to Postgres | Accepted |
| [0028](./0028-rollback.md) | Rollback: exact image and env | Accepted |
| [0029](./0029-lowercase-name.md) | Product name is lowercase daemontty | Accepted |
| [0031](./0031-housekeeping.md) | Orphan sweep and image pruning | Accepted |
| [0032](./0032-web-dashboard.md) | Web UI is a full admin dashboard | Accepted |
| [0033](./0033-audit-log.md) | Append-only audit log | Accepted |
| [0034](./0034-log-streaming.md) | Live logs over Server-Sent Events | Accepted |
| [0035](./0035-web-shell.md) | Web shell over WebSocket | Accepted |
| [0036](./0036-releases.md) | Releases: checksummed builds, dty image | Accepted |
| [0037](./0037-installer.md) | One-command installer | Accepted |
