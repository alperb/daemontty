# 0026. Health-check gate before the traffic switch

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

[0012](./0012-deploy-pipeline.md) shipped Milestone 1 with a stand-in gate: the new container had to stay running for 2 s with its port published. An app that is up but broken (bad config, failing database connection, a 500 on every request) passed that gate and took traffic. The brief requires an HTTP health check before the switch, with the old version continuing to serve on failure.

## Decision

- Package **`internal/health`** probes one target per call:
  - With a `health_path`: `GET http://127.0.0.1:<host port><health_path>`.
    - The `Host` header is the app's domain, so apps that route by virtual host answer.
    - The User-Agent is `dtyd-health`.
    - 2xx and 3xx count as healthy. Redirects are **not followed**: a redirect already proves the app is up, and following it could probe something outside the container.
  - Without a `health_path`: a **TCP connect** to the published port. That proves the app is listening, which is stronger than "the process is alive".
  - Each probe has a 5 s timeout.
- The deployer polls until the container is healthy:
  - It needs **3 passing probes in a row**, so an app that answers once and then crashes never gets traffic.
  - It checks the container's state on every round. Exited or restarted means the deploy fails immediately ("exited during startup").
  - It gives up after `--duration-health-timeout` (default **60 s**), polling every `--duration-health-interval` (default **1 s**). The health timeout must be shorter than the deploy timeout.
  - The deploy log records which check is used, each *distinct* failure once, and the passing result (`healthy: GET /health -> 200`).
- On failure the new container is removed and traffic never moves. This is the existing "old version keeps serving" path of [0012](./0012-deploy-pipeline.md). With a gate in front of the switch, "automatic rollback" means *never switching*, so there is nothing to roll back.

This amends [0012](./0012-deploy-pipeline.md): the startup grace step is replaced by this gate.

## Alternatives considered

- **Probe through Caddy after the switch, then roll back.** Users would see the broken version until the rollback finished. Probing the container directly before the switch avoids exposing it at all.
- **Docker's `HEALTHCHECK`.** It depends on the image author defining one, needs tooling (curl/wget) inside the image, and its status lags behind its interval. Probing from dtyd works for every image.
- **Per-app health timeout.** Slow-starting apps (JVM) may need more than 60 s. The daemon-wide setting is enough for v0.1; a per-app override can be added as an app field later without breaking anything.

## Consequences

- A deploy now takes at least about 3 × the health interval (about 3 s by default) after the container starts.
- Apps with no `health_path` still get a meaningful check (listening on the port), but an app that listens yet returns errors needs a `health_path` to be caught.
