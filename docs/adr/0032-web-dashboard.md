# 0032. The web UI is a full admin dashboard, not a browser terminal

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The original brief made a browser terminal (xterm.js, terminal-style commands) the product's interface. It explicitly warned against becoming "another dashboard". After seeing the plan for Milestone 3, the maintainer decided otherwise: daemontty gets **a real dashboard with many settings and thorough auditing**.

## Decision

- The web UI served by `dtyd` is a **graphical admin dashboard**. Its screens:
  - overview;
  - app detail;
  - deploy detail with live logs;
  - per-app settings and system settings;
  - audit log;
  - app logs;
  - web shell;
  - login.
- The **web shell stays** ([0025](./0025-web-shell-default-on.md)): on by default, admin-only, audited. It lives as one screen of the dashboard.
- **Backend work that any UI needs goes first.** That covers the audit log ([0033](./0033-audit-log.md)), live log streaming and the shell backend. These are designed as JSON / streaming APIs, so they don't depend on the visual design.
- **The visual design** is a design artifact for the maintainer to review before any UI is built.
- **The UI technology** (framework or not, build step or not, embedding) is a separate decision. It will be proposed after the design review, because a settings-heavy dashboard may justify more than the plain embedded page the brief assumed.

This amends [0002](./0002-go-single-binary.md), whose "web tty UI" becomes the web dashboard. It is still embedded in the single binary.

## Alternatives considered

- **Browser terminal (the original plan).** It matched the product's name and its "not a dashboard" positioning. Rejected by the maintainer in favour of discoverable settings and audit views.
- **Terminal and dashboard side by side.** Two UIs to build and keep consistent, for a solo project.

## Consequences

- daemontty now competes more directly with dashboard-first tools (Coolify, Dokploy, Servera). Its differences are the CI-first deploy contract, a small footprint and least-privilege tokens, so the dashboard should make those visible rather than chase feature parity.
- Milestone 3's issues are reworked: log streaming and the shell backend stay; "browser tty UI" becomes the dashboard UI, after the design review.
- More UI surface means more code to review. Stacked PRs under 3000 lines ([0008](./0008-pr-size-limit.md)) still apply.
