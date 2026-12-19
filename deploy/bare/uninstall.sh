#!/usr/bin/env bash
# Stop and remove the services, the program files and the <name>-app command. By default the data
# (/var/lib/<name>, /var/lib/<name>-caddy), the settings (/etc/<name>), the backups, the database and
# the system users are KEPT.
#
# Usage: /opt/<name>/current/deploy/bare/uninstall.sh [--purge-data]     (as root)
#   --purge-data  also delete the uploaded files, Caddy's certificates, /etc/<name> and, if install.sh
#                 created it, the local database and its role. Irreversible; you must type your domain
#                 name to confirm. Backups in /var/backups/<name> are still kept.
set -euo pipefail
# shellcheck source=deploy/bare/lib.sh
source "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/lib.sh"

purge=0
case "${1:-}" in
  "") ;;
  --purge-data) purge=1 ;;
  *) die "unknown argument: $1" ;;
esac
require_root
require_installed

confirm "Stop and remove the services and program files of \"$NAME\"?" || die "aborted"
if [[ "$purge" == "1" ]]; then
  domain="$(env_get APP_DOMAIN)"
  [[ -n "$domain" ]] || die "APP_DOMAIN is empty in $ENV_FILE; refusing to purge without a confirmation word"
  warn "ALL data will be deleted: uploaded files, certificates, settings$(db_local && echo ", the database '$(db_name)'")."
  warn "Backups in $BACKUP_DIR are kept."
  confirm_typed "$domain" "Type the domain name ($domain) to delete all data:" || die "aborted"
fi

# Read everything needed from app.env before it may be deleted.
local_db=0; db_local && local_db=1
db="$(db_name)"

systemctl disable --now "$CADDY_UNIT" "$APP_UNIT" 2>/dev/null || true
rm -f "/etc/systemd/system/$APP_UNIT" "/etc/systemd/system/$CADDY_UNIT" "$WRAPPER"
systemctl daemon-reload
# This script lives in $OPT: bash keeps it open, so removing the directory under it is safe.
rm -rf -- "$OPT"

if [[ "$purge" == "1" ]]; then
  if [[ "$local_db" == 1 && "$db" =~ ^[A-Za-z0-9_]+$ ]]; then
    as_postgres psql -Xq -d postgres -c "DROP DATABASE IF EXISTS \"$db\" WITH (FORCE)" -c "DROP ROLE IF EXISTS \"$NAME\"" \
      || warn "could not drop the database; drop '$db' and role '$NAME' yourself"
  fi
  rm -rf -- "$DATA" "$CADDY_HOME" "$ETC"
  userdel "$SVC_USER" 2>/dev/null || true
  userdel "$CADDY_USER" 2>/dev/null || true
  ok "removed, including all data (backups in $BACKUP_DIR are kept; PostgreSQL itself stays installed)"
else
  ok "services and program files removed; data, settings, database, backups and users are untouched"
fi
