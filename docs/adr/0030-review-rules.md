# 0030. No required approval while the owner is the only writer; a ready rule makes reviews mandatory for everyone

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

[0007](./0007-git-workflow.md) copied the `alperb/tercuman` rulesets. "branches: protect all" required 1 approving review, code-owner review and approval of the last push.

Every PR is opened under the maintainer's own GitHub account, the same identity the coding agent uses, and GitHub never lets an author approve their own PR. The requirement could therefore never be met: every merge needed the admin-bypass checkbox. The maintainer is the only collaborator with write access (no other collaborators, invitations or deploy keys), so nobody else can merge in any case.

## Decision

The repository has five rulesets:

| Ruleset | Enforcement | Purpose |
|---|---|---|
| **branches: protect all** | **disabled** (kept unchanged) | The original 0007 rule, kept as a record. Re-enabling it would *not* make reviews mandatory for the maintainer, because the admin role can bypass it. |
| **branches: protect all (no required review)** | active | Same as the original, except the review requirements are off. Changes go through a PR, squash merge only, review threads must be resolved, commits must be signed, no deletion and no force-push, on every branch. The admin role can bypass (needed for direct pushes to feature branches). |
| **main: require tests** | active | The `test` check must pass before merging to `main`, with no bypass ([0018](./0018-ci-required-tests.md)). This is now the hard gate. |
| **main: require review (everyone)** | **disabled** | When turned on: 1 approving review, code-owner review, last-push approval, stale approvals dismissed, threads resolved, on `main`, with **no bypass at all**, for the maintainer too. It targets only `main`, so turning it on never blocks ordinary pushes to feature branches. |
| **tags: protect all** | active | Unchanged from 0007. |

**Turning reviews on for everyone later** is one switch: set *main: require review (everyone)* to active. Before doing that, PRs must come from an identity other than the reviewer's (a GitHub App or machine account for the coding agent). Otherwise no PR can ever be approved and `main` is frozen.

This amends [0007](./0007-git-workflow.md).

## Alternatives considered

- **Keep requiring an approval and tick the bypass on every merge.** The requirement could never be satisfied, so it was pure ceremony.
- **Edit the original rule's review settings in place.** The maintainer asked to keep it unchanged and only disable it.
- **Re-enable the original rule as the "mandatory" switch.** Its admin bypass exempts the maintainer, which is the opposite of the goal.

## Consequences

- Until another writer joins, merging needs only green CI, resolved threads and signed commits.
- Adding a collaborator with write access should come with turning on *main: require review (everyone)* and setting up a separate PR identity.
