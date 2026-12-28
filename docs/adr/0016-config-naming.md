# 0016. Config names say what kind of value they hold

- **Status:** Accepted (amended by 0031, 0035)
- **Date:** 2026-12-28

## Context

In review, the maintainer found the config names ambiguous. `Listen` doesn't say whether it is a port, an address or a flag. `DockerHost` could be a hostname, a URL or a socket. Config names are user-facing (flags, env vars, the systemd env file), so they are expensive to change after release.

## Decision

Each setting is named **`<Kind><Subject>`**, where the kind tells the reader what shape of value to supply. The Go field, the flag and the env var all use the same words:

| Go field | Flag | Env var | Value |
|---|---|---|---|
| `PathDataDir` | `--path-data-dir` | `DTY_PATH_DATA_DIR` | directory path |
| `HostListen` | `--host-listen` | `DTY_HOST_LISTEN` | `host:port` dtyd binds |
| `DomainAdmin` | `--domain-admin` | `DTY_DOMAIN_ADMIN` | public domain of the admin UI and API |
| `URLCaddyAdmin` | `--url-caddy-admin` | `DTY_URL_CADDY_ADMIN` | URL |
| `HostCaddyListen` | `--host-caddy-listen` | `DTY_HOST_CADDY_LISTEN` | `host:port` Caddy's HTTPS server binds |
| `EmailACME` | `--email-acme` | `DTY_EMAIL_ACME` | email address |
| `PathDockerSocket` | `--path-docker-socket` | `DTY_PATH_DOCKER_SOCKET` | unix socket path |
| `DurationDeployTimeout` | `--duration-deploy-timeout` | `DTY_DURATION_DEPLOY_TIMEOUT` | Go duration, e.g. `10m` |

Kinds in use: `Path`, `Host` (host:port), `Domain`, `URL`, `Email`, `Duration`.

The Docker setting is now a **socket path** rather than a free-form `DOCKER_HOST` URL. daemontty is single-host by design, so a TCP Docker endpoint is out of scope. A path is easier to name and to validate (it must be absolute). The timeout is a **duration** (`10m`) rather than a bare number of seconds.

This amends [0005](./0005-config-flags-and-env.md): the mechanism (flags with `DTY_*` env fallbacks) is unchanged, and only the names change.

## Alternatives considered

- **Keep short names and rely on help text.** Help text is not visible in a systemd env file or a CI variable list.
- **Nest by component (`DTY_CADDY_ADMIN_URL`).** This groups related settings, but the kind ends up at the end, where it is easy to drop. The maintainer's examples put the kind first.

## Consequences

- Names are longer, but each one is self-describing.
- New settings must pick a kind prefix. If none fits, add a new kind to this ADR.
