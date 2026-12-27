# DaemonTTY

**Your pipeline builds the image; DaemonTTY deploys it to your VPS and gives you a live tty for logs, shell, and rollback.**

DaemonTTY is a self-hosted, terminal-first deploy target for CI. It is not a PaaS dashboard: there is no building from source, no managed databases and no templates. Your CI builds and pushes an image, then makes one call. DaemonTTY then does the following:

1. Pulls the image.
2. Starts the new container next to the old one.
3. Switches traffic to it through Caddy, with automatic TLS.
4. Retires the old container, keeping its image for rollback.

If anything fails, the old version keeps serving.

> **Status: Milestone 1** (skeleton that deploys). Working today:
> - Admin API.
> - Per-app deploy tokens.
> - Zero-downtime image deploys with Caddy TLS.
> - The `dty` CI client.
>
> Coming next:
> - HTTP health checks with automatic rollback (M2).
> - The browser tty for logs and shell (M3).
> - A one-command installer and releases (M4).

Two binaries:

| Binary | Runs on | Does |
|---|---|---|
| `dtyd` | your VPS | daemon: API, deploys, Docker, Caddy |
| `dty` | CI runners, laptops | `dty deploy`: triggers a deploy and prints its log |

## Install (manual until the M4 installer)

Requirements: a Linux VPS with **Docker** and **Caddy**, ports 80/443 open, and DNS for your admin domain (e.g. `deploy.example.com`) and app domains pointing at the box.

```sh
# 1. Build both binaries (Go 1.26+) and copy dtyd to the server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dtyd ./cmd/dtyd
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dty  ./cmd/dty
sudo install -m 0755 dtyd /usr/local/bin/dtyd

# 2. Let DaemonTTY own Caddy's config: start Caddy from its last loaded config
#    instead of the default Caddyfile.
sudo systemctl edit caddy     # add the two ExecStart lines below
#   [Service]
#   ExecStart=
#   ExecStart=/usr/bin/caddy run --environ --resume
sudo systemctl restart caddy

# 3. Configure and set the admin password (there is no web setup page)
sudo mkdir -p /etc/daemontty
sudo cp daemontty.env.example /etc/daemontty/daemontty.env   # edit DTY_DOMAIN_ADMIN
sudo sh -c 'set -a; . /etc/daemontty/daemontty.env; dtyd set-password'
```

`/etc/systemd/system/dtyd.service`:

```ini
[Unit]
Description=DaemonTTY daemon
After=docker.service caddy.service
Requires=docker.service

[Service]
EnvironmentFile=/etc/daemontty/daemontty.env
ExecStart=/usr/local/bin/dtyd serve
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload && sudo systemctl enable --now dtyd
```

`https://deploy.example.com/healthz` should now answer `ok` over TLS.

## Your first app

Until the web tty lands, use the JSON API. Log in once and keep the session cookie:

```sh
D=https://deploy.example.com
curl -fsS -c jar -X POST $D/api/login -H 'Content-Type: application/json' -d '{"password":"…"}'

# Create the app: name, domain, container port, optional health path
curl -fsS -b jar -X POST $D/api/apps -H 'Content-Type: application/json' \
  -d '{"name":"my-app","domain":"my-app.example.com","port":8080,"health_path":"/healthz"}'

# Env vars (encrypted at rest; applied from the next deploy)
curl -fsS -b jar -X PUT $D/api/apps/my-app/env -H 'Content-Type: application/json' \
  -d '{"env":{"DATABASE_URL":"postgres://…"}}'

# Private registry? Store read-only pull credentials once (e.g. a GitLab deploy token with read_registry)
curl -fsS -b jar -X PUT $D/api/apps/my-app/registry -H 'Content-Type: application/json' \
  -d '{"username":"gitlab+deploy-token-1","password":"…"}'

# Create a deploy token. The secret is shown once: save it as DTY_TOKEN in your CI variables (masked).
curl -fsS -b jar -X POST $D/api/apps/my-app/tokens -H 'Content-Type: application/json' -d '{"name":"gitlab"}'
```

## Deploy from CI

### GitLab CI

```yaml
deploy:
  stage: deploy
  image: curlimages/curl:latest
  script:
    - >
      curl -fsS -X POST https://deploy.example.com/api/apps/my-app/deploy
      -H "Authorization: Bearer $DTY_TOKEN"
      -H "Content-Type: application/json"
      -d "{\"image\":\"$CI_REGISTRY_IMAGE:$CI_COMMIT_SHORT_SHA\"}"
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
```

`curl -f` fails the job when the deploy did not go live (HTTP 422, with the previous version still serving). The response body includes the deploy log.

With the `dty` client instead (prints the log, exit `0` deployed / `1` deploy failed / `2` usage or connection error):

```yaml
deploy:
  stage: deploy
  variables:
    DTY_SERVER: https://deploy.example.com
    DTY_APP: my-app
  script:
    - dty deploy --image "$CI_REGISTRY_IMAGE:$CI_COMMIT_SHORT_SHA"
```

`dty` reads the token **only** from `DTY_TOKEN`, so it never appears in job logs, and it refuses non-HTTPS servers.

### GitHub Actions

```yaml
deploy:
  runs-on: ubuntu-latest
  needs: build
  steps:
    - name: Deploy
      run: |
        curl -fsS -X POST https://deploy.example.com/api/apps/my-app/deploy \
          -H "Authorization: Bearer ${{ secrets.DTY_TOKEN }}" \
          -H "Content-Type: application/json" \
          -d "{\"image\":\"ghcr.io/${{ github.repository }}:${{ github.sha }}\"}"
```

## API

| Method & path | Auth | |
|---|---|---|
| `POST /api/apps/{app}/deploy` | deploy token of `{app}` or admin | body `{"image", "env"?}`. Waits by default; `?wait=false` returns 202. 200 = live, 422 = failed and the old version still serves |
| `GET /api/apps/{app}/deploys/{id}` | deploy token of `{app}` or admin | one deploy, including its log |
| `POST /api/login`, `POST /api/logout` | none / session | |
| `GET/POST /api/apps`, `GET/PATCH/DELETE /api/apps/{app}` | admin | `PATCH` takes `domain`, `port`, `health_path` |
| `GET/PUT /api/apps/{app}/env` | admin | `PUT` replaces the whole set |
| `PUT/DELETE /api/apps/{app}/registry` | admin | pull credentials |
| `GET/POST /api/apps/{app}/tokens`, `DELETE …/tokens/{id}` | admin | create returns the secret once; delete revokes |
| `GET /api/apps/{app}/deploys` | admin | last 50 deploys |
| `POST /api/apps/{app}/restart` | admin | |

The full deploy contract is in [ADR 0021](docs/adr/0021-deploy-api-contract.md).

## Configuration

Every setting is a `dtyd serve` flag with a `DTY_*` environment fallback. See [`daemontty.env.example`](daemontty.env.example) and `dtyd serve -h`.

| Env var | Default | |
|---|---|---|
| `DTY_DOMAIN_ADMIN` | (required) | public domain of the admin UI and API |
| `DTY_PATH_DATA_DIR` | `/var/lib/daemontty` | database and encryption key |
| `DTY_HOST_LISTEN` | `127.0.0.1:8080` | where dtyd binds; keep it on loopback |
| `DTY_HOST_CADDY_LISTEN` | `:443` | Caddy's HTTPS listener |
| `DTY_URL_CADDY_ADMIN` | `http://127.0.0.1:2019` | Caddy admin API |
| `DTY_EMAIL_ACME` | (empty) | Let's Encrypt account email (recommended) |
| `DTY_PATH_DOCKER_SOCKET` | `/var/run/docker.sock` | |
| `DTY_DURATION_DEPLOY_TIMEOUT` | `10m` | maximum duration of one deploy |

## Security model

- **dtyd is effectively root on the box.** It controls the Docker socket, and anything that can start containers can mount the host. Treat the admin password like root's.
- **dtyd owns Caddy's entire config.** Any other sites configured in Caddy on the same host are overwritten.
- **No web setup page.** The admin password is set on the server with `dtyd set-password`, and `dtyd` refuses to start without one. Changing it logs out every session.
- **The admin UI is only reachable over TLS.** `dtyd` listens on loopback, and Caddy terminates TLS for the admin domain. Sessions use `Secure`, `HttpOnly`, `SameSite=Strict` cookies, with an `Origin` check and a JSON-only body rule against CSRF. Logins are rate-limited per IP and globally.
- **Deploy tokens are scoped to one app.** A token can deploy its own app and read that app's deploy status. Nothing else: no other apps, no env, no tokens, no restart, no shell. Every failure returns the same 401, so a leaked token can't be used to discover app names. Tokens are stored as SHA-256 hashes, shown once, and revocable.
- **Secrets at rest.** Env vars and registry passwords are encrypted with AES-256-GCM, using a key in `/var/lib/daemontty/secret.key` (mode 0600). This protects a leaked database file, not a compromised host. Back up `daemontty.db` *and* `secret.key`.
- **No shell, ever.** Docker and Caddy are driven through their APIs. Image references are validated with the Docker engine's own grammar before use.
- **Apps are only reachable through Caddy.** Containers publish their port on `127.0.0.1` only.

Every design decision, with its reasoning, is recorded in [`docs/adr/`](docs/adr/README.md).

## Development

```sh
go test -race ./...
DTY_PATH_DOCKER_SOCKET=/var/run/docker.sock go test -tags integration ./internal/runtime   # needs Docker
```

CI runs gofmt, vet, and the race and integration tests on every PR. Merging to `main` requires the `test` check to pass ([ADR 0018](docs/adr/0018-ci-required-tests.md)).

## License

GPL-3.0. See [LICENSE](LICENSE).
