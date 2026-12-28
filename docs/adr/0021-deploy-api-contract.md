# 0021. Deploy API contract: synchronous by default, the status code tells CI the outcome

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The deploy endpoint is what every pipeline calls. Its shape is the hardest thing in the project to change later. CI needs one thing above all: **a non-zero exit when the new version did not go live**. `curl -f` gives that for free if the HTTP status carries the outcome.

## Decision

`POST /api/apps/{name}/deploy` with `Authorization: Bearer dty_…` and the body `{"image": "...", "env": {"KEY": "VALUE"}}`. The `env` field is optional. It holds per-deploy overrides that are not saved to the app's env.

| Outcome | Status | Body |
|---|---|---|
| Deploy went live | **200** | `{"deploy": {..., "status": "succeeded", "log": "..."}}` |
| Deploy failed; previous version still serving | **422** | `{"deploy": {..., "status": "failed", "log": "..."}, "error": "..."}` |
| Queued (`?wait=false`) | **202** | `{"deploy": {...}, "status_url": "/api/apps/{name}/deploys/{id}"}` |
| Bad image reference or env, unknown JSON field | **400** | `{"error": "..."}` |
| Body not `application/json` | **415** | `{"error": "..."}` |
| Missing, invalid or revoked token, token for another app, or unknown app | **401** | always the same message |

Further rules:

- **The request waits by default**, until the deploy reaches a terminal state, up to the deploy timeout. It is serialised with other deploys of the same app.
- The deploy keeps running if the client disconnects ([0012](./0012-deploy-pipeline.md)).
- A deploy token can also `GET /api/apps/{name}/deploys/{id}` for its own app, so `?wait=false` callers can poll.
- Images are returned normalised (`nginx` → `docker.io/library/nginx:latest`).

## Alternatives considered

- **Always async (202 + poll).** CI would need a polling loop instead of a one-line `curl -f`.
- **500 for failed deploys.** A failed deploy is an outcome, not a server error. 422 also lets `dty` tell "your deploy failed" (exit 1) apart from "something is broken" (exit 2).

## Consequences

- Long-running HTTP requests. Caddy's `reverse_proxy` has no response timeout by default, and `dtyd`'s write timeout is set above the deploy timeout ([0019](./0019-fiber-http-server.md)).
- The maintainer confirmed the status codes and `wait` defaulting to true. Treat this contract as frozen: changes need a new ADR and a versioned path. Rollback (Milestone 2) returns the same status codes.
