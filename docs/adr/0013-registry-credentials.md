# 0013. Private registry credentials stored per app

- **Status:** Accepted
- **Date:** 2026-12-27, decided 2026-12-28

## Context

The hero use case deploys `$CI_REGISTRY_IMAGE:$CI_COMMIT_SHORT_SHA` from GitLab's container registry, which is private by default. The Docker Engine API does not read `~/.docker/config.json`; the caller must pass credentials with every pull. Without credentials, the first real deploy fails with `unauthorized`.

## Decision

- Each app can have **one set of registry credentials** (`registry_user` plus a password encrypted per [0004](./0004-secrets-at-rest.md)). The admin sets them once. They are sent with every pull for that app.
- The recommended setup for GitLab is a **project deploy token with only the `read_registry` scope**. It is long-lived, read-only and scoped to one project. For GitHub, use a fine-grained PAT with `read:packages`.
- **Registry credentials are per app only.** The deploy API never accepts credentials in the request body. In particular, GitLab's `CI_JOB_TOKEN` must not leave GitLab: CI sends DaemonTTY only the image reference and its deploy token.

## Alternatives considered

- **Short-lived credentials in the deploy request** (`{"registry_auth": {"username": "gitlab-ci-token", "password": "$CI_JOB_TOKEN"}}`). Rejected by the maintainer. It would need no setup on the server, but it sends a GitLab job token to a third-party host. It also widens what a leaked deploy token's request can carry, and rollbacks or restarts after the job ends could only use images already on the host.
- **Read the host's `~/.docker/config.json`.** This requires `docker login` on the host, credential helpers complicate it, and the credentials end up shared across all apps.
- **Global (not per-app) credentials.** Simpler, but one app's token could pull another project's images.

## Consequences

- One extra setup step per private app (create a deploy token in GitLab, paste it into DaemonTTY).
- Public images need no setup.
