# 0033. Append-only audit log of every admin and token action

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The dashboard ([0032](./0032-web-dashboard.md)) needs "all kinds of auditing". `dtyd` controls Docker, so it is effectively root on the host, and knowing *who did what, when, from where* is the minimum for trusting it. Until now, only stdout log lines recorded actions, and those vanish with log rotation.

## Decision

- Migration `0003` adds **`audit_events`**:
  - **actor:** `admin`, `token` (with token id and name) or `anonymous`;
  - **client IP:** the trustworthy one, from [0022](./0022-admin-auth.md);
  - **action, outcome:** outcome is `ok`, `denied` or `failed`;
  - **app:** both id and **name**. The name is kept after the app is deleted, and there is no foreign key, so history survives deletes;
  - **target:** for example a deploy id or token id;
  - **detail:** a JSON object.
- **Append-only:** the store has no update or delete query for it.
- **Actions recorded:**
  - `session.login` (ok, or failed with a wrong password), `session.logout`;
  - `app.create`, `app.update` (each changed setting, from and to), `app.delete`, `app.restart`;
  - `env.replace` (the **names** of the keys added, removed and changed);
  - `registry.set` (username only), `registry.clear`;
  - `token.create`, `token.revoke`;
  - `token.rejected` (a valid token used for another app);
  - `deploy.start`, `rollback.start`;
  - later: shell sessions ([0025](./0025-web-shell-default-on.md)).
- **No secret ever enters the log.** That rules out env values, registry passwords and token secrets. A test sends secrets through every route and asserts that none of them appear in the audit output.
- **Bounded by design:** throttled logins and unknown tokens are *not* recorded, so a flood of junk requests cannot fill the disk. Failed logins are recorded, and those are already capped by the login limiter.
- **A failed audit write is logged, not returned:** the action has already happened, and failing the request would not undo it.
- **Reading:** `GET /api/audit` (admin only), filtered by `actor`, `app` and `action`, with cursor paging (`before`, `limit` ≤ 500, `next_before` in the response).

## Alternatives considered

- **Structured stdout logs only.** No retention guarantees, and nothing the dashboard can query.
- **Record every request.** It is noisy and unbounded. Action-level events are what an auditor reads.
- **Fail the request when the audit write fails.** It would turn a full disk into an outage of deploys, while the action itself would already have taken effect.

## Consequences

- The table grows with activity. Retention and pruning settings come with the dashboard's system settings.
- New mutating routes must add an audit call; reviewers check for it.
