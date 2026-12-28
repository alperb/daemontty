# 0012. Deploy pipeline: start new, switch, then retire old

- **Status:** Accepted (amended by 0026, 0028, 0031)
- **Date:** 2026-12-27

## Context

A deploy must never leave an app worse off than before. CI pipelines can fire overlapping deploys for the same app, and a CI runner may be cancelled mid-request. Milestone 1 needs a working deploy. Milestone 2 adds HTTP health checks and rollback, so the pipeline must leave room for them.

## Decision

A deploy is a row in `deploys` and runs these steps in order:

1. **Queue.** Deploys are serialised per app with a lock. Concurrent deploys wait their turn; they don't fail. Different apps deploy in parallel.
2. **Pull** the image, using the app's registry credentials if set.
3. **Start the new container** next to the old one. Its env is the stored app env merged with the per-deploy overrides (overrides win). Overrides apply to that deploy only and are not written back to the app.
4. **Gate.** The container must stay running with its port published for a startup grace period (M1: 2 s). *Milestone 2 replaces this with the HTTP health check on `health_path`.*
5. **Switch traffic.** Push a Caddy config where the app routes to the new container.
6. **Commit.** Only after Caddy accepts the config, set `apps.current_deploy_id` to the new deploy.
7. **Retire** the old container (stop with 10 s grace, then remove). **Its image is kept** for rollback.

If any step before 6 fails, the new container is removed, the deploy is marked `failed`, and the previous container, which was never touched, keeps serving.

Further rules:

- The deploy runs **detached from the HTTP request** with its own timeout (`--deploy-timeout`, default 600 s), so a cancelled CI job cannot leave a half-switched app.
- Deploys left `running` by a daemon restart are marked `failed` (interrupted) at startup.
- The deploy log records progress lines only, never env values.

## Alternatives considered

- **Stop old, then start new.** Simple, but it causes downtime on every deploy and leaves nothing serving if the new image is broken.
- **Commit to the DB first, then switch the proxy.** If Caddy rejects the config, the DB would claim a deploy is live when it isn't. Switching first means a crash between steps 5 and 6 is healed by the reconcile loop ([0010](./0010-caddy-routing.md)), which converges the proxy back to the DB.
- **Reject concurrent deploys with 409.** CI would need retry logic. Queueing matches what users expect: the last push wins.

## Consequences

- During a deploy the host briefly runs two containers per app. Memory headroom is needed.
- Old images accumulate. Image pruning, which keeps the last N deploys, is follow-up work.
- Orphaned containers can remain if the daemon crashes between steps 3 and 7. A startup sweep using the `dty.*` labels is planned for Milestone 2.
