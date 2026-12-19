#!/usr/bin/env bash
# Stop and remove the containers. By default the data volumes, .env and backups/ are KEPT.
#
# Usage: deploy/scripts/uninstall.sh [--purge-data]
#   --purge-data  also delete the Docker volumes (database, uploaded files, certificates).
#                 This is irreversible; you must type your domain name to confirm.
set -euo pipefail
# shellcheck source=deploy/scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

purge=0
case "${1:-}" in
  "") ;;
  --purge-data) purge=1 ;;
  *) die "unknown argument: $1" ;;
esac

require_env_file
have docker || die "docker is not installed"

confirm "Stop and remove the containers of this installation?" || die "aborted"
if [[ "$purge" == "1" ]]; then
  domain="$(env_get APP_DOMAIN)"
  [[ -n "$domain" ]] || die "APP_DOMAIN is empty in .env; refusing to purge without a confirmation word"
  warn "ALL data volumes will be deleted: database, uploaded files, certificates."
  warn "Backups in $BACKUP_DIR and $ENV_FILE are kept."
  confirm_typed "$domain" "Type the domain name ($domain) to delete all data:" || die "aborted"
  compose --profile s3 down --volumes --remove-orphans
  ok "containers and data volumes removed"
else
  compose --profile s3 down --remove-orphans
  ok "containers removed; data volumes, .env and backups are untouched"
fi
