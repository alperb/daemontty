# 0008. Pull requests stay under 3000 changed lines; larger work is stacked

- **Status:** Accepted
- **Date:** 2026-12-27

## Context

Every change is reviewed by one person in spare time. Large PRs get skimmed, not reviewed, and a milestone such as "skeleton that deploys" easily exceeds what one sitting can review properly.

## Decision

- No pull request may exceed **3000 changed lines** (additions + deletions, as GitHub counts them, including `go.sum` and docs).
- Work that would be larger is split into **stacked PRs**. Each PR is based on the previous PR's branch and is reviewable and buildable on its own. Each PR states its place in the stack ("PR 2/3, based on #N").
- Split by layer or responsibility, with tests in the same PR as the code they test, rather than splitting tests from implementation.

## Alternatives considered

- **No limit, review by commit.** Squash merging ([0007](./0007-git-workflow.md)) collapses commits, so per-commit review leaves no lasting trace.
- **A lower limit (for example 1000 lines).** Too fine for foundational PRs where schema and tests belong together.

## Consequences

- After a lower PR in the stack is squash-merged, the next PR must be rebased onto `main` and retargeted.
- Stacks should be planned before writing code, not carved up afterwards.
