# 0010. Routing: host Caddy owned by the daemon, containers on loopback ports

- **Status:** Accepted
- **Date:** 2026-12-27

## Context

Each app needs `https://<domain>` with automatic TLS, routed to its current container. During a deploy the old and the new container run at the same time, and traffic must move from one to the other atomically. The admin UI and deploy API also need TLS from day one.

## Decision

- **Caddy runs on the host** (installed by `install.sh` as a system package). It is not run in a container.
- **Containers publish their app port on `127.0.0.1` with an ephemeral host port** (`HostPort: "0"`). Docker picks a free port, so old and new containers never collide, and nothing is reachable from outside except through Caddy.
- **DaemonTTY owns Caddy's entire config.** The routing table is computed from the database (each app's current deploy) and live container state (its current host port). It is rendered to Caddy JSON and applied with `POST /load` on Caddy's admin API (`127.0.0.1:2019`). The admin domain is a route like any other, pointing at the daemon's loopback listener.
- One HTTPS server (`apps.http.servers.dty`, listening on `:443`) has one host-matched `reverse_proxy` route per app. Caddy's automatic HTTPS obtains certificates and adds the HTTP→HTTPS redirect. An optional ACME email configures Let's Encrypt, with ZeroSSL as fallback.
- **A reconcile loop** (every 30 s, and at startup) rebuilds the config and compares it with Caddy's running config (`GET /config/`). If they differ, it reloads. This heals the following cases:
  - Caddy restarted with its default Caddyfile.
  - A container restarted (by Docker's `unless-stopped` policy or a host reboot) and got a new ephemeral port.
  - A deploy switched the proxy but crashed before committing to the database.

## Alternatives considered

- **Generated Caddyfile plus `caddy reload`.** This needs a shell-out or file writes plus a reload, and the Caddyfile is harder to generate safely than JSON.
- **Patching individual routes through the admin API (`/config/apps/http/...`).** This is incremental and fragile: a missed patch drifts forever. Wholesale `/load` of a config that is a pure function of the state is idempotent and easy to test.
- **Caddy or Traefik in a container with a shared Docker network** (route by container name, no published ports). It is cleaner network isolation, but it needs another container to manage, and Traefik's label-driven model hides the switch moment we need to control for health-checked deploys.
- **Fixed port allocation per app.** Old and new containers would need two ports anyway, and the allocator would become our bug.

## Consequences

- **Any other Caddy config on the host is overwritten.** DaemonTTY assumes it is the only Caddy user. The README must say this.
- Caddy's admin API is reachable by any local process. That matches the trust model: local root already controls Docker.
- There is a window of up to 30 s after a Caddy restart before routes are restored. The installer should run Caddy with `--resume` so it restarts with the last loaded config.
- The switch is atomic from Caddy's point of view. In-flight requests to the old container finish while it gets 10 s to stop gracefully.
