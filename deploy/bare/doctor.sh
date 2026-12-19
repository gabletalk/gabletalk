#!/usr/bin/env bash
# shellcheck disable=SC2015 # "check && pass || fail" is intended: pass, fail and note always succeed.
# Diagnose a bare-metal installation. Read-only. Output is redacted (emails, IP addresses, tokens,
# secrets) so it is safe to paste to support.
#
# Usage: /opt/<name>/current/deploy/bare/doctor.sh     (as root)
# Exit code: 0 = no failures (warnings allowed), 1 = at least one failure.
set -euo pipefail
# shellcheck source=deploy/bare/lib.sh
source "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/lib.sh"

FAILS=0
pass() { printf '[PASS] %s\n' "$*"; }
fail() { printf '[FAIL] %s\n' "$*"; FAILS=$((FAILS + 1)); }
note() { printf '[WARN] %s\n' "$*"; }

run_checks() {
  info "== Environment"
  [[ "$(id -u)" == 0 ]] || { fail "run doctor.sh as root"; return; }
  have systemctl && [[ -d /run/systemd/system ]] && pass "systemd is running" || { fail "systemd is not running"; return; }
  if [[ ! -f "$ENV_FILE" ]]; then fail "$ENV_FILE not found; run install.sh"; return; fi
  info "installation \"$NAME\", version $(release_version "$(readlink -f "$OPT/current" 2>/dev/null || echo "$REL")")"
  perms="$(stat -c '%a %U' "$ENV_FILE")"
  [[ "$perms" == "600 root" ]] && pass "$ENV_FILE is mode 600, owned by root" || fail "$ENV_FILE is \"$perms\" (should be 600 root: chown root: $ENV_FILE && chmod 600 $ENV_FILE)"
  mode="$(tls_mode)"
  [[ "$mode" =~ ^(auto|files|internal|proxy)$ ]] && pass "TLS_MODE is $mode" || fail "TLS_MODE is \"$mode\" (must be auto, files, internal or proxy)"
  keys="APP_DOMAIN DATABASE_URL APP_ENCRYPTION_KEY SESSION_SECRET STORAGE_LOCAL_PATH"
  [[ "$mode" == auto ]] && keys="$keys ACME_EMAIL"
  [[ "$mode" == proxy ]] && keys="$keys TRUSTED_PROXIES"
  for k in $keys; do
    [[ -n "$(env_get "$k")" ]] && pass "$k is set" || fail "$k is empty"
  done
  [[ "$(app_addr)" == 127.0.0.1:* ]] && pass "the app listens on 127.0.0.1 only" || fail "HTTP_ADDR is $(app_addr): it must be 127.0.0.1:<port>"
  [[ -z "$(env_get SMTP_HOST)" ]] && note "SMTP is not configured: email features are off (not an error)"
  [[ -L "$OPT/current" && -x "$OPT/current/app" ]] && pass "$OPT/current -> $(readlink "$OPT/current")" || fail "$OPT/current is missing or has no app"

  info "== Services"
  for u in "$APP_UNIT" "$CADDY_UNIT"; do
    state="$(systemctl is-active "$u" 2>/dev/null || true)"
    [[ "$state" == active ]] && pass "$u is active" || fail "$u is ${state:-unknown} (journalctl -u $u)"
    [[ "$(systemctl is-enabled "$u" 2>/dev/null || true)" == enabled ]] || note "$u is not enabled: it will not start after a reboot (systemctl enable $u)"
  done

  info "== App health"
  if curl -fsS -o /dev/null --max-time 5 "http://$(app_addr)/healthz"; then pass "/healthz"; else fail "/healthz not answering"; fi
  if curl -fsS -o /dev/null --max-time 5 "http://$(app_addr)/readyz"; then pass "/readyz (database and storage usable)"; else fail "/readyz not ready"; fi

  info "== PostgreSQL"
  if ! have psql; then fail "psql not installed (Debian/Ubuntu: apt install postgresql-client)"
  elif ver="$(with_db psql -XAtqc 'SHOW server_version_num' 2>/dev/null)"; then
    pass "accepting connections (server version $((ver / 10000)))"
    [[ "$ver" -ge 160000 ]] || note "PostgreSQL $((ver / 10000)) is older than the tested version 16"
    if have pg_dump; then
      cv="$(pg_dump --version | grep -oE '[0-9]+' | head -1)"
      [[ "$cv" -ge "$((ver / 10000))" ]] && pass "pg_dump $cv can back up this server" || fail "pg_dump $cv is older than the server ($((ver / 10000))): backup.sh will fail; install a newer postgresql-client"
    else fail "pg_dump not installed: backup.sh will fail"; fi
    mig="$(with_db psql -XAtqc 'select version, dirty from schema_migrations' 2>/dev/null || true)"
    if [[ -n "$mig" ]]; then
      if [[ "$mig" == *"|t" ]]; then fail "migration state is DIRTY ($mig): a migration failed half-way; restore from backup or ask support"; else pass "migration version $mig"; fi
    else note "could not read schema_migrations (not migrated yet?)"; fi
  else fail "cannot connect with DATABASE_URL"; fi

  info "== Storage"
  driver="$(env_get STORAGE_DRIVER)"; driver="${driver:-local}"
  if [[ "$driver" == "local" ]]; then
    path="$(env_get STORAGE_LOCAL_PATH)"
    if [[ -d "$path" ]] && runuser -u "$SVC_USER" -- sh -c 'touch "$1/.doctor" && rm "$1/.doctor"' sh "$path" 2>/dev/null; then
      pass "$path is writable by $SVC_USER"
    else fail "$path is missing or not writable by $SVC_USER (chown -R $SVC_USER: $path)"; fi
  else
    pass "storage driver is $driver (reachability is covered by /readyz)"
  fi

  info "== Disk"
  for d in "$DATA" "$BACKUP_DIR"; do
    [[ -d "$d" ]] || continue
    avail_kb="$(df -Pk "$d" | awk 'NR==2{print $4}')"
    pct="$(df -Pk "$d" | awk 'NR==2{gsub("%","",$5); print $5}')"
    [[ "$avail_kb" -gt 5242880 ]] && pass "$d: free space $((avail_kb / 1024 / 1024)) GB (${pct}% used)" || fail "$d: less than 5 GB free (${pct}% used)"
  done
  last="$(latest_backup "$BACKUP_DIR")"
  [[ -n "$last" ]] && pass "latest backup: $last" || note "no backup in $BACKUP_DIR yet (schedule backup.sh)"

  info "== Network and certificate"
  domain="$(env_get APP_DOMAIN)"
  if [[ -n "$domain" ]]; then
    resolved="$(getent hosts "$domain" 2>/dev/null | awk '{print $1}' | tr '\n' ' ' || true)"
    [[ -n "${resolved// /}" ]] && pass "$domain resolves to $resolved" || note "$domain does not resolve from this server (DNS not set up yet, or only on your internal DNS?)"
  fi
  if [[ "$mode" == files ]]; then
    if problems="$(cert_check)"; then pass "$CERT_DIR/cert.pem and key.pem match each other and $domain"; else while read -r l; do fail "$l"; done <<<"$problems"; fi
  fi
  if [[ "$mode" == internal ]]; then
    if [[ -s "$CADDY_ROOT_CRT" ]]; then
      pass "internal root certificate $(openssl x509 -in "$CADDY_ROOT_CRT" -noout -fingerprint -sha256 | cut -d= -f2)"
      cmp -s "$CADDY_ROOT_CRT" "$CERT_DIR/internal-root.crt" || note "$CERT_DIR/internal-root.crt is missing or old; re-run install.sh to export it"
    else fail "Caddy has not created its certificate authority yet (is $CADDY_UNIT running?)"; fi
  fi
  if [[ "$mode" == proxy ]]; then
    p="$(http_publish)"; host="${p%:*}"; [[ "$host" == "$p" || "$host" == "0.0.0.0" ]] && host=127.0.0.1
    code="$(curl -s -o /dev/null -w '%{http_code}' -H "Host: $domain" "http://$host:${p##*:}/healthz" || true)"
    [[ "$code" == 200 ]] && pass "Caddy answers plain HTTP on $p for your gateway" || fail "no answer on http://$host:${p##*:}/healthz (HTTP_PUBLISH=$p, got ${code:-nothing})"
    [[ "$(env_get TRUSTED_PROXIES)" == *private_ranges* ]] && note "TRUSTED_PROXIES includes private_ranges: clients with private addresses are then taken for proxies; list your gateway's own addresses instead"
    note "TLS_MODE=proxy: certificates are your gateway's job; this server only checks the HTTP side"
    ports="${p##*:}"
  elif [[ -n "$domain" ]]; then
    end="$(echo | openssl s_client -connect 127.0.0.1:443 -servername "$domain" 2>/dev/null | openssl x509 -noout -enddate 2>/dev/null | cut -d= -f2 || true)"
    if [[ -n "$end" ]]; then
      pass "certificate served for $domain is valid until $end"
      days=$(( ($(date -d "$end" +%s) - $(date +%s)) / 86400 ))
      case "$mode" in
        auto) [[ "$days" -lt 14 ]] && note "certificate expires in $days days (Caddy renews automatically; check that port 80 is reachable from the internet)" ;;
        files) [[ "$days" -lt 30 ]] && note "certificate expires in $days days: Caddy does not renew your own certificate; replace $CERT_DIR/*.pem and systemctl restart $CADDY_UNIT" ;;
      esac
    else note "could not read a certificate on port 443 for $domain (not issued yet, or Caddy is not running)"; fi
    ports="80 443"
  fi
  for p in ${ports:-}; do
    grep -Eq "[:.]$p\$" < <(ss -ltn 2>/dev/null | awk '{print $4}') && pass "port $p is listening" || note "port $p is not listening on this host"
  done

  # Checks shipped with optional modules: deploy/bare/doctor-*.sh, sourced here so they can use
  # pass, fail, note, info and run_app.
  for ext in "$BARE_DIR"/doctor-*.sh; do
    [[ -f "$ext" ]] || continue
    # shellcheck disable=SC1090
    source "$ext"
  done

  info "== Recent app log lines (errors only)"
  journalctl -u "$APP_UNIT" -n 200 --no-pager -o cat 2>/dev/null | grep -i -E 'error|panic|fatal' | tail -10 || info "(none)"

  info ""
  if [[ "$FAILS" -eq 0 ]]; then info "Result: no failures."; else info "Result: $FAILS failure(s)."; fi
  [[ "$FAILS" -eq 0 ]]
}

rc=0
run_checks 2>&1 | redact || rc="${PIPESTATUS[0]}"
exit "$rc"
