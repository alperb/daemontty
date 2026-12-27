# 0014. Comments only carry context the code cannot

- **Status:** Accepted
- **Date:** 2026-12-27

## Context

Comments that restate the code (`// Wait blocks until done`, `// Route sends traffic to Upstream`) add reading cost, drift out of date, and bury the few comments that matter. AI-drafted code produces them by default. The maintainer reviews every line and treats them as defects.

## Decision

A comment exists for one reason only: **a reader (human or agent) needs context that the code itself cannot give.** For example:

- **Why** something is done a non-obvious way: "switch traffic before committing, so a rejected Caddy config leaves the DB untouched".
- **A contract the signature can't express:** "returns ErrNotFound if…", "an empty host falls back to DOCKER_HOST".
- **A hazard:** "append only; never edit an entry".
- **A pointer to the ADR** that explains a package's design.

Everything else is deleted. That includes doc comments that only repeat the identifier's name, section-divider banners, and comments narrating the next line. Go's convention of a doc comment on every exported identifier does **not** override this. An exported name without a comment is fine when the name and signature say it all.

Tests follow the same rule. A comment that explains a simulated scenario stays. A comment that restates the assertion goes.

## Alternatives considered

- **Go convention: doc comment on every exported identifier.** It mostly produces restatements in an `internal/` codebase with no external API consumers.
- **No comments at all.** Loses the "why", which is the one thing the code can't carry.

## Consequences

- Reviewers reject restating comments like any other defect.
- `golint`-style "exported X should have comment" warnings are intentionally ignored.
