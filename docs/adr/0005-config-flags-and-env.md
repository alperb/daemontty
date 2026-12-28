# 0005. Configuration via flags with DTY_* env fallbacks

- **Status:** Accepted (amended by 0016, 0023)
- **Date:** 2026-12-27

## Context

The daemon needs about eight settings (data dir, listen address, admin domain, Caddy admin URL, ACME email, and so on). It runs under systemd, which already has a standard way to pass settings: `EnvironmentFile=`.

## Decision

- Every setting is a command-line flag whose default comes from a `DTY_<NAME>` environment variable, for example `--admin-domain` / `DTY_ADMIN_DOMAIN`.
- The installer writes `/etc/daemontty/daemontty.env` and the systemd unit loads it. `daemontty.env.example` in the repo documents every variable.
- No config-file format (TOML/YAML) and no config library.

## Alternatives considered

- **TOML/YAML file.** It needs a parser dependency and a second place to look. Our settings are flat key/value pairs.
- **Settings stored in SQLite and edited in the UI.** That creates a chicken-and-egg problem for the settings needed *before* the UI is reachable (listen address, admin domain).

## Consequences

- `daemontty serve --help` is the complete reference.
- Secrets never go in this file. Everything secret lives encrypted in the database or in `secret.key`.
