# 0028. Rollback restores the exact image and env of an earlier deploy

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The brief requires manual rollback to a previous image, available to the admin and to the app's deploy token. Two things make a naive rollback ("redeploy the previous tag") wrong:

- **Tags move.** `app:latest` or a re-pushed `app:abc123` may point to a different image by the time you roll back. Redeploying the tag can silently bring back the wrong code.
- **Env changes.** If a variable was renamed after the deploy being restored (`DB_URL` → `DATABASE_URL`), rerunning the old image with today's env breaks it. Servera keeps an encrypted snapshot of each deploy's settings for exactly this reason (their ADR 0018). Our competitive review flagged this as the top gap.

## Decision

**Every deploy records what actually ran.** Migration `0002` adds three columns to `deploys`:

- `image_id`: Docker's content-addressed image ID, read after the pull. **Containers are always started by this ID, never by tag**, so the record is exactly what ran.
- `env_snapshot`: the merged env the container got (the app's env plus that deploy's overrides). It is encrypted like other secrets ([0004](./0004-secrets-at-rest.md)), with its own AAD slot (`deploy-snapshot:<app_id>`), and is never returned by the API.
- `rollback_of`: for a rollback, the deploy it restored.

**Rollback** is `POST /api/apps/{app}/rollback`, with the optional body `{"deploy_id": N}`, plus `dty rollback [--to N]`.

- **Without `deploy_id`**, the target is the last deploy that went live before the current one. Rolling back twice therefore undoes the first rollback.
- **With `deploy_id`**, the target must have gone live and must not be the current deploy.
- **Refusals:**
  - Nothing to roll back to, a target that never went live, or the target is already live: **409**.
  - Unknown deploy: **404**.
- **Auth:** the app's deploy token or the admin ([0022](./0022-admin-auth.md)). A token for another app gets the usual uniform 401.
- **Pipeline:** a rollback is a new deploy record that goes through the same pipeline as a normal deploy: queue, health-check gate ([0026](./0026-health-check-gate.md)), switch, retire. It returns the same codes ([0021](./0021-deploy-api-contract.md)): 200 live, 422 failed with the old version still serving, 202 with `?wait=false`.
- **Image:**
  - It uses the target's `image_id` if that image is still on the host. **No registry access, no credentials needed.**
  - If the image is gone, it pulls the tag again, and **refuses if the tag now resolves to a different ID**.
- **Env:**
  - It restores the target's `env_snapshot` exactly.
  - It does **not** rewrite the app's stored env vars, so the next normal deploy uses the current settings again.
  - Deploys from before migration `0002` have no snapshot. For those, a rollback falls back to the current env and logs a warning.

## Alternatives considered

- **Redeploy by tag.** It is the simplest, and wrong whenever tags move. That is common with `latest` and re-pushed CI tags.
- **Image ID only, with today's env.** It breaks on renamed or removed variables, which is exactly when people reach for rollback.
- **Rewrite the app's stored env on rollback.** It would surprise the admin: the next deploy would quietly undo their config change.

## Consequences

- Image pruning (M2.3) must keep the images of recent successful deploys, or rollbacks fall back to re-pulling, and re-pulling only works while the tag is unchanged.
- Snapshots duplicate env values per deploy. They are small, encrypted, and deleted with the app.
- This amends [0012](./0012-deploy-pipeline.md): containers start by image ID, and "image kept for rollback" is now backed by the recorded ID.
