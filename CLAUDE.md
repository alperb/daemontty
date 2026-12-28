# daemontty — working notes for agents

Terminal-first deploy target for CI: the pipeline builds the image, daemontty deploys it to a VPS and gives a live tty. Read the ADRs in `docs/adr/` before changing behaviour.

## Rules (see ADRs 0001, 0007, 0008, 0014–0017)

- Record every decision that is hard to reverse as an ADR in `docs/adr/NNNN-title.md`, and add it to the index table. Accepted ADRs are never rewritten: write a new one that supersedes or amends. Decisions waiting on the maintainer go in as **Proposed**.
- Branch names: `feature/<feature_name>`.
- The product name is always `daemontty`, lowercase; never "DaemonTTY" (ADR 0029).
- Never add an AI `Co-Authored-By` trailer to commits.
- Commits must be signed.
- PRs stay at or under 3000 changed lines (additions + deletions, go.sum included). Split larger work into stacked PRs.
- Comments only when a reader needs context the code can't give: a non-obvious why, a contract, a hazard, or an ADR pointer. Delete anything that restates the code. That includes name-only doc comments on exported identifiers and section banners.
- No magic numbers. Every meaningful literal is a named constant in `SCREAMING_SNAKE_CASE`, measure first: `LENGTH_PASSWORD_MINIMUM`, `DURATION_BUSY_TIMEOUT`.
- Config names are kind first (`PathDataDir`, `HostListen`, `DomainAdmin`, `URLCaddyAdmin`), and the flag and `DTY_*` env var match.
- Schema changes go in a new `migrations/NNNN_name.sql` file. Never edit a migration that is on `main`.
- Every mutating API route records an audit event (`s.audit`, ADR 0033). Never put secret values in an event; use key names only.
- Use stdlib-first Go and justify every new dependency.
- Stay inside the MVP scope. Non-goals include building from source, managed DBs, previews, multi-server, teams/RBAC, and compose import.

## Layout

- `cmd/dtyd`: server binary (`serve`, `set-password`), built on urfave/cli.
- `cmd/dty`: CI/laptop client (`deploy`), built on urfave/cli. Exit codes 0, 1 and 2 only.
- `internal/api`: Fiber HTTP server. Routes live in `api.go`, with one file per resource (`apps.go`, `deploys.go`, `tokens.go`, …) and auth in `middleware.go` (ADR 0024).
- `internal/deploy`: deploy pipeline and Caddy reconcile loop.
- `internal/health`: HTTP/TCP probe used by the gate before the traffic switch (ADR 0026).
- `internal/runtime`: container interface plus the Docker implementation.
- `internal/caddy`: Caddy JSON config builder and admin API client.
- `internal/config`: flags with `DTY_*` env fallbacks.
- `internal/secrets`: tokens, bcrypt, AES-GCM box.
- `internal/validate`: input validation.
- `internal/store`: the only database boundary. Queries live in `internal/store/queries/*.sql`, and sqlc generates `internal/store/db`, which is never edited by hand. Regenerate with `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.32.0 generate` (ADR 0027).
- `internal/migrate`: migration manager.
- `migrations/`: numbered SQL files, embedded into the binary.
- `web/`: embedded UI.

## Commands

```sh
go test -race ./...
go vet -tags integration ./...
DTY_PATH_DOCKER_SOCKET=/var/run/docker.sock go test -tags integration ./internal/runtime
```
