# 0023. urfave/cli for command and flag handling in both binaries

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

`dtyd` and `dty` each had a hand-written subcommand `switch`, a usage string kept in sync by hand, and `flag.FlagSet`s with env fallbacks written as `os.LookupEnv` defaults. Problems with that approach:

- Help text had to be updated manually.
- Required flags were checked ad hoc.
- A malformed env value, such as a bad `DTY_DURATION_DEPLOY_TIMEOUT`, was silently replaced by the default.

The maintainer decided to use `github.com/urfave/cli` for command management.

## Decision

- Use **`github.com/urfave/cli/v3`** for both binaries. It has no transitive dependencies.
- **`dtyd`** has two commands, `serve` and `set-password`. `--version` and `--help` are built in.
- **`dty`** has the command `deploy`. `--server` and `--app` are required and can come from `DTY_SERVER` and `DTY_APP`. `--image` is required. `--env KEY=VALUE` is repeatable and never split on commas.
- **Config** (`internal/config`) defines `cli.Flag`s. Each flag's env var is derived from its name (`path-data-dir` → `DTY_PATH_DATA_DIR`), so the two can't drift apart, and `--help` lists the env var next to every flag.
  - Precedence: flag, then env var, then default.
  - A malformed env value is now an error instead of being silently ignored.
- `urfave/cli` is told **not to call `os.Exit`** (no-op `ExitErrHandler`). Each binary maps errors to its own exit codes in one place.
  - `dty` keeps the [0020](./0020-two-binaries.md) contract of 0, 1 and 2. urfave's own codes, such as 3 for an unknown command, are mapped to 2.
- The deploy token stays **env-only** (`DTY_TOKEN`). It is deliberately not a flag, even with env sources available, so it never appears in a process list.

This amends [0005](./0005-config-flags-and-env.md), which now uses urfave flags with env sources instead of the hand-rolled mechanism. It also amends [0020](./0020-two-binaries.md): `dty` is no longer stdlib-only.

## Alternatives considered

- **Keep `flag` + manual `switch`.** Zero dependencies, but every new command or flag meant duplicated help text and hand-written env and required-flag handling.
- **`spf13/cobra` (+ viper).** More features (shell completion, generated docs) and a much larger dependency tree. The maintainer chose urfave/cli.

## Consequences

- One dependency added to both binaries (`dty` grows by about 1 MB).
- Running `dty` with no arguments now prints help and exits 0, the conventional CLI behaviour. A `dty` call with a missing or unknown command still exits 2.
- The `version` subcommands are replaced by `--version` / `-v`.
