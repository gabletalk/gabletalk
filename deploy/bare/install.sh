#!/usr/bin/env bash
# First-time installation on a Linux server with systemd, without Docker. Run as root from the
# unpacked release package. Safe to re-run: existing secrets in /etc/<name>/app.env are kept.
#
# Usage: [TLS_MODE=auto|files|internal|proxy] <package>/deploy/bare/install.sh [options] [domain] [certificate-email] [owner-email]
#   --name NAME          name of the users, directories and services (default: the NAME file in the package)
#   --database-url URL   use an existing PostgreSQL database instead of installing one on this server
#                        (postgres://user:password@host:5432/db?sslmode=...; the user must own the database)
# Missing values are asked for, as in deploy/scripts/install.sh. See README.md in the package.
set -euo pipefail
# shellcheck source=deploy/bare/lib.sh
source "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/lib.sh"

db_url_arg="" args=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --name) bare_paths "${2:-}"; shift 2 ;;
    --database-url) db_url_arg="${2:-}"; shift 2 ;;
    --*) die "unknown option: $1" ;;
    *) args+=("$1"); shift ;;
  esac
done

require_root
require_systemd
version="$(release_version)"
[[ "$version" != unknown ]] || die "VERSION not found in $REL: run this script from an unpacked release package"

# ---- Checks
missing=""
for t in curl openssl tar runuser useradd ss; do have "$t" || missing+=" $t"; done
[[ -z "$missing" ]] || die "missing tools:$missing (Debian/Ubuntu: apt install curl openssl tar util-linux passwd iproute2)"
"$REL/app" version >/dev/null 2>&1 || die "$REL/app does not run on this machine (package built for another CPU architecture?)"
"$REL/caddy/caddy" version >/dev/null 2>&1 || die "$REL/caddy/caddy does not run on this machine"

DOMAIN="${args[0]:-$(env_get APP_DOMAIN)}"
ACME="${args[1]:-$(env_get ACME_EMAIL)}"
OWNER="${args[2]:-$(env_get BOOTSTRAP_OWNER_EMAIL)}"
MODE="${TLS_MODE:-$(env_get TLS_MODE)}"

# ---- Questions
ask() { # ask VAR prompt regex
  local v="${!1}"
  while [[ ! "$v" =~ $3 ]]; do read -r -p "$2: " v || die "missing value for $2"; done
  printf -v "$1" '%s' "$v"
}
if [[ -z "$MODE" ]]; then
  cat <<Q
How should this server get its HTTPS certificate?
  1) auto      from Let's Encrypt, automatically (the server must be reachable from the internet on ports 80 and 443)
  2) files     a certificate you already have, from a public CA or your company CA (put it in $CERT_DIR/)
  3) internal  this server's own certificate authority (you install its root certificate on every device)
  4) proxy     your own gateway or load balancer handles HTTPS and forwards plain HTTP to this server
Q
  read -r -p "Choose 1-4 [1]: " n || die "missing value for the HTTPS mode"
  case "${n:-1}" in 1) MODE=auto ;; 2) MODE=files ;; 3) MODE=internal ;; 4) MODE=proxy ;; *) die "Choose 1, 2, 3 or 4." ;; esac
fi
[[ "$MODE" =~ ^(auto|files|internal|proxy)$ ]] || die "TLS_MODE must be auto, files, internal or proxy (got \"$MODE\")."
ask DOMAIN "Domain name (e.g. chat.example.com)" '^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$'
[[ "$MODE" == auto ]] && ask ACME "Email for certificate notices" '^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$'
ask OWNER "Email of the first administrator" '^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$'

info "Installing \"$NAME\" $version: programs in $OPT, settings in $ETC, data in $DATA, services $APP_UNIT and $CADDY_UNIT."

# ---- System users and directories
nologin="$(command -v nologin || echo /bin/false)"
id -u "$SVC_USER" >/dev/null 2>&1 || useradd --system --user-group --home-dir "$DATA" --no-create-home --shell "$nologin" "$SVC_USER"
id -u "$CADDY_USER" >/dev/null 2>&1 || useradd --system --user-group --home-dir "$CADDY_HOME" --no-create-home --shell "$nologin" "$CADDY_USER"
install -d -m 755 "$OPT" "$OPT/releases"
install -d -m 755 -o root -g root "$ETC"
install -d -m 750 -o root -g "$CADDY_USER" "$CERT_DIR"
install -d -m 750 -o "$SVC_USER" -g "$SVC_USER" "$DATA" "$FILES"
install -d -m 750 -o "$CADDY_USER" -g "$CADDY_USER" "$CADDY_HOME"
install -d -m 700 "$BACKUP_DIR"

# ---- Program files: /opt/<name>/releases/<version>
target="$OPT/releases/$version"
if [[ "$REL" != "$target" ]]; then
  if [[ -d "$target" ]]; then
    warn "$target already exists; keeping it (remove it first to install the package's files again)"
  else
    cp -a "$REL/." "$target.tmp"
    chown -R root:root "$target.tmp"
    mv "$target.tmp" "$target"
  fi
fi
printf '%s\n' "$NAME" >"$target/NAME"

# ---- Settings with generated secrets (existing values are never overwritten)
[[ -f "$ENV_FILE" ]] || install -m 600 -o root -g root "$target/deploy/bare/app.env.example" "$ENV_FILE"
chmod 600 "$ENV_FILE"
keep_or_set() { [[ -n "$(env_get "$1")" ]] || env_set "$1" "$2"; }
keep_or_set APP_ENCRYPTION_KEY "$(openssl rand -base64 32)"
keep_or_set SESSION_SECRET "$(openssl rand -hex 32)"
keep_or_set HTTP_ADDR 127.0.0.1:8080
keep_or_set UPLOAD_MAX_MB 100
env_set STORAGE_LOCAL_PATH "$FILES"
env_set APP_DOMAIN "$DOMAIN"
env_set ACME_EMAIL "${ACME:-}"
env_set TLS_MODE "$MODE"
env_set BOOTSTRAP_OWNER_EMAIL "$OWNER"
env_set APP_PUBLIC_URL "https://$DOMAIN"
if [[ "$MODE" == proxy ]]; then
  keep_or_set HTTP_PUBLISH 127.0.0.1:8081
  keep_or_set TRUSTED_PROXIES 127.0.0.1
fi
[[ "$(app_addr)" == 127.0.0.1:* ]] || die "HTTP_ADDR in $ENV_FILE must be 127.0.0.1:<port> (only Caddy may talk to the app)"

# ---- Database
pg_install() {
  if have apt-get; then
    apt-get update && apt-get install -y postgresql
  elif have dnf; then
    dnf install -y postgresql-server
    [[ -f /var/lib/pgsql/data/PG_VERSION ]] || postgresql-setup --initdb
  else
    die "no apt-get or dnf: install PostgreSQL yourself and run this script with --database-url"
  fi
  systemctl enable --now postgresql
}
if [[ -n "$db_url_arg" ]]; then
  [[ "$db_url_arg" =~ ^postgres(ql)?:// ]] || die "--database-url must start with postgres://"
  env_set DATABASE_URL "$db_url_arg"
  env_set DB_LOCAL false
elif [[ -z "$(env_get DATABASE_URL)" ]]; then
  if ! have psql || ! id -u postgres >/dev/null 2>&1; then
    info "PostgreSQL is not installed. It is installed from your distribution's package sources."
    confirm "Install PostgreSQL on this server now?" || die "aborted (or run with --database-url to use an existing database)"
    pg_install
  fi
  systemctl is-active --quiet postgresql || systemctl start postgresql || true
  port="$(as_postgres psql -XAtqc 'SHOW port')" || die "cannot connect to the local PostgreSQL as the postgres user"
  pw="$(openssl rand -hex 24)"
  # The password is sent on stdin, not on the command line.
  as_postgres psql -Xq -v ON_ERROR_STOP=1 <<SQL
SELECT format('CREATE ROLE %I LOGIN', '$NAME') WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '$NAME')\gexec
ALTER ROLE "$NAME" WITH LOGIN PASSWORD '$pw';
SELECT format('CREATE DATABASE %I OWNER %I', '$NAME', '$NAME') WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = '$NAME')\gexec
SQL
  # Extensions the migrations use, created by the superuser (they then exist when the app migrates).
  as_postgres psql -Xq -v ON_ERROR_STOP=1 -d "$NAME" -c 'CREATE EXTENSION IF NOT EXISTS citext' -c 'CREATE EXTENSION IF NOT EXISTS pg_trgm'
  env_set DATABASE_URL "postgres://$NAME:$pw@127.0.0.1:$port/$NAME?sslmode=disable"
  env_set DB_LOCAL true
  ok "database \"$NAME\" on this server (port $port)"
fi
have psql || die "psql is required (Debian/Ubuntu: apt install postgresql-client)"
server_ver="$(with_db psql -XAtqc 'SHOW server_version_num' 2>/dev/null)" \
  || die "cannot connect to the database in DATABASE_URL (check the address, user, password and pg_hba.conf)"
if [[ "$server_ver" -lt 160000 ]]; then
  warn "PostgreSQL $((server_ver / 10000)) found; this product is tested with PostgreSQL 16 or later only."
  confirm "Continue with an untested PostgreSQL version?" || die "aborted (install PostgreSQL 16 or later, e.g. from the PostgreSQL project's packages)"
fi

# ---- Migrations and the first owner
info "== Database migrations"
APP_BIN="$target/app" run_app migrate
info "Creating the owner account. The one-time password is shown ONCE below; copy it now."
APP_BIN="$target/app" run_app admin create-owner --email "$OWNER" || warn "create-owner failed (expected if the owner already exists)."

# ---- HTTPS
render_caddy "$target"
if [[ "$MODE" == files ]]; then
  problems="$(cert_check)" || die "$problems
Put the certificate (with its intermediate certificates) in $CERT_DIR/cert.pem and its private key in $CERT_DIR/key.pem, then run this script again."
  [[ -z "$problems" ]] || warn "$problems"
  chown root:"$CADDY_USER" "$CERT_DIR/cert.pem" "$CERT_DIR/key.pem"
  chmod 644 "$CERT_DIR/cert.pem"; chmod 640 "$CERT_DIR/key.pem"
fi
ports=""
if ! systemctl is-active --quiet "$CADDY_UNIT"; then
  if [[ "$MODE" == proxy ]]; then ports="$(http_publish)"; ports="${ports##*:}"; else ports="80 443"; fi
fi
if ! systemctl is-active --quiet "$APP_UNIT"; then ports+=" $(app_addr | sed 's/.*://')"; fi
for p in $ports; do
  if grep -Eq "[:.]$p\$" < <(ss -ltn | awk '{print $4}'); then
    warn "Port $p is already in use; the service that needs it cannot start until it is free."
  fi
done
[[ -n "$(env_get SMTP_HOST)" ]] || warn "Email is not configured yet: email features stay off until the owner sets it up in the admin console."

# ---- Services
switch_current "$target"
install_units "$target"
ln -sfn "$OPT/current/deploy/bare/app.sh" "$WRAPPER"
systemctl enable "$APP_UNIT" "$CADDY_UNIT" >/dev/null
systemctl restart "$APP_UNIT"
wait_ready 60 || warn "The app is not ready yet. Run $OPT/current/deploy/bare/doctor.sh (and journalctl -u $APP_UNIT)."
systemctl restart "$CADDY_UNIT"

if [[ "$MODE" == internal ]]; then
  for _ in $(seq 1 15); do [[ -s "$CADDY_ROOT_CRT" ]] && break; sleep 1; done
  if [[ -s "$CADDY_ROOT_CRT" ]]; then
    install -m 644 "$CADDY_ROOT_CRT" "$CERT_DIR/internal-root.crt"
    info "Root certificate of this server's certificate authority: $CERT_DIR/internal-root.crt"
    info "  $(openssl x509 -in "$CERT_DIR/internal-root.crt" -noout -fingerprint -sha256)"
    info "Install it as a trusted root on every computer and phone that uses the app (for example by group policy or MDM)."
  else
    warn "Could not read the root certificate yet; run doctor.sh later."
  fi
elif [[ "$MODE" == proxy ]]; then
  info "Caddy answers plain HTTP on $(http_publish). Point your gateway at it (sample: deploy/nginx-gateway.conf.example in the source)."
fi

cat <<MSG

Done. Open https://$DOMAIN and sign in as $OWNER with the password above, then change it.
Now:
  - back up $ENV_FILE somewhere safe (it holds APP_ENCRYPTION_KEY);
  - schedule backups, e.g. in root's crontab:  30 3 * * * $OPT/current/deploy/bare/backup.sh --quiet
  - commands of the app (admin, demo, version...):  $WRAPPER <command>
  - logs:  journalctl -u $APP_UNIT   and   journalctl -u $CADDY_UNIT
MSG
