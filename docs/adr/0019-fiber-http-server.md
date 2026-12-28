# 0019. Fiber v3 for the HTTP server

- **Status:** Accepted (amended by 0034)
- **Date:** 2026-12-28

## Context

`dtyd` serves a JSON API (admin and deploy), the embedded web UI, and from Milestone 3 WebSockets for log streaming and the web shell. The maintainer decided the server should be written with Fiber.

## Decision

- Use **`github.com/gofiber/fiber/v3`**, which is built on fasthttp, for every HTTP route in `dtyd`. WebSockets in Milestone 3 will use `github.com/gofiber/contrib/v3/websocket`.
- **`Immutable: true`.** fasthttp reuses request buffers after a handler returns. Deploy handlers pass request values to goroutines that outlive the request, so values must be copied.
- Limits: a 1 MiB body limit and a 30 s read timeout. The **write timeout is the deploy timeout plus a margin**, because deploy requests block until the deploy finishes.
- Errors are always JSON `{"error": "..."}`, produced by a central error handler. Unknown `/api/*` routes return a JSON 404 rather than falling through to the static UI.
- Security headers on every response: `nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, a restrictive CSP, and `Cache-Control: no-store`.
- Tests drive the real Fiber app through `app.Test` with no network involved.

## Alternatives considered

- **`net/http` with the Go 1.22 routing patterns.** It would be stdlib-only, which is the default under [0002](./0002-go-single-binary.md), but the maintainer chose Fiber.
- **chi / echo.** These are `net/http`-compatible, but they were not the maintainer's choice.

## Consequences

- fasthttp is not `net/http`, so `net/http` middleware and `httptest.Server` don't apply. Tests use `app.Test` instead.
- There is no HTTP/2 on the daemon itself. That doesn't matter: Caddy terminates TLS and HTTP/2 in front of it.
- Request contexts don't cancel when a client disconnects. Deploys are detached from the request on purpose anyway ([0012](./0012-deploy-pipeline.md)).
