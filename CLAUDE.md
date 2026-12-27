# DaemonTTY — working notes for agents

Terminal-first deploy target for CI: the pipeline builds the image, DaemonTTY deploys it to a VPS and gives a live tty. Read the ADRs in `docs/adr/` before changing behaviour.

## Rules (see ADRs 0001, 0007, 0008, 0014)

- Record every decision that is hard to reverse as an ADR in `docs/adr/NNNN-title.md`, and add it to the index table. Accepted ADRs are never rewritten: write a new one that supersedes or amends. Decisions waiting on the maintainer go in as **Proposed**.
- Branch names: `feature/<feature_name>`.
- Never add an AI `Co-Authored-By` trailer to commits.
- Commits must be signed.
- PRs stay at or under 3000 changed lines (additions + deletions, go.sum included). Split larger work into stacked PRs.
- Comments only when a reader needs context the code can't give: a non-obvious why, a contract, a hazard, or an ADR pointer. Delete anything that restates the code. That includes name-only doc comments on exported identifiers and section banners.
- Use stdlib-first Go and justify every new dependency.
- Stay inside the MVP scope. Non-goals include building from source, managed DBs, previews, multi-server, teams/RBAC, compose import, and a CLI client.

## Layout

- `cmd/daemontty/`: entry point (`serve`, `set-password`).
- `internal/config`: flags with `DTY_*` env fallbacks.
- `internal/secrets`: tokens, bcrypt, AES-GCM box.
- `internal/validate`: input validation.
- `internal/store`: SQLite schema, migrations and queries.
- `web/`: embedded UI.
- `scripts/install.sh`: installer.

## Commands

```sh
go test ./...
go vet ./...
CGO_ENABLED=0 go build ./cmd/daemontty
```
