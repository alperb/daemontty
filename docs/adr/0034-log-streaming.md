# 0034. Live logs over Server-Sent Events

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The dashboard ([0032](./0032-web-dashboard.md)) shows a deploy's log while it runs and tails an app's container logs. Both are one-way streams from `dtyd` to the client. [0019](./0019-fiber-http-server.md) expected WebSockets for logs and the web shell. Only the shell needs two-way traffic.

## Decision

**Transport**

Logs use **Server-Sent Events** (`text/event-stream`):
- one event per line, so SSE data never carries a raw newline;
- a `: keep-alive` comment every 15 s, which stops proxies from closing an idle stream;
- a client that has gone away is detected by the next failed flush, and its stream is closed.

**Deploy log:** `GET /api/apps/{app}/deploys/{id}/log`

- **Who can read it:** the admin, or that app's deploy token, as with the deploy status ([0022](./0022-admin-auth.md)). `dty` can follow its own deploy.
- **Events:** `log` events carry the log so far, then each new line live. A final `done` event carries `{id, status, error}`, read from the database *after* the deploy's result is stored.
- **When the live stream starts:** each deploy's log buffer is registered **before** the deploy API returns, so a client that follows right after a `202` misses nothing. A test checks that the followed log equals the stored log, byte for byte.
- **Slow followers:** a follower that falls 256 chunks behind is disconnected rather than allowed to block the deploy. It can reconnect for a fresh snapshot.

**App logs:** `GET /api/apps/{app}/logs?tail=N&follow=true|false`

- **Who can read it:** **admin only**. App output can contain user data, and deploy tokens are not for reading it.
- **What it streams:** the current container's stdout and stderr, as `stdout` / `stderr` events. Docker's multiplexed stream is split with `stdcopy`.
- `tail` defaults to 200 and is capped at 5000. `follow` defaults to true.
- The Docker log stream is cancelled when the client disconnects.

**WebSocket** remains the transport for the interactive web shell ([0025](./0025-web-shell-default-on.md)).

## Alternatives considered

- **WebSocket for logs too.** Two-way framing and an upgrade handshake for traffic that only flows one way. SSE also reconnects on its own in browsers (`EventSource`) and passes through Caddy with no special handling.
- **Polling the deploy endpoint.** Laggy, and wasteful for long deploys.
- **Storing container logs in daemontty.** Searchable history is a separate decision, raised by the dashboard design. For now, logs are streamed from Docker, which keeps 3 × 10 MB per container ([0011](./0011-docker-client.md)).

## Consequences

- Very long app-log streams are bounded by the server's write timeout (deploy timeout + 1 min). Browsers reconnect automatically, and other clients must reconnect themselves.
- The deploy log is still stored in full when the deploy finishes; the stream is a live view of the same data.
