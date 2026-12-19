#!/usr/bin/env bash
# Restore a backup made by backup.sh. Command-line only, destructive: it REPLACES the current
# database (and uploaded files, for the local storage driver).
#
# Usage: deploy/scripts/restore.sh <backup-directory>
#
# To restore on a new machine: install the same version, then place your saved .env (with the same
# APP_ENCRYPTION_KEY) in the repository root BEFORE running this script.
set -euo pipefail
# shellcheck source=deploy/scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

src="${1:-}"
[[ -n "$src" ]] || die "usage: restore.sh <backup-directory>"
[[ -d "$src" ]] || die "not a directory: $src"
src="$(cd "$src" && pwd)"
[[ -s "$src/db.dump" && -f "$src/MANIFEST" ]] || die "$src is not a valid backup (db.dump or MANIFEST missing)"

require_env_file
have docker || die "docker is not installed"

pg_user="$(env_get POSTGRES_USER)"; pg_user="${pg_user:-app}"
pg_db="$(env_get POSTGRES_DB)"; pg_db="${pg_db:-app}"
driver="$(env_get STORAGE_DRIVER)"; driver="${driver:-local}"
domain="$(env_get APP_DOMAIN)"
[[ "$pg_db" =~ ^[A-Za-z0-9_]+$ ]] || die "POSTGRES_DB contains unexpected characters"

manifest_get() { awk -F= -v k="$1" '$1==k{print $2}' "$src/MANIFEST"; }
warn "Make sure .env holds the same APP_ENCRYPTION_KEY as when the backup was made."

info "This will REPLACE the database '$pg_db'$([[ "$driver" == "local" && -f "$src/files.tar.gz" ]] && echo " and all uploaded files") with the backup from $(manifest_get created_utc)."
info "A safety backup of the current state is taken first."
[[ -n "$domain" ]] || die "APP_DOMAIN is empty in .env"
confirm_typed "$domain" "Type the domain name ($domain) to continue:" || die "aborted"

info "== Safety backup of the current state"
if grep -q postgres < <(compose ps --status running 2>/dev/null); then
  "$SCRIPT_DIR/backup.sh" --quiet
else
  warn "PostgreSQL is not running; skipping the safety backup."
  confirm "Continue without a safety backup?" || die "aborted"
fi

info "== Stopping app and caddy"
compose stop app caddy || true
compose up -d --wait postgres

info "== Restoring the database"
compose exec -T postgres psql -U "$pg_user" -d postgres -v ON_ERROR_STOP=1 \
  -c "DROP DATABASE IF EXISTS \"$pg_db\" WITH (FORCE)" -c "CREATE DATABASE \"$pg_db\""
compose exec -T postgres pg_restore -U "$pg_user" -d "$pg_db" --no-owner --exit-on-error <"$src/db.dump"
ok "database restored"

if [[ "$driver" == "local" && -f "$src/files.tar.gz" ]]; then
  info "== Restoring files"
  vol="$(files_volume)"
  pg_image="$(awk -F= '$1=="POSTGRES_IMAGE"{print $2}' "$ROOT/deploy/versions.env")"
  # Runs as root inside a throw-away container so that file ownership (uid 65532) is preserved.
  docker run --rm -v "$vol":/dst -v "$src":/in:ro "$pg_image" \
    sh -c 'find /dst -mindepth 1 -delete && tar -C /dst -xzf /in/files.tar.gz'
  ok "files restored"
fi

info "== Applying migrations and starting"
compose run --rm --no-deps app migrate
compose up -d
if wait_ready 60; then ok "restore complete; the app is ready"; else
  die "the app did not become ready; run deploy/scripts/doctor.sh"
fi
