#!/usr/bin/env bash
# shellcheck disable=SC2015 # "check && pass || fail" is intended: pass, fail and note always succeed.
# Diagnose an installation. Read-only. Output is redacted (emails, IP addresses, tokens, secrets)
# so it is safe to paste to support.
#
# Usage: deploy/scripts/doctor.sh 
# Exit code: 0 = no failures (warnings allowed), 1 = at least one failure.
set -euo pipefail
# shellcheck source=deploy/scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"


FAILS=0
pass() { printf '[PASS] %s\n' "$*"; }
fail() { printf '[FAIL] %s\n' "$*"; FAILS=$((FAILS + 1)); }
note() { printf '[WARN] %s\n' "$*"; }

run_checks() {
  info "== Environment"
  if have docker && docker info >/dev/null 2>&1; then pass "docker daemon reachable ($(docker version --format '{{.Server.Version}}' 2>/dev/null))"; else fail "docker is not installed or not reachable"; return; fi
  docker compose version >/dev/null 2>&1 && pass "docker compose plugin present" || fail "docker compose plugin missing"
  if [[ ! -f "$ENV_FILE" ]]; then fail ".env not found; run install.sh"; return; fi

  perms="$(stat -c '%a' "$ENV_FILE" 2>/dev/null || stat -f '%Lp' "$ENV_FILE")"
  [[ "$perms" == "600" ]] && pass ".env permissions are 600" || fail ".env permissions are $perms (should be 600: chmod 600 .env)"
  mode="$(tls_mode)"
  [[ "$mode" =~ ^(auto|files|internal|proxy)$ ]] && pass "TLS_MODE is $mode" || fail "TLS_MODE is \"$mode\" (must be auto, files, internal or proxy)"
  keys="APP_DOMAIN POSTGRES_PASSWORD DATABASE_URL APP_ENCRYPTION_KEY SESSION_SECRET"
  [[ "$mode" == auto ]] && keys="$keys ACME_EMAIL"
  [[ "$mode" == proxy ]] && keys="$keys TRUSTED_PROXIES"
  for k in $keys; do
    [[ -n "$(env_get "$k")" ]] && pass "$k is set" || fail "$k is empty"
  done
  [[ -z "$(env_get SMTP_HOST)" ]] && note "SMTP is not configured: email features are off (not an error)"

  info "== Containers"
  compose ps || fail "could not list containers"
  for svc in postgres app caddy; do
    state="$(compose ps --format '{{.State}}' "$svc" 2>/dev/null | head -1 || true)"
    [[ "$state" == "running" ]] && pass "$svc is running" || fail "$svc is not running (state: ${state:-none})"
  done

  info "== App health"
  if compose exec -T caddy wget -q -O /dev/null http://app:8080/healthz 2>/dev/null; then pass "/healthz"; else fail "/healthz not answering"; fi
  if compose exec -T caddy wget -q -O /dev/null http://app:8080/readyz 2>/dev/null; then pass "/readyz (database and storage usable)"; else fail "/readyz not ready"; fi

  info "== PostgreSQL"
  u="$(env_get POSTGRES_USER)"; d="$(env_get POSTGRES_DB)"
  if compose exec -T postgres pg_isready -U "${u:-app}" -d "${d:-app}" >/dev/null 2>&1; then pass "accepting connections"; else fail "not accepting connections"; fi
  mig="$(compose exec -T postgres psql -U "${u:-app}" -d "${d:-app}" -Atc 'select version, dirty from schema_migrations' 2>/dev/null || true)"
  if [[ -n "$mig" ]]; then
    if [[ "$mig" == *"|t" ]]; then fail "migration state is DIRTY ($mig): a migration failed half-way; restore from backup or ask support"; else pass "migration version $mig"; fi
  else note "could not read schema_migrations (not migrated yet, or the table has a different name)"; fi

  info "== Storage"
  driver="$(env_get STORAGE_DRIVER)"; driver="${driver:-local}"
  if [[ "$driver" == "local" ]]; then
    pg_image="$(awk -F= '$1=="POSTGRES_IMAGE"{print $2}' "$ROOT/deploy/versions.env")"
    # Probe only an existing volume: "docker run -v" would silently create an empty one.
    if ! docker volume inspect "$(files_volume)" >/dev/null 2>&1; then
      fail "file volume $(files_volume) not found (has the app been started with this project name?)"
    elif docker run --rm --user 65532:65532 -v "$(files_volume)":/d "$pg_image" sh -c 'touch /d/.doctor && rm /d/.doctor' >/dev/null 2>&1; then
      pass "local file volume is writable by the app user"
    else fail "local file volume is not writable by uid 65532"; fi
  else
    pass "storage driver is $driver (reachability is covered by /readyz)"
  fi

  info "== Disk"
  avail_kb="$(df -Pk "$ROOT" | awk 'NR==2{print $4}')"
  pct="$(df -Pk "$ROOT" | awk 'NR==2{gsub("%","",$5); print $5}')"
  [[ "$avail_kb" -gt 5242880 ]] && pass "free space $((avail_kb / 1024 / 1024)) GB (${pct}% used)" || fail "less than 5 GB free (${pct}% used)"

  info "== Network and certificate"
  domain="$(env_get APP_DOMAIN)"
  if [[ -n "$domain" ]]; then
    resolved=""
    if have dig; then resolved="$(dig +short A "$domain" | tr '\n' ' ')"
    elif have getent; then resolved="$(getent hosts "$domain" | awk '{print $1}' | tr '\n' ' ')"
    elif have host; then resolved="$(host "$domain" | awk '/has address/{print $4}' | tr '\n' ' ')"; fi
    [[ -n "${resolved// /}" ]] && pass "$domain resolves to $resolved" || note "$domain does not resolve from this server (DNS not set up yet, or only on your internal DNS?)"
  fi
  if [[ "$mode" == files ]]; then
    if problems="$(cert_check)"; then pass "deploy/certs/cert.pem and key.pem match each other and $domain"; else while read -r l; do fail "$l"; done <<<"$problems"; fi
  fi
  if [[ "$mode" == internal ]]; then
    root="$(compose exec -T caddy cat /data/caddy/pki/authorities/local/root.crt 2>/dev/null || true)"
    if [[ -n "$root" ]]; then
      pass "internal root certificate $(openssl x509 -noout -fingerprint -sha256 <<<"$root" | cut -d= -f2)"
      if [[ ! -f "$CERT_DIR/internal-root.crt" ]] || ! cmp -s <(printf '%s\n' "$root") "$CERT_DIR/internal-root.crt"; then
        note "deploy/certs/internal-root.crt is missing or old; re-run deploy/scripts/install.sh to export it"
      fi
    else fail "Caddy has not created its certificate authority yet (is caddy running?)"; fi
  fi
  if [[ "$mode" == proxy ]]; then
    p="$(env_get HTTP_PUBLISH)"; p="${p:-80}"
    if have curl; then
      host="${p%:*}"; [[ "$host" == "$p" || "$host" == "0.0.0.0" ]] && host=127.0.0.1
      code="$(curl -s -o /dev/null -w '%{http_code}' -H "Host: $domain" "http://$host:${p##*:}/healthz" || true)"
      [[ "$code" == 200 ]] && pass "Caddy answers plain HTTP on $p for your gateway" || fail "no answer on http://$host:${p##*:}/healthz (HTTP_PUBLISH=$p, got ${code:-nothing})"
    fi
    [[ "$(env_get TRUSTED_PROXIES)" == *private_ranges* ]] && note "TRUSTED_PROXIES includes private_ranges: clients with private addresses are then taken for proxies, and many people share one address in rate limits and the audit log; list your gateway's own addresses instead"
    note "TLS_MODE=proxy: certificates are your gateway's job; this server only checks the HTTP side"
  elif have openssl && [[ -n "$domain" ]]; then
    p="$(env_get HTTPS_PUBLISH)"; p="${p:-443}"; host="${p%:*}"; [[ "$host" == "$p" || "$host" == "0.0.0.0" ]] && host=127.0.0.1
    # Connect here (not through DNS), asking for the domain's certificate.
    end="$(echo | openssl s_client -connect "$host:${p##*:}" -servername "$domain" 2>/dev/null | openssl x509 -noout -enddate 2>/dev/null | cut -d= -f2 || true)"
    if [[ -n "$end" ]]; then
      pass "certificate served for $domain is valid until $end"
      if end_s="$(date -d "$end" +%s 2>/dev/null || date -j -f '%b %e %T %Y %Z' "$end" +%s 2>/dev/null)"; then
        days=$(( (end_s - $(date +%s)) / 86400 ))
        case "$mode" in
          auto) [[ "$days" -lt 14 ]] && note "certificate expires in $days days (Caddy renews automatically; check that port 80 is reachable from the internet)" ;;
          files) [[ "$days" -lt 30 ]] && note "certificate expires in $days days: Caddy does not renew your own certificate; replace deploy/certs/*.pem and restart caddy" ;;
        esac
      fi
    else note "could not read a certificate on port ${p##*:} for $domain (not issued yet, or Caddy is not running)"; fi
  fi
  for p in "$(v="$(env_get HTTP_PUBLISH)"; echo "${v:-80}")" "$(v="$(env_get HTTPS_PUBLISH)"; echo "${v:-443}")"; do
    p="${p##*:}"
    if have ss && grep -Eq "[:.]$p\$" < <(ss -ltn 2>/dev/null | awk '{print $4}'); then pass "port $p is listening"
    elif have ss; then note "port $p is not listening on this host"; fi
  done

  # Checks shipped with optional modules: deploy/scripts/doctor-*.sh, sourced here so they can
  # use pass, fail and note.
  for ext in "$SCRIPT_DIR"/doctor-*.sh; do
    [[ -f "$ext" ]] || continue
    # shellcheck disable=SC1090
    source "$ext"
  done

  info "== Recent app log lines (errors only)"
  compose logs --no-color --tail 200 app 2>/dev/null | grep -i -E 'error|panic|fatal' | tail -10 || info "(none)"

  info ""
  if [[ "$FAILS" -eq 0 ]]; then info "Result: no failures."; else info "Result: $FAILS failure(s)."; fi
  [[ "$FAILS" -eq 0 ]]
}

rc=0
run_checks 2>&1 | redact || rc="${PIPESTATUS[0]}"
exit "$rc"
