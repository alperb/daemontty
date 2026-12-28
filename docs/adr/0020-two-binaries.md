# 0020. Two binaries: `dtyd` on the server, `dty` for CI and laptops

- **Status:** Accepted (amended by 0023)
- **Date:** 2026-12-28

## Context

The original brief listed "No CLI" as a v1 non-goal: CI would call the deploy API with `curl`. The maintainer decided instead that daemontty ships two binaries, one for the server and one for clients (laptops, GitLab/GitHub pipelines). A raw `curl` step can't easily show the deploy log, distinguish "deploy failed, old version still serving" from "couldn't reach the server", or refuse to send a token over plain HTTP.

## Decision

- **`dtyd`** (`cmd/dtyd`) is the server: `dtyd serve`, `dtyd set-password`, `dtyd version`. The `d` suffix follows the Unix daemon convention (`sshd`, `containerd`).
- **`dty`** (`cmd/dty`) is the client. It uses only the Go standard library, so it stays small (about 9 MB static) and easy to drop into any CI image.
- **v0.1 scope of `dty`: `dty deploy` only**, authenticated with the per-app deploy token.
  - The token is read **only from `DTY_TOKEN`**, never from a flag, so it can't leak into process lists or CI job logs.
  - The server URL must be `https://`. Plain `http://` is allowed only for `localhost`/loopback.
  - It waits for the deploy, prints the deploy log, and exits with `0` deployed, `1` deploy failed (previous version still serving), or `2` usage/auth/connection error.
  - `--no-wait` queues the deploy and prints the status URL.
- **Laptop admin commands are deferred** (apps, env, logs, shell, rollback). When they come, they will use a new *admin API token* type created in the web tty. They will not use the admin password or a session cookie.
- `curl` keeps working. The deploy API is the contract, and `dty` is a convenience over it.

## Alternatives considered

- **Server name `daemontty`, client `dty`.** The maintainer preferred the `dtyd`/`dty` pair.
- **A full admin CLI now** (via admin tokens or `dty login`). That would add a second token type and a lot of scope to Milestone 1.

## Consequences

- This supersedes the brief's "No CLI" non-goal, for the deploy command only.
- Releases ship both binaries for `linux/amd64` and `linux/arm64`, plus `darwin` builds of `dty` (Milestone 4).
- The `dty` exit codes are part of the CI contract and must stay stable.
