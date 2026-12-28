# 0022. Admin auth: host-side bootstrap, session cookie, scoped deploy tokens

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The brief asks for:

- A single admin.
- No unauthenticated setup page left open after first run.
- TLS for the admin UI from day one.
- Deploy tokens that can only deploy their own app: never shell, never other apps, never admin actions.

`dtyd` controls Docker, so it is effectively root. Its auth is the product's security boundary.

## Decision

**Bootstrap is host-side only.**

- The admin password is set with `dtyd set-password` on the server. It prompts twice on a TTY, or reads one line from stdin for the installer.
- `dtyd serve` refuses to start until a password exists. There is **no web first-run setup page at all**, so there is nothing to race for on a fresh VPS.
- Running `set-password` again rotates the password and logs out every session.

**Admin sessions**

- `POST /api/login` checks the bcrypt hash ([0004](./0004-secrets-at-rest.md)) and sets the cookie `dty_session`: a random token stored hashed, valid 7 days, with `Secure`, `HttpOnly`, `SameSite=Strict` and `Path=/`.
- CSRF protection has three layers:
  - `SameSite=Strict`.
  - Unsafe methods require `Origin`, when present, to be `https://<domain-admin>`.
  - Bodies must be `application/json`, which a cross-site form cannot send.
- Login throttling:
  - Per client IP: 10 failures per 15 minutes, after which even the right password gets 429.
  - Global: 100 failures per 15 minutes, against password spraying from many IPs.
  - The client IP is the last `X-Forwarded-For` entry, and only when the request comes from loopback (Caddy). Caddy replaces any client-supplied value, so the last entry is the real peer.
- `dtyd` binds to `127.0.0.1` by default. Admin traffic only reaches it through Caddy's TLS on the admin domain.

**Deploy tokens**

- Format: `dty_` + 32 random bytes. Only the hash is stored. The token is shown once at creation.
- A token is **accepted on exactly two routes**: `POST /api/apps/{name}/deploy` and `GET /api/apps/{name}/deploys/{id}`, and only when `{name}` is the token's own app.
- Every other route ignores bearer tokens and requires the admin session.
- A token used for another app, an unknown app, a revoked token, or a malformed token all get the **same 401 message**, so a leaked token can't be used to discover app names. Cross-app attempts are logged.
- Tokens are revocable individually, and an app can hold several (for rotation).

## Alternatives considered

- **Web first-run setup page.** Convenient, but the window between install and setup is an open admin takeover on a public IP.
- **Basic auth on every request.** It sends the password constantly and offers no logout or rotation story.
- **Argon2id.** See [0004](./0004-secrets-at-rest.md).

## Consequences

- Locking yourself out means SSHing to the box and running `dtyd set-password`. Whoever has root there already owns everything, so this is the right recovery path.
- The 429 lockout also stops the real admin for up to 15 minutes after many typos. It is per IP, so switching networks gets around it.
- The web shell (Milestone 3) will need its own extra gate (audit log, disable flag). Session auth alone is not enough for it.
