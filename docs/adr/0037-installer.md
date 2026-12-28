# 0037. One-command installer for Debian and Ubuntu

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The definition of done is that a stranger installs daemontty on a fresh VPS without reading the source. The manual steps were scattered: Docker, Caddy, Caddy's `--resume`, the binary, a system user, the env file, the systemd unit and the admin password. Every one of them is a chance to get something wrong.

## Decision

`scripts/install.sh` installs **or upgrades** daemontty in one command:

```sh
curl -fsSL https://raw.githubusercontent.com/alperb/daemontty/main/scripts/install.sh \
  | sudo bash -s -- --domain-admin deploy.example.com --email-acme you@example.com
```

1. **Supported systems:** Debian and Ubuntu (via `/etc/os-release`), on amd64 or arm64. Anything else fails early.
2. **Docker:** the distribution's `docker.io` package, if Docker is missing. It is signed by the distribution and avoids running a third-party install script.
3. **Caddy:** from **Caddy's official signed apt repository**, if missing.
4. **Caddy for daemontty:** a systemd drop-in makes Caddy start with `--resume` (its last loaded config, which is dtyd's; [0010](./0010-caddy-routing.md)) and **clears `ExecReload`**, since a reload would apply the stock Caddyfile and drop every route.
5. **`dtyd`:** downloaded from the release and **verified against `SHA256SUMS` before installing** ([0036](./0036-releases.md)). `--binary PATH` installs a given binary instead.
6. **A dedicated `dtyd` system user** in the `docker` group:
   - data directory `/var/lib/daemontty` (mode 0700);
   - config `/etc/daemontty/daemontty.env` (0640, `root:dtyd`), written **on the first install only** and never overwritten.
7. **A hardened systemd unit:** it runs as `dtyd`, with `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp` and `NoNewPrivileges`, and can write only to the data directory.
8. **The admin password** is set on the first install. It comes from `DTY_ADMIN_PASSWORD`, an interactive prompt, or, with no terminal, a **generated 24-character password printed once**.
9. **Ports 80 and 443** are opened if `ufw` is active.
10. **Start `dtyd`** and wait for its health check.

Re-running the installer upgrades the binary and unit, and leaves the config, data and password unchanged.

**Tested for real:** `scripts/test-install.sh` boots a throwaway privileged Debian container with systemd and runs the installer inside it, with Docker and Caddy actually installed and running. It then asserts:
- the three services are active;
- **Caddy accepted dtyd's config**;
- the generated password logs in;
- file permissions are tight and `dtyd` runs as its own user;
- an upgrade re-run leaves the config alone;
- the routes survive a Caddy restart.

It runs as the non-required `install` CI job.

## Alternatives considered

- **Docker's convenience script (`get.docker.com`).** It gives a newer Docker, but pipes a second remote script into root.
- **Running `dtyd` as root.** The Docker group already makes `dtyd` root-equivalent, so the gain is limited. A dedicated user plus systemd sandboxing still limits accidental damage to the rest of the filesystem.
- **A web setup page instead of the password step.** Rejected in [0022](./0022-admin-auth.md).

## Consequences

- **The first real run of this test found a bug shipped since Milestone 1.** With an ACME email set, dtyd's Caddy config added a `zerossl` issuer with an `email` field. Caddy v2.11 rejects that field, and with it the whole config, so no domain would have been served. The fix keeps the Let's Encrypt issuer only. The test now guards against regressions.
- Other distributions (RHEL family, Alpine) are not supported until someone needs them.
- The installer trusts the GitHub release and Caddy's apt key. Releases are checksummed but not yet signed ([0036](./0036-releases.md)).
