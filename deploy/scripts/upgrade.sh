#!/usr/bin/env bash
# Upgrade to a new release.
#
# Usage: deploy/scripts/upgrade.sh <version>
#
# Procedure:
#   1. Unpack the new release over this directory (it brings the new deploy/versions.env with the
#      new image digests, and CHANGELOG.md). Keep your .env and backups/.
#   2. Run this script with the new version number, e.g. 1.2.0.
# The script shows the "Breaking changes" notes for that version, takes a backup, pulls (or builds)
# the new app image, applies the database migrations and restarts. Migrations only move forward,
# so rolling back means restoring the backup taken here (the script prints the exact command).
set -euo pipefail
# shellcheck source=deploy/scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

version="${1:-}"
[[ "$version" =~ ^[0-9A-Za-z][0-9A-Za-z._-]*$ ]] || die "usage: upgrade.sh <version>   (e.g. 1.2.0)"
require_env_file
have docker || die "docker is not installed"

# 1. Breaking-change notice from CHANGELOG.md ("## <version>" section, "### Breaking changes" subsection).
changelog="$ROOT/CHANGELOG.md"
if [[ -f "$changelog" ]]; then
  notes="$(awk -v v="$version" '
    /^## / { insec = (index($0, "## " v) == 1 || index($0, "## [" v) == 1); inbrk = 0; next }
    insec && /^### / { inbrk = (tolower($0) ~ /breaking/); next }
    insec && inbrk { print }
  ' "$changelog")"
  if ! grep -q -E "^## \[?${version//./\\.}" "$changelog"; then
    warn "CHANGELOG.md has no entry for $version. Did you unpack the right release?"
    confirm "Continue anyway?" || die "aborted"
  elif [[ -n "${notes//[[:space:]]/}" ]]; then
    info "Breaking changes in $version:"
    printf '%s\n' "$notes"
    confirm "I have read the breaking changes and want to continue" || die "aborted"
  else
    ok "no breaking changes listed for $version"
  fi
else
  warn "CHANGELOG.md not found; cannot show breaking changes."
  confirm "Continue anyway?" || die "aborted"
fi
# Changelogs of optional parts (CHANGELOG-*.md): their breaking changes for this version, if any.
for extra in "$ROOT"/CHANGELOG-*.md; do
  [[ -f "$extra" ]] || continue
  notes="$(awk -v v="$version" '
    /^## / { insec = (index($0, "## " v) == 1 || index($0, "## [" v) == 1); inbrk = 0; next }
    insec && /^### / { inbrk = (tolower($0) ~ /breaking/); next }
    insec && inbrk { print }
  ' "$extra")"
  if [[ -n "${notes//[[:space:]]/}" ]]; then
    info "Breaking changes in $version ($(basename "$extra")):"
    printf '%s\n' "$notes"
    confirm "I have read the breaking changes and want to continue" || die "aborted"
  fi
done

# 2. Backup.
info "== Backup before upgrade"
before="$(latest_backup "$BACKUP_DIR")"
"$SCRIPT_DIR/backup.sh" --quiet
latest="$(latest_backup "$BACKUP_DIR")"
[[ "$latest" != "$before" ]] || die "backup did not produce a new directory"
rollback="$SCRIPT_DIR/restore.sh $BACKUP_DIR/$latest"
trap 'warn "Upgrade failed. To roll back: install the previous release files, then run: $rollback"' ERR

# 3. Image.
export APP_VERSION="$version"
app_image="$(env_get APP_IMAGE)"
[[ -z "$app_image" ]] && app_image="$(awk -F= '$1=="APP_IMAGE"{print $2}' "$ROOT/deploy/versions.env")"
info "== New images"
compose pull postgres caddy
if [[ "$(env_get COMPOSE_PROFILES)" == *s3* ]]; then compose pull seaweedfs; fi
if [[ "$app_image" == *":local" ]]; then compose build app; else compose pull app; fi

# 4. Migrate and restart.
info "== Migrations"
compose up -d --wait postgres
compose run --rm --no-deps app migrate
info "== Restart"
compose up -d
wait_ready 60 || die "the app did not become ready after the upgrade"
trap - ERR
ok "upgraded to $version. Backup kept at $BACKUP_DIR/$latest"
info "Rollback (if needed): $rollback"
