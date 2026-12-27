# 0015. SQL migration files applied by an in-house migration manager

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

[0003](./0003-sqlite-pure-go.md) kept migrations as Go string literals inside `internal/store`, tracked with `PRAGMA user_version`. In review, the maintainer asked for migrations to live in their own folder and be applied by a dedicated migration manager. Mixing schema history into the data-access package makes both harder to read. `user_version` records only a number, so it cannot notice a migration that was edited after it ran.

## Decision

- **`migrations/`** (repo root) holds plain SQL files named `NNNN_description.sql`, for example `0001_initial.sql`. They are embedded into the binary with `go:embed` (package `migrations`).
- **`internal/migrate`** is a small manager with no dependencies:
  - Versions must be contiguous from `0001`, with no gaps and no duplicates. Two branches that pick the same number fail to load instead of one being silently skipped.
  - Each migration runs in its own transaction together with its bookkeeping row in **`schema_migrations`** (`version`, `name`, `checksum`, `applied_at`).
  - A **SHA-256 checksum** of each applied file is stored. If a merged migration file is later edited, startup fails with "add a new migration instead".
  - If the database has a migration this binary doesn't know, startup fails. This stops an older `dtyd` from running against a newer schema after a downgrade.
- `store.Open` calls `migrate.Apply` before returning.
- Migrations are forward-only. Rollback means writing a new migration.

## Alternatives considered

- **`pressly/goose` or `golang-migrate`.** Both are mature, but they bring in dependencies and features we don't need (down migrations, many drivers, CLI tooling) for about 100 lines of logic. ADR 0002's dependency policy favours building it here.
- **Keep `PRAGMA user_version`.** It cannot detect edited migrations, and the history stays mixed into Go code.

## Consequences

- Adding a schema change means adding a file. Nothing in `internal/store` changes except the queries.
- There is no released database yet, so the old `user_version` scheme needs no compatibility path.
- `0001_initial.sql` may still change until PR #1 merges. After that it is frozen like any other migration.
