# 0018. CI runs the full test suite and gates every merge to main

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

Until now, tests only ran on the developer's machine. The maintainer asked for tests to run on every pull request, and for merging to be impossible unless they pass.

## Decision

- **`.github/workflows/test.yml`** runs on every pull request and on every push to `main`. One job, named **`test`**, does the following:
  1. Fails if any file is not `gofmt`-formatted.
  2. Runs `go vet` (including files behind the `integration` build tag).
  3. Runs `go test -race -tags integration ./...`. GitHub's Ubuntu runners have Docker, so the real-engine integration tests run too.
  4. Builds everything with `CGO_ENABLED=0`, so a cgo dependency can't sneak in (see [0002](./0002-go-single-binary.md)).
- Actions are **pinned to commit SHAs** (with the version as a trailing comment), and the workflow token is read-only. A retagged or compromised action release can't change what runs.
- A repository ruleset, **"main: require tests"**, targets only the default branch and requires the `test` status check to pass before anything is merged. The branch must also be up to date with `main` (strict).

## Alternatives considered

- **Adding the required check to the existing "branches: protect all" ruleset.** That ruleset covers every branch. A required status check there would also block plain pushes to feature branches, because a commit's checks only run *after* it is pushed. Scoping the check to `main` gates merges without breaking pushes.
- **Separate unit and integration jobs.** Clearer reporting, but two checks to keep in sync with the ruleset. One job is enough at this size.

## Consequences

- The required check name `test` is load-bearing. Renaming the job means updating the ruleset in the same change.
- The admin bypass on rulesets still exists. Using it to merge with red CI is a deliberate act, not an accident.
