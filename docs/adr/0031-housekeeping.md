# 0031. Housekeeping: sweep orphaned containers at startup, prune images daemontty no longer needs

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

[0012](./0012-deploy-pipeline.md) left two follow-ups:

- A crash between starting a new container and retiring the old one can leave a `dty`-labelled container running that no app points to. A failed app delete can do the same.
- Every deploy pulls an image, and nothing ever removes one, so the disk fills up.

At the same time, [0028](./0028-rollback.md) makes rollback registry-free only while the target's image is still on the host.

## Decision

**Orphan sweep**

- At startup, before `dtyd` serves any request, every container labelled `dty.managed=true` that is not some app's current container is stopped and removed.
- It runs only at startup, because a container in the middle of a deploy is not anyone's current container yet. A sweep during normal operation would race deploys.

**Image pruning**

- **When:** after every successful deploy (in the background, tracked so shutdown waits for it) and at startup.
- **What it keeps:**
  - per app, the images of the last **N successful deploys**, where N is `--count-images-kept` / `DTY_COUNT_IMAGES_KEPT` (default **5**, minimum 1). The current deploy is always among them;
  - the images of deploys still running.
- **What it may remove:** only images daemontty itself recorded (`deploys.image_id`). Images it never pulled are never touched.
- **Safety:**
  - Images are removed by ID **without force**, so Docker refuses to remove an image a container still uses, and that image is skipped.
  - A deploy holds an image lock in shared mode from its pull until its container exists. Pruning holds the same lock exclusively. An image therefore can't be removed between a deploy pulling it and starting its container.
- **Rolling back to a pruned deploy** still works if its tag still resolves to the same image ID. It re-pulls and verifies, per [0028](./0028-rollback.md).

The new setting introduces the kind **`Count`** into the naming scheme of [0016](./0016-config-naming.md).

This amends [0012](./0012-deploy-pipeline.md).

## Alternatives considered

- **`docker image prune`.** It removes every dangling image on the host, including other software's, and knows nothing about rollback.
- **Prune by age.** A rarely deployed app would lose its rollback images while a busy one keeps too many. Counting successful deploys per app matches how rollback is used.
- **A periodic orphan sweep.** It would need to coordinate with in-flight deploys for little gain, since orphans only appear after a crash, which is followed by a restart.

## Consequences

- Disk use per app is bounded by roughly N images plus the current one.
- Rolling back further than N successful deploys needs the registry, and the tag must not have moved.
