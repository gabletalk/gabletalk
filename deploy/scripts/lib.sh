#!/usr/bin/env bash
# Shared helpers for the deployment scripts. Source it; do not run it.
# shellcheck shell=bash

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
ENV_FILE="$ROOT/.env"
BACKUP_DIR="${BACKUP_DIR:-$ROOT/backups}"

# shellcheck source=deploy/lib/common.sh
source "$ROOT/deploy/lib/common.sh"

require_env_file() {
  [[ -f "$ENV_FILE" ]] || die ".env not found at $ENV_FILE. Run deploy/scripts/install.sh first."
}

# compose ARGS...: docker compose with the pinned image versions and the site configuration.
compose() {
  (
    cd "$ROOT"
    export APP_VERSION="${APP_VERSION:-$(git describe --tags --always 2>/dev/null || echo dev)}"
    docker compose --env-file deploy/versions.env --env-file .env \
      -f deploy/docker-compose.yml "$@"
  )
}

# wait_ready [tries]: wait until the app answers /readyz (probed from inside the caddy container).
wait_ready() {
  local tries="${1:-60}" i
  for ((i = 1; i <= tries; i++)); do
    if compose exec -T caddy wget -q -O /dev/null http://app:8080/readyz 2>/dev/null; then
      return 0
    fi
    sleep 2
  done
  return 1
}

# Container-side helpers for archives; the postgres image is already pulled and ships busybox tar.
# The project name follows docker compose: the environment wins over .env, default "workspace".
project_name() { local n="${COMPOSE_PROJECT_NAME:-$(env_get COMPOSE_PROJECT_NAME)}"; echo "${n:-workspace}"; }
files_volume() { echo "$(project_name)_files"; }

# ---- HTTPS (TLS_MODE in .env; see docs/buyer/configuration.md, "Domain and HTTPS") ----
CERT_DIR="$ROOT/deploy/certs"

tls_mode() { local m; m="$(env_get TLS_MODE)"; echo "${m:-auto}"; }

# shellcheck source=deploy/lib/caddyfile.sh
source "$ROOT/deploy/lib/caddyfile.sh"

# render_caddyfile: write deploy/Caddyfile from deploy/Caddyfile.tmpl and the values in .env.
render_caddyfile() {
  CF_MODE="$(tls_mode)" CF_DOMAIN="$(env_get APP_DOMAIN)" CF_ACME_EMAIL="$(env_get ACME_EMAIL)" \
    CF_TRUSTED="$(env_get TRUSTED_PROXIES)" CF_UPLOAD_MB="$(env_get UPLOAD_MAX_MB)" \
    CF_UPSTREAM="app:8080" CF_CERT_DIR="/etc/caddy/certs" CF_PROXY_SITE=":80" \
    caddyfile_render "$ROOT/deploy/Caddyfile.tmpl" "$ROOT/deploy/Caddyfile" || die "could not render deploy/Caddyfile"
}

# cert_check: for TLS_MODE=files, check deploy/certs/{cert,key}.pem on the host. Prints problems; returns 1 if unusable.
cert_check() {
  local c="$CERT_DIR/cert.pem" k="$CERT_DIR/key.pem" domain bad=0
  domain="$(env_get APP_DOMAIN)"
  [[ -f "$c" && -f "$k" ]] || { echo "deploy/certs/cert.pem and deploy/certs/key.pem must both exist"; return 1; }
  openssl x509 -in "$c" -noout >/dev/null 2>&1 || { echo "deploy/certs/cert.pem is not a PEM certificate"; return 1; }
  [[ "$(openssl x509 -in "$c" -noout -pubkey 2>/dev/null | openssl sha256)" == "$(openssl pkey -in "$k" -pubout 2>/dev/null | openssl sha256)" ]] \
    || { echo "deploy/certs/key.pem does not belong to deploy/certs/cert.pem"; bad=1; }
  openssl x509 -in "$c" -noout -checkhost "$domain" 2>/dev/null | grep -q "does match" \
    || { echo "deploy/certs/cert.pem is not valid for $domain"; bad=1; }
  openssl x509 -in "$c" -noout -checkend 0 >/dev/null 2>&1 || { echo "deploy/certs/cert.pem has expired"; bad=1; }
  return "$bad"
}
