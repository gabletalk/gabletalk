#!/usr/bin/env bash
# Shared helpers for the bare-metal scripts (no Docker; Linux with systemd). Source it; do not run it.
# shellcheck shell=bash
#
# A release package unpacks to (and is installed as /opt/<name>/releases/<version>/):
#   app  caddy/  deploy/  VERSION  NAME  CHANGELOG*.md  THIRD_PARTY_LICENSES.md
# <name> names the system users, directories and services; it defaults to the NAME file (derived from
# the brand name when the package was built) and can be changed with install.sh --name.

BARE_DIR="$(cd "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd -P)"
REL="$(cd "$BARE_DIR/../.." && pwd -P)" # the release this script belongs to

# shellcheck source=deploy/lib/common.sh
source "$REL/deploy/lib/common.sh"
# shellcheck source=deploy/lib/caddyfile.sh
source "$REL/deploy/lib/caddyfile.sh"

BACKUP_OVERRIDE="${BACKUP_DIR:-}" # BACKUP_DIR from the environment wins over /var/backups/<name>

valid_name() { [[ "$1" =~ ^[a-z][a-z0-9]{0,30}$ ]]; }

# bare_paths NAME: set every path and name derived from NAME (used by the scripts that source this file).
# shellcheck disable=SC2034
bare_paths() {
  valid_name "$1" || die "invalid name \"$1\": lowercase letters and digits, starting with a letter, at most 31 characters"
  NAME="$1"
  OPT="/opt/$NAME"
  ETC="/etc/$NAME"
  ENV_FILE="$ETC/app.env"
  CADDYFILE="$ETC/Caddyfile"
  CERT_DIR="$ETC/certs"
  DATA="/var/lib/$NAME"
  FILES="$DATA/files"
  CADDY_HOME="/var/lib/$NAME-caddy"
  BACKUP_DIR="${BACKUP_OVERRIDE:-/var/backups/$NAME}"
  SVC_USER="$NAME"
  CADDY_USER="$NAME-caddy"
  APP_UNIT="$NAME-app.service"
  CADDY_UNIT="$NAME-caddy.service"
  WRAPPER="/usr/local/bin/$NAME-app"
  # Root certificate of Caddy's own authority (TLS_MODE=internal); XDG_DATA_HOME is CADDY_HOME.
  CADDY_ROOT_CRT="$CADDY_HOME/caddy/pki/authorities/local/root.crt"
}

# The name: APP_NAME from the environment, else the installation this script runs from, else NAME.
if [[ -n "${APP_NAME:-}" ]]; then bare_paths "$APP_NAME"
elif [[ "$REL" =~ ^/opt/([a-z][a-z0-9]*)/releases/[^/]+$ ]]; then bare_paths "${BASH_REMATCH[1]}"
elif [[ -f "$REL/NAME" ]]; then bare_paths "$(tr -d '[:space:]' <"$REL/NAME")"
else bare_paths workspace; fi

release_version() { tr -d '[:space:]' <"${1:-$REL}/VERSION" 2>/dev/null || echo unknown; }

require_root() { [[ "$(id -u)" == 0 ]] || die "run this script as root (for example with sudo)"; }
require_installed() {
  [[ -f "$ENV_FILE" ]] || die "$ENV_FILE not found: \"$NAME\" is not installed on this server (or set APP_NAME=<name>)."
  [[ -L "$OPT/current" ]] || die "$OPT/current is missing: the installation is incomplete; run install.sh again."
}
require_systemd() {
  have systemctl && [[ -d /run/systemd/system ]] || die "systemd is required (this server does not run it); use the Docker installation instead."
}

# app_addr: address the app listens on (HTTP_ADDR in app.env). Only 127.0.0.1 is supported: Caddy
# is the only way in.
app_addr() { local a; a="$(env_get HTTP_ADDR)"; echo "${a:-127.0.0.1:8080}"; }

# run_app ARGS...: run a command of the installed app as the service user, with the settings in
# app.env, like the service does. APP_BIN overrides the binary (upgrade runs the new one).
run_app() {
  local bin="${APP_BIN:-$OPT/current/app}" vars=()
  # KEY=VALUE lines only; values are taken literally (write them without quotes, as systemd needs).
  mapfile -t vars < <(awk '/^[A-Za-z_][A-Za-z0-9_]*=/ { print }' "$ENV_FILE")
  (cd "$DATA" && runuser -u "$SVC_USER" -- env -i PATH=/usr/local/bin:/usr/bin:/bin HOME="$DATA" \
    "${vars[@]}" "$bin" "$@")
}

# wait_ready [tries]: wait until the app answers /readyz on its local address.
wait_ready() {
  local tries="${1:-60}" i
  for ((i = 1; i <= tries; i++)); do
    curl -fsS -o /dev/null --max-time 3 "http://$(app_addr)/readyz" 2>/dev/null && return 0
    sleep 2
  done
  return 1
}

tls_mode() { local m; m="$(env_get TLS_MODE)"; echo "${m:-auto}"; }

# http_publish: where Caddy listens for plain HTTP with TLS_MODE=proxy (address:port or port).
http_publish() { local p; p="$(env_get HTTP_PUBLISH)"; echo "${p:-127.0.0.1:8081}"; }

# render_caddy RELEASE_DIR: write /etc/<name>/Caddyfile from that release's template and app.env.
render_caddy() {
  local pub bind=""
  pub="$(http_publish)"
  [[ "$pub" == *:* ]] && bind="${pub%:*}"
  CF_MODE="$(tls_mode)" CF_DOMAIN="$(env_get APP_DOMAIN)" CF_ACME_EMAIL="$(env_get ACME_EMAIL)" \
    CF_TRUSTED="$(env_get TRUSTED_PROXIES)" CF_UPLOAD_MB="$(env_get UPLOAD_MAX_MB)" \
    CF_UPSTREAM="$(app_addr)" CF_CERT_DIR="$CERT_DIR" CF_PROXY_SITE=":${pub##*:}" CF_PROXY_BIND="$bind" \
    caddyfile_render "$1/deploy/Caddyfile.tmpl" "$CADDYFILE" || die "could not render $CADDYFILE"
}

# cert_check: for TLS_MODE=files, check /etc/<name>/certs/{cert,key}.pem. Prints problems; returns 1 if unusable.
cert_check() {
  local c="$CERT_DIR/cert.pem" k="$CERT_DIR/key.pem" domain bad=0
  domain="$(env_get APP_DOMAIN)"
  [[ -f "$c" && -f "$k" ]] || { echo "$c and $k must both exist"; return 1; }
  openssl x509 -in "$c" -noout >/dev/null 2>&1 || { echo "$c is not a PEM certificate"; return 1; }
  [[ "$(openssl x509 -in "$c" -noout -pubkey 2>/dev/null | openssl sha256)" == "$(openssl pkey -in "$k" -pubout 2>/dev/null | openssl sha256)" ]] \
    || { echo "$k does not belong to $c"; bad=1; }
  openssl x509 -in "$c" -noout -checkhost "$domain" 2>/dev/null | grep -q "does match" \
    || { echo "$c is not valid for $domain"; bad=1; }
  openssl x509 -in "$c" -noout -checkend 0 >/dev/null 2>&1 || { echo "$c has expired"; bad=1; }
  return "$bad"
}

# install_units RELEASE_DIR: write the systemd units for NAME from that release's templates.
install_units() {
  local f
  for f in app caddy; do
    sed -e "s|@NAME@|$NAME|g" "$1/deploy/bare/systemd/$f.service.in" >"/etc/systemd/system/$NAME-$f.service"
    chmod 644 "/etc/systemd/system/$NAME-$f.service"
  done
  systemctl daemon-reload
}

# switch_current RELEASE_DIR: point /opt/<name>/current at that release (atomically).
switch_current() {
  ln -sfn "$1" "$OPT/current.new"
  mv -T "$OPT/current.new" "$OPT/current"
}

# with_db CMD ARGS...: run psql, pg_dump or pg_restore against DATABASE_URL, appended as --dbname.
# The password is moved from the URL into PGPASSWORD, so that it does not show on the command line
# (which other users can read with ps).
with_db() {
  local url pw=""
  url="$(env_get DATABASE_URL)"
  [[ -n "$url" ]] || die "DATABASE_URL is empty in $ENV_FILE"
  if [[ "$url" =~ ^(postgres(ql)?://[^:/@]+):([^@]*)@(.*)$ ]]; then
    pw="${BASH_REMATCH[3]}"; url="${BASH_REMATCH[1]}@${BASH_REMATCH[4]}"
    pw="$(printf '%b' "${pw//%/\\x}")" # percent-decoding
  fi
  PGPASSWORD="$pw" "$@" --dbname="$url"
}

# as_postgres ARGS...: run a command as the postgres superuser (local database only).
as_postgres() { (cd / && runuser -u postgres -- "$@"); }

# The local database (install.sh without --database-url) is marked in app.env with DB_LOCAL=true:
# restore.sh may then drop and re-create it with the postgres superuser.
db_local() { [[ "$(env_get DB_LOCAL)" == true ]]; }
db_name() { local d; d="$(env_get DATABASE_URL)"; d="${d##*/}"; echo "${d%%\?*}"; }

# breaking_changes VERSION DIR: print the "Breaking changes" notes for VERSION from DIR/CHANGELOG*.md
# and ask to continue when there are any (same rule as deploy/scripts/upgrade.sh).
breaking_changes() {
  local version="$1" dir="$2" f notes
  for f in "$dir"/CHANGELOG.md "$dir"/CHANGELOG-*.md; do
    [[ -f "$f" ]] || continue
    notes="$(awk -v v="$version" '
      /^## / { insec = (index($0, "## " v) == 1 || index($0, "## [" v) == 1); inbrk = 0; next }
      insec && /^### / { inbrk = (tolower($0) ~ /breaking/); next }
      insec && inbrk { print }
    ' "$f")"
    if [[ -n "${notes//[[:space:]]/}" ]]; then
      info "Breaking changes in $version ($(basename "$f")):"
      printf '%s\n' "$notes"
      confirm "I have read the breaking changes and want to continue" || die "aborted"
    fi
  done
}
