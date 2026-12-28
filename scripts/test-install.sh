#!/usr/bin/env bash
# Runs scripts/install.sh inside a throwaway Debian container with systemd,
# Docker and Caddy, then checks the installed system (ADR 0037). Needs Docker
# with privileged containers.
set -euo pipefail

readonly IMAGE="dty-install-test"
readonly NAME_CONTAINER="dty-install-test-$$"
readonly DOMAIN_ADMIN="deploy.example.com"
readonly URL_LOGIN="http://127.0.0.1:8080/api/login"
readonly URL_CADDY_CONFIG="http://127.0.0.1:2019/config/"
readonly COUNT_BOOT_TRIES=30

root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"
cleanup() {
  docker rm -f "$NAME_CONTAINER" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT

fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }
x() { docker exec "$NAME_CONTAINER" "$@"; }

echo "== building dtyd and the test image"
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOARCH)" go build -o "$tmp/dtyd" ./cmd/dtyd)
docker build -q -t "$IMAGE" -f "$root/build/install-test.Dockerfile" "$root/build" >/dev/null

echo "== booting systemd"
docker run -d --name "$NAME_CONTAINER" --privileged --cgroupns=host \
  -v /sys/fs/cgroup:/sys/fs/cgroup:rw "$IMAGE" >/dev/null
for _ in $(seq "$COUNT_BOOT_TRIES"); do
  state="$(x systemctl is-system-running 2>/dev/null || true)"
  [ "$state" = running ] || [ "$state" = degraded ] && break
  sleep 1
done
docker cp "$root/scripts/install.sh" "$NAME_CONTAINER:/root/install.sh"
docker cp "$tmp/dtyd" "$NAME_CONTAINER:/root/dtyd"

echo "== first install"
out="$(x bash /root/install.sh --domain-admin "$DOMAIN_ADMIN" --email-acme ops@example.com --binary /root/dtyd 2>&1)" \
  || { echo "$out"; fail "installer exited non-zero"; }
password="$(printf '%s\n' "$out" | sed -nE 's/.*admin password \(shown once, store it now\): (.+)$/\1/p')"
[ -n "$password" ] || { echo "$out"; fail "no generated password printed"; }

[ "$(x systemctl is-active dtyd caddy docker | sort -u)" = active ] || fail "a service is not active"
x curl -fsS "$URL_CADDY_CONFIG" | grep -q "\"$DOMAIN_ADMIN\"" || fail "Caddy did not accept dtyd's config"
code="$(x curl -s -o /dev/null -w '%{http_code}' -X POST "$URL_LOGIN" -H 'Content-Type: application/json' -d "{\"password\":\"$password\"}")"
[ "$code" = 204 ] || fail "login with the generated password returned $code"
[ "$(x stat -c '%a %U' /var/lib/daemontty/secret.key)" = "600 dtyd" ] || fail "secret.key permissions"
[ "$(x stat -c '%a %U:%G' /etc/daemontty/daemontty.env)" = "640 root:dtyd" ] || fail "env file permissions"
[ "$(x systemctl show dtyd -p User --value)" = dtyd ] || fail "dtyd does not run as its own user"

echo "== re-run (upgrade)"
x bash /root/install.sh --binary /root/dtyd >/dev/null 2>&1 || fail "re-run failed"
x grep -q "DTY_DOMAIN_ADMIN=$DOMAIN_ADMIN" /etc/daemontty/daemontty.env || fail "re-run changed the env file"
[ "$(x systemctl is-active dtyd)" = active ] || fail "dtyd not active after re-run"

echo "== Caddy restart keeps the routes"
x systemctl restart caddy
sleep 2
x curl -fsS "$URL_CADDY_CONFIG" | grep -q "\"$DOMAIN_ADMIN\"" || fail "routes lost after a Caddy restart"

echo "PASS"
