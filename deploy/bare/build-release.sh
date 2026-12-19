#!/usr/bin/env bash
# Build a release package for a bare-metal installation (no Docker on the server):
#   <out>/<name>-<version>-linux-<arch>.tar.gz
#
# Usage: deploy/bare/build-release.sh [--arch amd64|arm64] [--version V] [--name N] [--out DIR]
#   --arch     target CPU (default amd64)
#   --version  version recorded in the package and the binary (default: git describe)
#   --name     name of the users, directories and services on the server (default: the brand name in
#              lowercase letters and digits; install.sh --name can still change it)
#   --out      output directory (default build/release)
#
# Run it from a checkout of this repository on the build machine (macOS or Linux), which needs Go,
# Node with pnpm (dependencies installed with `pnpm install`), curl and tar. The commercial modules
# are compiled in when the source has them, as in the Docker image.
# The package bundles the Caddy binary of the version pinned in deploy/versions.env and checks its
# SHA-512 against the value pinned there. Without internet access, download the archive elsewhere and
# pass it: CADDY_ARCHIVE=/path/to/caddy_<version>_linux_<arch>.tar.gz
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# shellcheck source=deploy/lib/common.sh
source "$ROOT/deploy/lib/common.sh"

arch=amd64 version="" name="" out="$ROOT/build/release"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch) arch="${2:-}"; shift 2 ;;
    --version) version="${2:-}"; shift 2 ;;
    --name) name="${2:-}"; shift 2 ;;
    --out) out="${2:-}"; shift 2 ;;
    *) die "unknown argument: $1 (see the usage at the top of this script)" ;;
  esac
done
[[ "$arch" =~ ^(amd64|arm64)$ ]] || die "--arch must be amd64 or arm64"
for t in go pnpm node curl tar; do have "$t" || die "$t is required on the build machine"; done
if have sha512sum; then sha512() { sha512sum "$1" | awk '{print $1}'; }
elif have shasum; then sha512() { shasum -a 512 "$1" | awk '{print $1}'; }
else die "sha512sum or shasum is required"; fi

[[ -n "$version" ]] || version="$(git -C "$ROOT" describe --tags --always 2>/dev/null || echo dev)"
[[ "$version" =~ ^[0-9A-Za-z][0-9A-Za-z._+-]*$ ]] || die "invalid version \"$version\""

pin() { awk -F= -v k="$1" '$1==k{print $2}' "$ROOT/deploy/versions.env"; }
caddy_version="$(pin CADDY_VERSION)"
sha_key="CADDY_LINUX_$(tr '[:lower:]' '[:upper:]' <<<"$arch")_SHA512" # bash 3 on macOS has no ${x^^}
caddy_sha="$(pin "$sha_key")"
[[ -n "$caddy_version" && ${#caddy_sha} == 128 ]] || die "CADDY_VERSION or $sha_key missing in deploy/versions.env"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

info "== Web client and brand"
(cd "$ROOT" && pnpm brand && pnpm --filter ./apps/web build)
if [[ -z "$name" ]]; then
  name="$(node -p 'const n = require(process.argv[1]).name.toLowerCase().replace(/[^a-z0-9]/g, ""); /^[a-z]/.test(n) ? n.slice(0, 31) : "workspace"' "$ROOT/branding/generated/brand.json")"
fi
[[ "$name" =~ ^[a-z][a-z0-9]{0,30}$ ]] || die "invalid --name \"$name\": lowercase letters and digits, starting with a letter"

info "== Server binary (linux/$arch, version $version)"
# Build in a copy, so that the placeholder page committed in server/internal/webui/dist stays as it is.
mkdir -p "$work/src"
tar -C "$ROOT" --exclude=server/bin -cf - server | tar -C "$work/src" -xf -
rm -rf "$work/src/server/internal/webui/dist"
cp -R "$ROOT/apps/web/dist" "$work/src/server/internal/webui/dist"
tags=""; [[ -d "$work/src/server/internal/commercial" ]] && tags=commercial
pkg="$work/$name-$version-linux-$arch"
mkdir -p "$pkg"
(cd "$work/src/server" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -tags "$tags" \
  -ldflags "-s -w -X server/internal/buildinfo.Version=$version" -o "$pkg/app" ./cmd/app)

info "== Caddy $caddy_version"
archive="${CADDY_ARCHIVE:-}"
if [[ -z "$archive" ]]; then
  archive="$work/caddy.tar.gz"
  curl -fsSL -o "$archive" \
    "https://github.com/caddyserver/caddy/releases/download/v$caddy_version/caddy_${caddy_version}_linux_$arch.tar.gz" \
    || die "could not download Caddy; without internet access set CADDY_ARCHIVE (see the top of this script)"
fi
[[ "$(sha512 "$archive")" == "$caddy_sha" ]] || die "the Caddy archive does not match the SHA-512 pinned in deploy/versions.env"
mkdir -p "$pkg/caddy" "$work/caddy"
tar -C "$work/caddy" -xzf "$archive" caddy LICENSE
install -m 755 "$work/caddy/caddy" "$pkg/caddy/caddy"
install -m 644 "$work/caddy/LICENSE" "$pkg/caddy/LICENSE"
cat >"$pkg/caddy/README.txt" <<TXT
Caddy $caddy_version (https://caddyserver.com), the official linux/$arch release binary, unmodified.
Licensed under the Apache License 2.0 (LICENSE in this directory).
Source: https://github.com/caddyserver/caddy/releases/tag/v$caddy_version
TXT

info "== Scripts and notices"
mkdir -p "$pkg/deploy/lib" "$pkg/deploy/bare/systemd"
install -m 644 "$ROOT/deploy/Caddyfile.tmpl" "$pkg/deploy/"
install -m 644 "$ROOT"/deploy/lib/*.sh "$pkg/deploy/lib/"
rm -f "$pkg"/deploy/lib/*.test.sh # tests stay in the source
install -m 644 "$ROOT"/deploy/bare/systemd/*.in "$pkg/deploy/bare/systemd/"
install -m 644 "$ROOT/deploy/bare/app.env.example" "$pkg/deploy/bare/"
for f in "$ROOT"/deploy/bare/*.sh; do
  case "$(basename "$f")" in build-release.sh) continue ;; lib.sh | doctor-*.sh) m=644 ;; *) m=755 ;; esac
  install -m "$m" "$f" "$pkg/deploy/bare/"
done
for f in "$ROOT"/CHANGELOG*.md "$ROOT/THIRD_PARTY_LICENSES.md" "$ROOT"/NOTICE*; do
  [[ -f "$f" ]] && install -m 644 "$f" "$pkg/"
done
install -m 644 "$ROOT/docs/buyer/bare-metal.md" "$pkg/README.md"
install -m 644 "$ROOT/branding/generated/brand.json" "$pkg/brand.json"
printf '%s\n' "$version" >"$pkg/VERSION"
printf '%s\n' "$name" >"$pkg/NAME"

mkdir -p "$out"
tarball="$out/$name-$version-linux-$arch.tar.gz"
# Plain archive: no macOS extended attributes or owner names (GNU tar on the server warns about them).
if grep -q bsdtar < <(tar --version 2>/dev/null); then
  COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata --uid 0 --gid 0 --uname root --gname root \
    -C "$work" -czf "$tarball" "$(basename "$pkg")"
else
  tar --owner=0 --group=0 --numeric-owner -C "$work" -czf "$tarball" "$(basename "$pkg")"
fi
(cd "$out" && if have sha256sum; then sha256sum "$(basename "$tarball")"; else shasum -a 256 "$(basename "$tarball")"; fi) >"$tarball.sha256"
ok "$tarball"
info "Copy it and $(basename "$tarball").sha256 to the server, then: tar -xzf $(basename "$tarball") && sudo $(basename "$pkg")/deploy/bare/install.sh"
