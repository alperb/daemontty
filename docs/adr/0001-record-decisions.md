# 0001. Record decisions as ADRs

- **Status:** Accepted
- **Date:** 2026-12-27

## Context

DaemonTTY is a solo, weekends-only project. Decisions get made in a burst and then revisited weeks later with no memory of why. The product also lives or dies by what it refuses to build (see the non-goals in the brief), so the reasoning behind "no" matters as much as the reasoning behind "yes".

## Decision

Every decision that is expensive to reverse gets a short record in `docs/adr/`, following the format used by [Servera's ADRs](https://docs.servera.build/adr/README):

- File name `NNNN-kebab-case-title.md`, four-digit sequential number.
- Heading `# NNNN. Title`, then `Status` and `Date` bullets.
- Sections: Context, Decision, Alternatives considered, Consequences.
- Status is one of **Proposed**, **Accepted**, or **Superseded by NNNN**.
- Every record is listed in the table in [`README.md`](./README.md).

Accepted records are not rewritten; a later record supersedes or amends an earlier one. Decisions that are waiting on the owner's call are committed as **Proposed** and flipped to Accepted (or superseded) once decided.

An ADR lands in the same pull request as the code it describes.

## Alternatives considered

- **Decisions in commit messages / PR descriptions only.** Not discoverable once squashed and merged.
- **One big DESIGN.md.** Gets rewritten in place, losing the history of what changed and why.

## Consequences

- Small overhead per decision; the template is deliberately short.
- Reviewers can check a PR against the ADRs it introduces.
