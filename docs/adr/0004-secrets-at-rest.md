# 0004. Secrets at rest: hashed tokens, bcrypt admin password, AES-GCM env vars

- **Status:** Accepted
- **Date:** 2026-12-27

## Context

The brief requires env vars and tokens to be "encrypted/hashed at rest" and tokens to be shown once. The database is a single file that ends up in backups, so a copied `.db` file should not leak app secrets on its own.

Three kinds of secret need different treatment:

| Secret | Need to read back? | Entropy |
|---|---|---|
| Deploy tokens, session tokens | No, only compare | 256 bits (random) |
| Admin password | No, only compare | Human-chosen |
| Env vars, registry passwords | **Yes**, to start containers | Arbitrary |

## Decision

- **Deploy and session tokens** are 32 random bytes, base64url-encoded. Deploy tokens carry a `dtty_` prefix so secret scanners and humans can recognise them. Only `sha256(token)` is stored, and lookup is by hash. A slow KDF adds nothing for 256-bit random values. Hashing also means no timing-sensitive string comparison.
- **The admin password** is hashed with **bcrypt** (cost 12, `golang.org/x/crypto/bcrypt`). It must be 12–72 bytes. Changing it deletes every session.
- **Env vars, per-deploy env overrides and registry passwords** are encrypted with **AES-256-GCM** (standard library). The format is `version || nonce || ciphertext`. Each value is sealed with *additional authenticated data* naming its slot (`env:<app_id>:<KEY>`, `registry:<app_id>`, `deploy-env:<app_id>`). A ciphertext copied into another app's row therefore fails to decrypt instead of silently leaking.
- **The master key** is 32 random bytes in `<data-dir>/secret.key`. It is created on first start with mode `0600` and `O_EXCL`.

## Alternatives considered

- **Argon2id for the password.** It is equally good. bcrypt is more widely recognised and the brief allows both. Both come from `x/crypto`, which is maintained by the Go team. That is the only non-stdlib crypto we take on.
- **Stdlib PBKDF2 (Go 1.24+) for the password.** It avoids `x/crypto`, but bcrypt is the more conventional choice for login passwords.
- **Key derived from the admin password.** The daemon could not start containers after a reboot without someone typing the password in.
- **systemd-creds / TPM / external KMS.** These are better isolation but platform-specific. They could come later as a way to *load* the key file, without changing the format.

## Consequences

- **This protects a leaked database file, not a compromised host.** The key sits on the same disk. Anyone with root on the box can read both, and they already control Docker anyway. The README must say this plainly.
- Backups need `daemontty.db` **and** `secret.key`. Losing the key means re-entering env vars and registry credentials. Tokens and the password are unaffected.
- The leading version byte leaves room for key rotation later.
