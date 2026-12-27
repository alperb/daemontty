# 0006. Strict validation of names, domains and image references; never a shell

- **Status:** Accepted
- **Date:** 2026-12-27

## Context

User input from both the admin and CI deploy tokens flows into Docker container names and labels, Caddy routing config, and URLs. The brief requires that the deploy API validate image references and never pass user input to a shell.

## Decision

- **No shell, anywhere.** Docker is driven through its HTTP API and Caddy through its admin API. No `exec.Command` is used for user-influenced operations.
- All validation lives in `internal/validate`. It runs at the API boundary before anything is stored or acted on:
  - **App name:** `^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`. It is safe in container names, URLs and labels. Apps cannot be renamed, because the name is part of every container name and deploy URL.
  - **Domain:** a lowercase fully-qualified hostname, with no scheme, port, path or wildcard.
  - **Image:** parsed with **`github.com/distribution/reference`**, the grammar the Docker engine itself uses, and stored in normalised form (`nginx` → `docker.io/library/nginx:latest`).
  - **Env var names:** `^[A-Za-z_][A-Za-z0-9_]{0,127}$`. Values are any text without NUL, up to 32 KiB.
  - **Health path:** an absolute URL path.

## Alternatives considered

- **A hand-written image regex.** Easy to get subtly wrong (digests, registry ports, uppercase). `distribution/reference` is already a dependency of the Docker client we use, so it costs nothing extra.
- **Letting Docker reject bad input.** The error would come mid-deploy instead of as a clean 400, and Caddy config does not validate hostnames for us.

## Consequences

- Some exotic but legal values (uppercase app names, IDN domains) are rejected. They can be loosened later; tightening later would break existing apps.
