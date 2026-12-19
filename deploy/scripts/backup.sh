#!/usr/bin/env bash
# Back up the database and the uploaded files (local storage driver). Output: backups/<UTC timestamp>/ (override the root with BACKUP_DIR).
#
# Usage: deploy/scripts/backup.sh [--quiet]
#
# Nothing is sent anywhere. Copy backups off this server yourself (off-site copies are your responsibility).
set -euo pipefail
# shellcheck source=deploy/scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

QUIET=0
[[ "${1:-}" == "--quiet" ]] && QUIET=1
say() { [[ "$QUIET" == "1" ]] || info "$@"; }

require_env_file
have docker || die "docker is not installed"

pg_user="$(env_get POSTGRES_USER)"; pg_user="${pg_user:-app}"
pg_db="$(env_get POSTGRES_DB)"; pg_db="${pg_db:-app}"
driver="$(env_get STORAGE_DRIVER)"; driver="${driver:-local}"
keep_days="$(env_get BACKUP_KEEP_DAYS)"; keep_days="${keep_days:-7}"
[[ "$keep_days" =~ ^[0-9]+$ ]] || die "BACKUP_KEEP_DAYS must be a number"

ts="$(date -u +%Y%m%dT%H%M%SZ)"
dest="$BACKUP_DIR/$ts"
mkdir -p "$dest"
chmod 700 "$BACKUP_DIR" "$dest"

# Remove the half-written backup if anything fails.
cleanup_on_error() { warn "backup failed; removing incomplete $dest"; [[ -n "${dest:-}" && "$dest" == "$BACKUP_DIR"/20* ]] && rm -rf -- "$dest"; }
trap cleanup_on_error ERR

say "== Database dump (custom format)"
compose exec -T postgres pg_dump -U "$pg_user" -d "$pg_db" -Fc >"$dest/db.dump"
[[ -s "$dest/db.dump" ]] || die "database dump is empty"

if [[ "$driver" == "local" ]]; then
  say "== Files (local storage volume)"
  vol="$(files_volume)"
  # The postgres image is already present and ships busybox tar; the volume is mounted read-only.
  # The archive comes out on stdout, so the file belongs to whoever runs this script (on Linux, a file
  # the container wrote would belong to root, and the chmod below would fail).
  pg_image="$(awk -F= '$1=="POSTGRES_IMAGE"{print $2}' "$ROOT/deploy/versions.env")"
  docker run --rm -v "$vol":/src:ro "$pg_image" tar -C /src -czf - . >"$dest/files.tar.gz"
  [[ -s "$dest/files.tar.gz" ]] || die "files archive is empty"
else
  warn "STORAGE_DRIVER=$driver: files are not included. Back up your object storage with the storage provider's own tools."
fi
# Storage added in the admin console lives outside this server: say so explicitly.
s3_count="$(compose exec -T postgres psql -U "$pg_user" -d "$pg_db" -Atc \
  "SELECT count(*) FROM storage_backends WHERE driver='s3' AND source='admin'" 2>/dev/null || echo 0)"
if [[ "${s3_count:-0}" =~ ^[1-9] ]]; then
  warn "$s3_count S3-compatible storage(s) configured in the admin console: files stored there are NOT included. Back them up with the storage provider's own tools (e.g. versioning or replication)."
fi

echo "(.env is NOT included: keep your own safe copy; APP_ENCRYPTION_KEY is needed to restore.)"
{
  echo "created_utc=$ts"
  echo "storage_driver=$driver"
} >"$dest/MANIFEST"
chmod 600 "$dest"/*
trap - ERR

# Rotation: delete backup directories older than BACKUP_KEEP_DAYS days (only our own timestamped ones).
if [[ "$keep_days" -gt 0 ]]; then
  find "$BACKUP_DIR" -mindepth 1 -maxdepth 1 -type d -name '20??????T??????Z' -mtime +"$keep_days" -exec rm -rf -- {} +
fi

ok "backup written to $dest"
