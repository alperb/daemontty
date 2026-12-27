# 0011. Docker Engine API through the official moby client, behind a narrow interface

- **Status:** Accepted
- **Date:** 2026-12-27

## Context

The daemon needs to pull images (optionally with registry credentials), create, start, stop, remove, restart and inspect containers. Later milestones add logs and exec with a hijacked TTY. The brief names the official Go client as the default, and the dependency policy ([0002](./0002-go-single-binary.md)) asks for justification.

## Decision

- Use **`github.com/moby/moby/client`** (v0.6.x, the client's new home after the split from `docker/docker`), plus `github.com/moby/moby/api` for types and `github.com/containerd/errdefs` for error classification.
- Wrap it in `internal/runtime.Runtime`. This is a six-method interface (`Pull`, `Run`, `Inspect`, `Remove`, `Restart`, plus later `Logs`/`Exec`) and is the only thing the deployer sees. The deploy state machine is tested against an in-memory fake. The Docker implementation has a separate integration test (`go test -tags integration ./internal/runtime`) that runs against a real daemon.
- Container conventions:
  - Name: `dty-<app>-<deploy id>`.
  - Labels: `dty.managed`, `dty.app`, `dty.deploy`.
  - Restart policy: `unless-stopped`.
  - Logging: `json-file`, 10 MB × 3 rotation, so a chatty app can't fill the disk.
- Pull progress is reduced to per-layer status transitions for the deploy log. Byte-level progress bars are dropped.

## Alternatives considered

- **Hand-rolled HTTP client over the unix socket.** It would have no dependency tree (the moby client pulls in OpenTelemetry). But exec/attach stream hijacking, the multiplexed log stream format and API version negotiation are exactly the parts worth not rewriting.
- **Shelling out to the `docker` CLI.** Ruled out by [0006](./0006-input-validation.md).
- **Podman / containerd directly.** Docker is what the target audience already runs.

## Consequences

- The dependency tree grows by OpenTelemetry and a few small modules. The binary size cost is acceptable.
- Swapping in another runtime later means implementing the interface, not touching the deployer.
