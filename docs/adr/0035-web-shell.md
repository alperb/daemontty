# 0035. Web shell over WebSocket: origin-checked, admin-only, metadata audited

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

[0025](./0025-web-shell-default-on.md) decided the web shell is on by default, admin-only and audited, and that turning it off removes its routes. This record covers how it is built, as the backend the dashboard's shell screen ([0032](./0032-web-dashboard.md)) uses.

## Decision

**Route:** `GET /api/apps/{app}/shell?shell=sh|bash&cols=&rows=`, upgraded to a WebSocket (`gofiber/contrib/v3/websocket`).

**Who can open it**

- **Admin session only.** A deploy token gets 401 ([0022](./0022-admin-auth.md)).
- **Origin allow-list:** exactly `https://<domain-admin>`, and connections without an `Origin` are refused. Browsers attach cookies to cross-site WebSocket upgrades, and `SameSite=Strict` is the only other barrier. Without this check, any website could open a shell in the admin's browser ("cross-site WebSocket hijacking").
- The app must have a live container (409 otherwise). A plain GET without an upgrade gets 426.
- **Off switch:** `--enable-web-shell=false` / `DTY_ENABLE_WEB_SHELL=false` (default `true`) does not register the route at all. This adds the setting kind **`Enable`** to [0016](./0016-config-naming.md).

**Session**

- Docker exec with a TTY in the app's **current** container, running `/bin/sh` (or `/bin/bash`). Only these two commands are allowed; nothing from the client is passed as a command.
- **Framing:**
  - binary frames carry terminal bytes in both directions;
  - text frames carry JSON control messages: from the client `{"type":"resize","cols","rows"}` (capped at 1000×500), and from the server `{"type":"exit","code"}` or `{"type":"error","message"}`.
- A session idle for **30 minutes** is closed (a constant for now; the dashboard design lists it as a setting).

**Audit**

- `shell.open` (ok, or failed with a reason) and `shell.close` (duration in seconds and exit code), recorded through the audit log ([0033](./0033-audit-log.md)) with the admin's actor and client IP.
- **Keystrokes and output are never recorded**, as [0025](./0025-web-shell-default-on.md) specified. A test checks that typed text does not reach the audit log.

## Alternatives considered

- **Recording full transcripts.** Raised in the dashboard design questions. Transcripts would contain any secret the admin prints (for example by running `env`), so the audit log would become a secret store. Metadata only, until the maintainer decides otherwise.
- **SSE plus POST for input.** Two channels to correlate for an interactive terminal. WebSocket is the right fit for two-way traffic ([0034](./0034-log-streaming.md)).
- **Any command from the client.** It turns the shell endpoint into a remote-command API with no added value over a shell.

## Consequences

- Images without `/bin/sh` (scratch or distroless) cannot be shelled into. The dashboard should show the error message instead of a blank terminal.
- Turning the shell off is a restart-time setting. The dashboard's system settings can only show it until settings become editable at runtime.
