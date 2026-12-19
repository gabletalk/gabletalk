#!/usr/bin/env bash
# Add fictional demo data (members, channels, messages, threads, reactions, files) for evaluation.
# The demo members use the reserved domain demo.invalid and cannot sign in. Running it again adds nothing.
# Do not use it on the workspace your company works in: there is no command to remove the demo data.
#
# Usage: /opt/<name>/current/deploy/bare/demo.sh     (as root)
set -euo pipefail
# shellcheck source=deploy/bare/lib.sh
source "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/lib.sh"

[[ $# -eq 0 ]] || die "unknown argument: $1"
require_root
require_installed
warn "Demo data is for trying the product out. It cannot be removed again with a command."
confirm "Add demo members, channels and messages to this installation?" || die "aborted"
run_app demo seed
