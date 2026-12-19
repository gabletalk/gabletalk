#!/usr/bin/env bash
# Upgrade to a new release package.
#
# Usage: /opt/<name>/current/deploy/bare/upgrade.sh <name>-<version>-linux-<arch>.tar.gz     (as root)
#
# Shows the "Breaking changes" notes of the new version, takes a backup, unpacks the package to
# /opt/<name>/releases/<version>, applies the database migrations, switches /opt/<name>/current and
# restarts. If the new version does not become ready, it switches back to the previous program files.
# Migrations only move forward and are written so that the previous version can usually still run on
# them, but that is not guaranteed: the backup taken here is the way back (the script prints the command).
set -euo pipefail
# shellcheck source=deploy/bare/lib.sh
source "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/lib.sh"

pkg="${1:-}"
[[ -f "$pkg" ]] || die "usage: upgrade.sh <release package .tar.gz>"
require_root
require_installed
old="$(readlink -f "$OPT/current")"
old_ver="$(release_version "$old")"

# 1. Unpack next to the installed releases (same file system, so the final move is atomic).
tmp="$(mktemp -d "$OPT/releases/.unpack.XXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT
tar -C "$tmp" -xzf "$pkg"
new="$(find "$tmp" -mindepth 2 -maxdepth 2 -name VERSION -printf '%h\n' | head -1)"
[[ -n "$new" && -x "$new/app" ]] || die "$pkg is not a release package (VERSION or app missing)"
version="$(release_version "$new")"
[[ "$version" =~ ^[0-9A-Za-z][0-9A-Za-z._+-]*$ ]] || die "invalid version in the package: $version"
[[ "$version" != "$old_ver" ]] || die "version $version is already installed"
[[ ! -e "$OPT/releases/$version" ]] || die "$OPT/releases/$version already exists; remove it first if it is not in use"
"$new/app" version >/dev/null 2>&1 || die "the new app does not run on this machine (package built for another CPU architecture?)"
info "Upgrading \"$NAME\" from $old_ver to $version."

# 2. Breaking changes of the new version (same rule as the Docker upgrade.sh).
if [[ -f "$new/CHANGELOG.md" ]] && ! grep -q -E "^## \[?${version//./\\.}" "$new/CHANGELOG.md"; then
  warn "CHANGELOG.md in the package has no entry for $version."
  confirm "Continue anyway?" || die "aborted"
fi
breaking_changes "$version" "$new"

# 3. Backup.
info "== Backup before upgrade"
before="$(latest_backup "$BACKUP_DIR")"
"$BARE_DIR/backup.sh" --quiet
latest="$(latest_backup "$BACKUP_DIR")"
[[ "$latest" != "$before" ]] || die "backup did not produce a new directory"
rollback="$old/deploy/bare/restore.sh $BACKUP_DIR/$latest"

# 4. Program files.
chown -R root:root "$new"
printf '%s\n' "$NAME" >"$new/NAME"
mv "$new" "$OPT/releases/$version"
target="$OPT/releases/$version"

# 5. Migrations (the running version keeps serving meanwhile), then switch and restart.
trap 'rm -rf -- "$tmp"; warn "Upgrade failed. To go back to the state before it: $rollback"' EXIT
info "== Migrations"
APP_BIN="$target/app" run_app migrate
info "== Restart"
switch_current "$target"
install_units "$target"
render_caddy "$target"
systemctl restart "$APP_UNIT"
if ! wait_ready 60; then
  warn "$version did not become ready; switching back to the program files of $old_ver."
  switch_current "$old"
  install_units "$old"
  render_caddy "$old"
  systemctl restart "$APP_UNIT"
  wait_ready 60 || warn "$old_ver does not start either."
  systemctl restart "$CADDY_UNIT"
  die "upgrade to $version failed; logs: journalctl -u $APP_UNIT. If $old_ver misbehaves on the migrated database, restore the backup: $rollback"
fi
systemctl restart "$CADDY_UNIT"
trap 'rm -rf -- "$tmp"' EXIT

# 6. Keep the three most recent releases (and never the current one).
cur="$(readlink -f "$OPT/current")"
find "$OPT/releases" -mindepth 1 -maxdepth 1 -type d ! -name '.*' -printf '%T@ %p\n' | sort -rn | tail -n +4 | cut -d' ' -f2- | while read -r d; do
  [[ "$d" == "$cur" || "$d" == "$old" ]] || rm -rf -- "$d"
done

ok "upgraded to $version. Backup kept at $BACKUP_DIR/$latest"
info "Rollback (if needed): switch back with  ln -sfn $old $OPT/current && systemctl restart $APP_UNIT  and restore: $rollback"
