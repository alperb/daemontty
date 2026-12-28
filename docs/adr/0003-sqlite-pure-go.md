# 0003. SQLite via the pure-Go modernc driver

- **Status:** Accepted (amended by 0015, 0027)
- **Date:** 2026-12-27

## Context

State is small: one admin, a handful of apps, their env vars, deploy tokens, sessions and deploy history. It must survive restarts and be trivial to back up. [0002](./0002-go-single-binary.md) requires a cgo-free build.

## Decision

- Store everything in one SQLite file, `<data-dir>/daemontty.db` (default `/var/lib/daemontty`).
- Use **`modernc.org/sqlite`** through `database/sql`. It is a pure-Go translation of SQLite, so the binary stays static.
- WAL journal, `foreign_keys=ON`, `busy_timeout=5000`, and a **single open connection**. One writer at a time is how SQLite works anyway, and it removes `SQLITE_BUSY` surprises.
- Migrations are an ordered list of SQL strings in `internal/store`, tracked with `PRAGMA user_version`. They are forward-only.
- Timestamps are stored as Unix seconds (`INTEGER`).

## Alternatives considered

- **`mattn/go-sqlite3`.** It is the reference driver but needs cgo, which breaks static cross-compilation.
- **Postgres.** It is another service to install and operate, which is overkill for this data size.
- **A JSON/BoltDB file.** It has no relational integrity for the app → tokens → deploys cascades we rely on.
- **A migration library (goose, migrate).** It adds a dependency for about 20 lines of code.

## Consequences

- The modernc driver is slower than cgo SQLite and adds about 10 MB to the binary. Neither matters at this scale.
- Backup is "copy one file" (plus the key file, see [0004](./0004-secrets-at-rest.md)).
