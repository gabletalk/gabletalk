#!/usr/bin/env bash
# Restore a backup made by backup.sh, on this bare-metal installation or by the Docker installation's
# backup.sh (same format). Command-line only, destructive: it REPLACES the current database (and the
# uploaded files, for the local storage driver).
#
# Usage: <release>/deploy/bare/restore.sh <backup-directory>     (as root)
#
# On a new server: install the same version first, then put your saved APP_ENCRYPTION_KEY into
# /etc/<name>/app.env (replacing the generated one) BEFORE running this script.
set -euo pipefail
# shellcheck source=deploy/bare/lib.sh
source "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/lib.sh"

src="${1:-}"
[[ -n "$src" ]] || die "usage: restore.sh <backup-directory>"
[[ -d "$src" ]] || die "not a directory: $src"
src="$(cd "$src" && pwd)"
[[ -s "$src/db.dump" && -f "$src/MANIFEST" ]] || die "$src is not a valid backup (db.dump or MANIFEST missing)"

require_root
require_installed
have pg_restore || die "pg_restore is required (Debian/Ubuntu: apt install postgresql-client)"
driver="$(env_get STORAGE_DRIVER)"; driver="${driver:-local}"
domain="$(env_get APP_DOMAIN)"
db="$(db_name)"
[[ "$db" =~ ^[A-Za-z0-9_]+$ ]] || die "the database name in DATABASE_URL contains unexpected characters"

manifest_get() { awk -F= -v k="$1" '$1==k{print $2}' "$src/MANIFEST"; }
warn "Make sure $ENV_FILE holds the same APP_ENCRYPTION_KEY as when the backup was made."

info "This will REPLACE the database '$db'$([[ "$driver" == "local" && -f "$src/files.tar.gz" ]] && echo " and all uploaded files") with the backup from $(manifest_get created_utc)."
info "A safety backup of the current state is taken first."
[[ -n "$domain" ]] || die "APP_DOMAIN is empty in $ENV_FILE"
confirm_typed "$domain" "Type the domain name ($domain) to continue:" || die "aborted"

info "== Safety backup of the current state"
if with_db psql -XAtqc 'SELECT 1' >/dev/null 2>&1; then
  "$BARE_DIR/backup.sh" --quiet
else
  warn "The database is not reachable; skipping the safety backup."
  confirm "Continue without a safety backup?" || die "aborted"
fi

info "== Stopping the services"
systemctl stop "$CADDY_UNIT" "$APP_UNIT"

info "== Restoring the database"
role="$(env_get DATABASE_URL | sed -E 's#^postgres(ql)?://([^:@/]+).*#\2#')"
if db_local; then
  # The local database: re-create it, then restore as the superuser with the app's role as owner.
  as_postgres psql -Xq -v ON_ERROR_STOP=1 -d postgres \
    -c "DROP DATABASE IF EXISTS \"$db\" WITH (FORCE)" -c "CREATE DATABASE \"$db\" OWNER \"$role\""
  as_postgres pg_restore -d "$db" --no-owner --role="$role" --exit-on-error <"$src/db.dump"
else
  # A database you provided: empty its public schema (the app keeps everything there), then restore.
  warn "Every table in the public schema of '$db' is dropped first."
  with_db psql -Xq -v ON_ERROR_STOP=1 -c 'DROP SCHEMA public CASCADE' -c 'CREATE SCHEMA public' \
    || die "could not empty the database; ask your database administrator to re-create '$db' (owned by $role), then run this again"
  # --no-comments: comments on extensions can only be set by their owner, which this role may not be.
  with_db pg_restore --no-owner --no-comments --exit-on-error <"$src/db.dump"
fi
ok "database restored"

if [[ "$driver" == "local" && -f "$src/files.tar.gz" ]]; then
  info "== Restoring files"
  find "$FILES" -mindepth 1 -delete
  tar -C "$FILES" --no-same-owner -xzf "$src/files.tar.gz"
  chown -R "$SVC_USER:$SVC_USER" "$FILES"
  ok "files restored"
fi

info "== Applying migrations and starting"
run_app migrate
systemctl start "$APP_UNIT"
if wait_ready 60; then
  systemctl start "$CADDY_UNIT"
  ok "restore complete; the app is ready"
else
  systemctl start "$CADDY_UNIT"
  die "the app did not become ready; run $BARE_DIR/doctor.sh"
fi
