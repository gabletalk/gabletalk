#!/usr/bin/env bash
# Static tests of the deployment helpers, run by `make ci-static` (no Docker, no root, no network).
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# shellcheck source=deploy/lib/common.sh
source "$ROOT/deploy/lib/common.sh"
# shellcheck source=deploy/lib/caddyfile.sh
source "$ROOT/deploy/lib/caddyfile.sh"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
failures=0
check() { # check DESCRIPTION FILE PATTERN: FILE must contain a line matching PATTERN (fixed string)
  grep -qF -- "$3" "$2" || { echo "FAIL $1: no line \"$3\""; failures=$((failures + 1)); }
}
render() { # render OUT MODE UPSTREAM CERT_DIR PROXY_SITE [PROXY_BIND]
  CF_MODE="$2" CF_DOMAIN=chat.example.com CF_ACME_EMAIL=ops@example.com CF_TRUSTED="127.0.0.1 10.0.0.0/8" \
    CF_UPLOAD_MB=100 CF_UPSTREAM="$3" CF_CERT_DIR="$4" CF_PROXY_SITE="$5" CF_PROXY_BIND="${6:-}" \
    caddyfile_render "$ROOT/deploy/Caddyfile.tmpl" "$1"
}

for mode in auto files internal proxy; do
  for kind in docker bare; do
    out="$tmp/$kind-$mode"
    if [[ "$kind" == docker ]]; then render "$out" "$mode" app:8080 /etc/caddy/certs :80
    else render "$out" "$mode" 127.0.0.1:8080 /etc/acme/certs :8081 127.0.0.1; fi
    if grep -n '^[^#]*__[A-Z_]*__' "$out"; then echo "FAIL $kind $mode: token left"; failures=$((failures + 1)); fi
    check "$kind $mode" "$out" "max_size 100MB"
  done
  check "docker $mode" "$tmp/docker-$mode" "reverse_proxy app:8080 {"
  check "bare $mode" "$tmp/bare-$mode" "reverse_proxy 127.0.0.1:8080 {"
done
check "docker auto" "$tmp/docker-auto" "chat.example.com {"
check "docker auto" "$tmp/docker-auto" "email ops@example.com"
check "docker files" "$tmp/docker-files" "tls /etc/caddy/certs/cert.pem /etc/caddy/certs/key.pem"
check "bare files" "$tmp/bare-files" "tls /etc/acme/certs/cert.pem /etc/acme/certs/key.pem"
check "docker internal" "$tmp/docker-internal" "tls internal"
check "docker proxy" "$tmp/docker-proxy" ":80 {"
check "docker proxy" "$tmp/docker-proxy" "trusted_proxies static 127.0.0.1 10.0.0.0/8"
check "docker proxy" "$tmp/docker-proxy" "header_up X-Forwarded-For {client_ip}"
check "bare proxy" "$tmp/bare-proxy" ":8081 {"
check "bare proxy" "$tmp/bare-proxy" "bind 127.0.0.1"
if grep -q "bind " "$tmp/docker-proxy"; then echo "FAIL docker proxy: unexpected bind"; failures=$((failures + 1)); fi

# Invalid input: an error, and the previous output stays.
echo keep >"$tmp/keep"
if render "$tmp/keep" bogus app:8080 /x :80 2>/dev/null; then echo "FAIL: TLS_MODE=bogus accepted"; failures=$((failures + 1)); fi
if CF_MODE=auto CF_UPLOAD_MB=abc CF_UPSTREAM=app:8080 caddyfile_render "$ROOT/deploy/Caddyfile.tmpl" "$tmp/keep" 2>/dev/null; then
  echo "FAIL: UPLOAD_MAX_MB=abc accepted"; failures=$((failures + 1))
fi
[[ "$(cat "$tmp/keep")" == keep ]] || { echo "FAIL: output replaced after an error"; failures=$((failures + 1)); }

# The bundled Caddy binary (bare metal) has the version of the Caddy image (Docker).
image_ver="$(sed -n 's/^CADDY_IMAGE=caddy:\([0-9.]*\)-.*/\1/p' "$ROOT/deploy/versions.env")"
bin_ver="$(sed -n 's/^CADDY_VERSION=//p' "$ROOT/deploy/versions.env")"
[[ -n "$image_ver" && "$image_ver" == "$bin_ver" ]] || { echo "FAIL: CADDY_VERSION ($bin_ver) differs from the CADDY_IMAGE tag ($image_ver) in deploy/versions.env"; failures=$((failures + 1)); }

# latest_backup: the newest timestamped directory, ignoring anything else.
mkdir -p "$tmp/b/20261201T030000Z" "$tmp/b/20261215T030000Z" "$tmp/b/other"
touch "$tmp/b/20261231T030000Z" # a file, not a backup
[[ "$(latest_backup "$tmp/b")" == 20261215T030000Z ]] || { echo "FAIL latest_backup: got \"$(latest_backup "$tmp/b")\""; failures=$((failures + 1)); }
[[ -z "$(latest_backup "$tmp/none")" ]] || { echo "FAIL latest_backup: expected nothing for a missing folder"; failures=$((failures + 1)); }

# with_db (bare metal) moves the password from DATABASE_URL into PGPASSWORD, percent-decoded.
got="$(
  printf 'DATABASE_URL=postgres://acme:p%%40ss%%2Fw@db.example.com:5432/acme?sslmode=require\n' >"$tmp/app.env"
  # shellcheck source=deploy/bare/lib.sh
  APP_NAME=acme source "$ROOT/deploy/bare/lib.sh"
  ENV_FILE="$tmp/app.env"
  with_db sh -c 'printf "%s|%s" "$PGPASSWORD" "$1"' sh
)"
[[ "$got" == "p@ss/w|--dbname=postgres://acme@db.example.com:5432/acme?sslmode=require" ]] \
  || { echo "FAIL with_db: got \"$got\""; failures=$((failures + 1)); }

[[ "$failures" == 0 ]] || { echo "$failures failure(s)"; exit 1; }
echo "deploy helpers: ok"
