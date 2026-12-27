# 0017. No magic numbers: named constants in SCREAMING_SNAKE_CASE

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

In review, the maintainer flagged bare numbers like `12`, `72` and `32` in `HashPassword` as magic numbers. The reader can't tell what they are, and the same value repeated in several places can drift.

## Decision

- Every literal that carries meaning (a limit, size, timeout, cost, permission, count or default) is a **named constant**. This applies to all packages, including tests where the value means something (for example a key length).
- Constants use **`SCREAMING_SNAKE_CASE`, measure first**: `LENGTH_PASSWORD_MINIMUM`, `DURATION_BUSY_TIMEOUT`, `PERMISSION_FILE_KEY`, `DEFAULT_HOST_LISTEN`, `PREFIX_TOKEN`. Prefixes in use: `LENGTH_`, `COUNT_`, `DURATION_`, `SIZE_`, `PORT_`, `PERMISSION_`, `DEFAULT_`, `MINIMUM_`/`MAXIMUM_` (or a `_MINIMUM`/`_MAXIMUM` suffix), `PREFIX_`, `NAME_`, `VERSION_`, `COST_`.
- Constants live at the top of the package that owns the concept. Other packages reference them (`secrets.LENGTH_KEY_BYTES`) instead of repeating the value.
- Length limits are enforced with explicit `len()` checks against the constant, not by arithmetic inside regex quantifiers.

Not covered: `0` and `1` used as plain indices or counters, and test fixture data whose exact value is irrelevant (for example the byte used to fill a test key).

## Alternatives considered

- **Go's `MixedCaps` for constants** (`LengthPasswordMinimum`). This is idiomatic Go, but the maintainer explicitly asked for `LENGTH_PASSWORD_MINIMUM`. Screaming case also makes constants stand out from variables at a glance. Linters that flag underscores in names are configured to ignore this.

## Consequences

- Some constants are exported only because another package needs them (for example key length in tests).
- Error messages interpolate the constants, so the message and the check cannot disagree.
