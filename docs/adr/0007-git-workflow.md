# 0007. Git workflow: feature/ branches, owner-only merges, no AI co-author trailers

- **Status:** Accepted (amended by 0030)
- **Date:** 2026-12-27

## Context

The project has one maintainer, who is the only person allowed to merge. Much of the code is drafted with an AI coding assistant. The maintainer wants a predictable branch namespace, clean authorship in history, and the same protections already used on `alperb/tercuman`.

## Decision

- **Branch names** must match `feature/<feature_name>`, for example `feature/m1_foundation`.
- **Commits never carry an AI `Co-Authored-By` trailer** (for example `Co-Authored-By: Claude …`). Authorship in history is the maintainer's.
- **Repository rulesets** are copied from `alperb/tercuman`:
  - *branches: protect all* (all branches): no deletion, no force-push, changes go through a PR, 1 approving review, code-owner review, approval of the last push, all threads resolved, squash merge only, **signed commits required**.
  - *tags: protect all*: tags cannot be created, updated or deleted.
  - Bypass: the repository admin role only.
- **`.github/CODEOWNERS`** assigns every path to `@alperb`, so the code-owner rule means "the owner reviews everything".

## Alternatives considered

- **Classic branch protection on `main` only.** Rulesets cover every branch and tags in one place, and they match the maintainer's other project.
- **Keeping AI co-author trailers for transparency.** Declined by the maintainer. Use of AI tooling can be stated in the README instead if wanted.

## Consequences

- Contributors (and agents) must rename branches before pushing, and must sign commits.
- Tagging a release (`v0.1.0`) requires the admin bypass.
