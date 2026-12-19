#!/usr/bin/env bash
# First-time installation. Safe to re-run: existing secrets in .env are kept.
# Usage: [TLS_MODE=auto|files|internal|proxy] deploy/scripts/install.sh [domain] [certificate-email] [owner-email]
# Missing values are asked for. TLS_MODE (how HTTPS certificates are obtained) is asked for on the first
# install and then kept in .env; see docs/buyer/configuration.md, "Domain and HTTPS". The certificate
# email is used only by auto. Email (SMTP) and S3 storage are optional and are normally set up later
# in the admin console.
set -euo pipefail
# shellcheck source=deploy/scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

DOMAIN="${1:-$(env_get APP_DOMAIN)}"
ACME="${2:-$(env_get ACME_EMAIL)}"
OWNER="${3:-$(env_get BOOTSTRAP_OWNER_EMAIL)}"
MODE="${TLS_MODE:-$(env_get TLS_MODE)}"
# Installed before TLS_MODE existed: keep the automatic certificate, do not ask.
[[ -z "$MODE" && -n "$(env_get APP_DOMAIN)" ]] && MODE=auto

# Checks
{ have docker && docker compose version >/dev/null 2>&1; } || die "Docker with the compose plugin is required (this script does not install it)."
docker info >/dev/null 2>&1 || die "Cannot reach the Docker daemon (run as root or join the docker group)."
have openssl || die "openssl is required to generate secrets."
case "$(uname -m)" in x86_64|amd64|aarch64|arm64) ;; *) die "Unsupported CPU: only amd64 and arm64." ;; esac

# Questions
ask() { # ask VAR prompt regex
  local v="${!1}"
  while [[ ! "$v" =~ $3 ]]; do read -r -p "$2: " v || die "missing value for $2"; done
  printf -v "$1" '%s' "$v"
}
if [[ -z "$MODE" ]]; then
  cat <<'Q'
How should this server get its HTTPS certificate?
  1) auto      from Let's Encrypt, automatically (the server must be reachable from the internet on ports 80 and 443)
  2) files     a certificate you already have, from a public CA or your company CA (put it in deploy/certs/)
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

if [[ "$MODE" == auto ]] && have dig && [[ -z "$(dig +short A "$DOMAIN")" ]]; then
  warn "$DOMAIN has no DNS record yet. HTTPS will only work once it points at this server."
fi

# .env with generated secrets (existing values are never overwritten)
[[ -f "$ENV_FILE" ]] || { cp "$ROOT/.env.example" "$ENV_FILE"; }
chmod 600 "$ENV_FILE"
keep_or_set() { [[ -n "$(env_get "$1")" ]] || env_set "$1" "$2"; }
keep_or_set POSTGRES_PASSWORD "$(openssl rand -hex 24)"
keep_or_set APP_ENCRYPTION_KEY "$(openssl rand -base64 32)"
keep_or_set SESSION_SECRET "$(openssl rand -hex 32)"
env_set APP_DOMAIN "$DOMAIN"
env_set ACME_EMAIL "${ACME:-}"
env_set TLS_MODE "$MODE"
if [[ "$MODE" == proxy ]]; then
  # Defaults for a gateway on this server: Caddy answers plain HTTP on 127.0.0.1:8081 only.
  keep_or_set HTTP_PUBLISH 127.0.0.1:8081
  keep_or_set HTTPS_PUBLISH 127.0.0.1:8443
elif [[ "$(env_get HTTP_PUBLISH)" == 127.0.0.1:8081 && "$(env_get HTTPS_PUBLISH)" == 127.0.0.1:8443 ]]; then
  env_set HTTP_PUBLISH ""; env_set HTTPS_PUBLISH "" # proxy-mode defaults: back to ports 80 and 443
fi
env_set BOOTSTRAP_OWNER_EMAIL "$OWNER"
env_set APP_PUBLIC_URL "https://$DOMAIN"
keep_or_set DATABASE_URL "postgres://$(env_get POSTGRES_USER):$(env_get POSTGRES_PASSWORD)@postgres:5432/$(env_get POSTGRES_DB)?sslmode=disable"
if [[ "$MODE" == proxy && -z "$(env_get TRUSTED_PROXIES)" ]]; then
  # A gateway on this server reaches Caddy through 127.0.0.1, which Docker forwards from the gateway
  # address of the project's network: trust exactly that address. (Not private_ranges: on an internal
  # network the clients have private addresses too, and would be taken for proxies.)
  compose up --no-start postgres >/dev/null 2>&1 || true # creates the network
  gw="$(docker network inspect "$(project_name)_default" -f '{{range .IPAM.Config}}{{.Gateway}} {{end}}' 2>/dev/null | awk '{print $1}')"
  [[ -n "$gw" ]] || die "Could not find the Docker network's gateway address; set TRUSTED_PROXIES in .env to your gateway's address."
  env_set TRUSTED_PROXIES "$gw"
  info "TRUSTED_PROXIES=$gw (a gateway on this server). For a gateway elsewhere, set its address in .env and re-run."
fi
render_caddyfile
mkdir -p "$CERT_DIR" # mounted into Caddy; created here so that it belongs to you, not to root
if [[ "$MODE" == files ]]; then
  problems="$(cert_check)" || die "$problems
Put the certificate (with its intermediate certificates) in deploy/certs/cert.pem and its private key in deploy/certs/key.pem, then run this script again."
  [[ -z "$problems" ]] || warn "$problems"
fi
http_port="$(env_get HTTP_PUBLISH)"; https_port="$(env_get HTTPS_PUBLISH)"
if have ss && ! grep -q caddy < <(compose ps --status running 2>/dev/null); then
  for p in "${http_port:-80}" "${https_port:-443}"; do
    grep -Eq "[:.]${p##*:}\$" < <(ss -ltn | awk '{print $4}') && warn "Port ${p##*:} is already in use; Caddy cannot start until it is free (or change HTTP_PUBLISH / HTTPS_PUBLISH in .env)."
  done
fi
[[ -n "$(env_get SMTP_HOST)" ]] || warn "Email is not configured yet: email features stay off until the owner sets it up in the admin console (or SMTP_* in .env)."

# Images, database, first owner, start
info "Preparing images (the app image is built from source on first install; this takes a few minutes)..."
compose pull postgres caddy
compose build app
compose up -d --wait postgres
compose run --rm --no-deps app migrate
info "Creating the owner account. The one-time password is shown ONCE below; copy it now."
compose run --rm --no-deps app admin create-owner --email "$OWNER" || warn "create-owner failed (expected if the owner already exists)."
compose up -d
# Caddy does not watch its files: load the Caddyfile just rendered and the certificate in deploy/certs/.
compose restart caddy >/dev/null
wait_ready 60 || warn "The app is not ready yet. Run deploy/scripts/doctor.sh."

if [[ "$MODE" == internal ]]; then
  mkdir -p "$CERT_DIR"
  if compose exec -T caddy cat /data/caddy/pki/authorities/local/root.crt >"$CERT_DIR/internal-root.crt" 2>/dev/null && [[ -s "$CERT_DIR/internal-root.crt" ]]; then
    info "Root certificate of this server's certificate authority: deploy/certs/internal-root.crt"
    info "  $(openssl x509 -in "$CERT_DIR/internal-root.crt" -noout -fingerprint -sha256)"
    info "Install it as a trusted root on every computer and phone that uses the app (for example by group policy or MDM)."
  else
    rm -f "$CERT_DIR/internal-root.crt"; warn "Could not read the root certificate yet; run deploy/scripts/doctor.sh later."
  fi
elif [[ "$MODE" == proxy ]]; then
  info "Caddy answers plain HTTP on $(env_get HTTP_PUBLISH). Point your gateway at it (sample: deploy/nginx-gateway.conf.example)."
fi

cat <<MSG

Done. Open https://$DOMAIN and sign in as $OWNER with the password above, then change it.
Now: back up $ENV_FILE (it holds APP_ENCRYPTION_KEY) somewhere safe, and schedule deploy/scripts/backup.sh (e.g. daily with cron).
MSG
