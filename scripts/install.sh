#!/usr/bin/env bash
# Installs or upgrades dtyd on a Debian or Ubuntu server (ADR 0037).
#
#   curl -fsSL https://raw.githubusercontent.com/alperb/daemontty/main/scripts/install.sh \
#     | sudo bash -s -- --domain-admin deploy.example.com --email-acme you@example.com
#
# Re-running it upgrades the binary and keeps the existing config and data.
set -euo pipefail

readonly REPO="alperb/daemontty"
readonly PATH_BINARY="/usr/local/bin/dtyd"
readonly DIR_CONFIG="/etc/daemontty"
readonly PATH_ENV="$DIR_CONFIG/daemontty.env"
readonly DIR_DATA="/var/lib/daemontty"
readonly PATH_DATABASE="$DIR_DATA/daemontty.db"
readonly NAME_USER="dtyd"
readonly NAME_GROUP_DOCKER="docker"
readonly PATH_UNIT="/etc/systemd/system/dtyd.service"
readonly DIR_CADDY_DROPIN="/etc/systemd/system/caddy.service.d"
readonly PATH_CADDY_DROPIN="$DIR_CADDY_DROPIN/daemontty.conf"
readonly URL_CADDY_GPG="https://dl.cloudsmith.io/public/caddy/stable/gpg.key"
readonly URL_CADDY_LIST="https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt"
readonly PATH_CADDY_KEYRING="/usr/share/keyrings/caddy-stable-archive-keyring.gpg"
readonly PATH_CADDY_LIST="/etc/apt/sources.list.d/caddy-stable.list"
readonly URL_HEALTH="http://127.0.0.1:8080/healthz"
readonly COUNT_HEALTH_TRIES=30
readonly SECONDS_HEALTH_STEP=1
readonly LENGTH_PASSWORD_GENERATED=24
readonly PORTS_PUBLIC="80/tcp 443/tcp"

domain="${DTY_DOMAIN_ADMIN:-}"
email="${DTY_EMAIL_ACME:-}"
version="${DTY_VERSION:-latest}"
binary=""

say() { printf '\033[1m==> %s\033[0m\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'install: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<EOF
Usage: install.sh --domain-admin DOMAIN [--email-acme EMAIL] [--version vX.Y.Z | --binary PATH]

  --domain-admin  public domain for the daemontty dashboard and deploy API (DNS must point here)
  --email-acme    email for the Let's Encrypt account (recommended)
  --version       release to install (default: latest)
  --binary        install this dtyd binary instead of downloading a release

Environment: DTY_DOMAIN_ADMIN, DTY_EMAIL_ACME, DTY_VERSION, DTY_ADMIN_PASSWORD (first install only).
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --domain-admin) domain="${2:?--domain-admin needs a value}"; shift 2 ;;
    --email-acme) email="${2:?--email-acme needs a value}"; shift 2 ;;
    --version) version="${2:?--version needs a value}"; shift 2 ;;
    --binary) binary="${2:?--binary needs a path}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; die "unknown option: $1" ;;
  esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (sudo)"
[ -r /etc/os-release ] || die "cannot detect the OS (/etc/os-release missing)"
# shellcheck source=/dev/null
. /etc/os-release
case " ${ID:-} ${ID_LIKE:-} " in
  *" debian "*|*" ubuntu "*) ;;
  *) die "only Debian and Ubuntu are supported (found ${ID:-unknown})" ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch="amd64" ;;
  aarch64|arm64) arch="arm64" ;;
  *) die "unsupported CPU architecture: $(uname -m)" ;;
esac

first_install=true
[ -f "$PATH_ENV" ] && first_install=false

if $first_install && [ -z "$domain" ]; then
  if [ -r /dev/tty ]; then
    read -r -p "Admin domain (e.g. deploy.example.com): " domain </dev/tty
  fi
  [ -n "$domain" ] || die "--domain-admin is required on the first install"
fi
if [ -n "$domain" ] && ! [[ "$domain" =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$ ]]; then
  die "invalid domain: $domain (lowercase hostname, e.g. deploy.example.com)"
fi

apt_install() {
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "$@" >/dev/null
}

say "installing prerequisites"
apt-get update -qq
apt_install ca-certificates curl gnupg

if ! command -v docker >/dev/null; then
  say "installing Docker (distribution package)"
  apt_install docker.io
fi
systemctl enable --now docker >/dev/null

if ! command -v caddy >/dev/null; then
  say "installing Caddy (official apt repository)"
  apt_install debian-keyring debian-archive-keyring apt-transport-https
  curl -fsSL "$URL_CADDY_GPG" | gpg --batch --yes --dearmor -o "$PATH_CADDY_KEYRING"
  curl -fsSL "$URL_CADDY_LIST" > "$PATH_CADDY_LIST"
  apt-get update -qq
  apt_install caddy
fi

say "configuring Caddy for daemontty"
mkdir -p "$DIR_CADDY_DROPIN"
cat > "$PATH_CADDY_DROPIN" <<'EOF'
# Written by the daemontty installer. dtyd owns Caddy's whole config and loads
# it through the admin API (ADR 0010); Caddy restarts from the last config it
# was given instead of the stock Caddyfile.
[Service]
ExecStart=
ExecStart=/usr/bin/caddy run --environ --resume
# A reload would apply the stock Caddyfile and drop every daemontty route.
ExecReload=
EOF
systemctl daemon-reload
systemctl enable caddy >/dev/null
systemctl restart caddy

say "installing dtyd"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
if [ -n "$binary" ]; then
  [ -f "$binary" ] || die "binary not found: $binary"
  cp "$binary" "$tmp/dtyd"
else
  asset="dtyd_linux_${arch}"
  if [ "$version" = "latest" ]; then
    base="https://github.com/$REPO/releases/latest/download"
  else
    base="https://github.com/$REPO/releases/download/$version"
  fi
  curl -fsSL -o "$tmp/$asset" "$base/$asset" || die "download failed: $base/$asset"
  curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS" || die "download failed: $base/SHA256SUMS"
  (cd "$tmp" && grep " ${asset}\$" SHA256SUMS | sha256sum -c --quiet -) || die "checksum mismatch for $asset; refusing to install"
  mv "$tmp/$asset" "$tmp/dtyd"
fi
install -m 0755 "$tmp/dtyd" "$PATH_BINARY"
"$PATH_BINARY" --version

if ! id "$NAME_USER" >/dev/null 2>&1; then
  useradd --system --home-dir "$DIR_DATA" --no-create-home --shell /usr/sbin/nologin "$NAME_USER"
fi
usermod -aG "$NAME_GROUP_DOCKER" "$NAME_USER"
install -d -m 0700 -o "$NAME_USER" -g "$NAME_USER" "$DIR_DATA"
install -d -m 0750 -o root -g "$NAME_USER" "$DIR_CONFIG"

if $first_install; then
  say "writing $PATH_ENV"
  umask 027
  {
    echo "# daemontty settings; see 'dtyd serve --help' for every option."
    echo "DTY_DOMAIN_ADMIN=$domain"
    [ -n "$email" ] && echo "DTY_EMAIL_ACME=$email"
  } > "$PATH_ENV"
  chown root:"$NAME_USER" "$PATH_ENV"
  chmod 0640 "$PATH_ENV"
elif [ -n "$domain" ] || [ -n "$email" ]; then
  warn "$PATH_ENV already exists and was left unchanged; edit it to change settings"
fi

cat > "$PATH_UNIT" <<EOF
# Written by the daemontty installer; re-running the installer overwrites it.
[Unit]
Description=daemontty deploy daemon (dtyd)
After=network-online.target docker.service caddy.service
Wants=network-online.target
Requires=docker.service

[Service]
User=$NAME_USER
Group=$NAME_USER
SupplementaryGroups=$NAME_GROUP_DOCKER
EnvironmentFile=$PATH_ENV
ExecStart=$PATH_BINARY serve
Restart=on-failure
RestartSec=5s
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=$DIR_DATA

[Install]
WantedBy=multi-user.target
EOF

generated_password=""
if [ ! -f "$PATH_DATABASE" ]; then
  say "setting the admin password"
  set_password() { runuser -u "$NAME_USER" -- env DTY_PATH_DATA_DIR="$DIR_DATA" "$PATH_BINARY" set-password; }
  if [ -n "${DTY_ADMIN_PASSWORD:-}" ]; then
    printf '%s\n' "$DTY_ADMIN_PASSWORD" | set_password
  elif [ -r /dev/tty ] && [ -t 1 ]; then
    set_password </dev/tty
  else
    generated_password="$(head -c 64 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c "$LENGTH_PASSWORD_GENERATED")"
    printf '%s\n' "$generated_password" | set_password
  fi
fi

if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q "Status: active"; then
  say "opening ports in ufw"
  for p in $PORTS_PUBLIC; do ufw allow "$p" >/dev/null; done
fi

say "starting dtyd"
systemctl daemon-reload
systemctl enable dtyd >/dev/null
systemctl restart dtyd
for _ in $(seq "$COUNT_HEALTH_TRIES"); do
  if curl -fsS -o /dev/null "$URL_HEALTH" 2>/dev/null; then
    healthy=true
    break
  fi
  sleep "$SECONDS_HEALTH_STEP"
done
[ "${healthy:-false}" = true ] || die "dtyd did not become healthy; see: journalctl -u dtyd -n 50"

# shellcheck disable=SC1090
admin_domain="$(. "$PATH_ENV" && echo "${DTY_DOMAIN_ADMIN:-}")"
say "daemontty is running"
echo "  dashboard and deploy API: https://$admin_domain (DNS for it must point at this server)"
if [ -n "$generated_password" ]; then
  echo "  admin password (shown once, store it now): $generated_password"
fi
echo "  logs: journalctl -u dtyd -f"
