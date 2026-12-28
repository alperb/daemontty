# 0029. The product name is written "daemontty", in lowercase

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

Early documents, ADRs, help text and an error message spelled the product "DaemonTTY". The maintainer decided the name is always written **daemontty**, all lowercase.

## Decision

- The product name is **`daemontty`**: in prose, help text, error messages, PR and issue titles, and the GitHub project.
- It is never written "DaemonTTY", including at the start of a sentence.
- The short form in machine identifiers stays **`dty`** ([0009](./0009-dty-short-name.md)), and the binaries stay `dtyd` and `dty` ([0020](./0020-two-binaries.md)).
- All existing occurrences were replaced in one sweep, **including inside accepted ADRs**. This is a deliberate, one-time exception to "accepted records are not rewritten" ([0001](./0001-record-decisions.md)): the change is spelling only, and no decision text changed.

This amends [0009](./0009-dty-short-name.md), whose "full name" line now reads `daemontty`.

## Alternatives considered

- **Keep "DaemonTTY" in old ADRs and only change new text.** The repo would show two spellings of the name, which is the confusion this decision removes.

## Consequences

- Help text now reads "the daemontty server" / "the daemontty client".
- Contributors (and agents) must not reintroduce the capitalised spelling.
