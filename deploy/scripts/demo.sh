#!/usr/bin/env bash
# Add fictional demo data (members, channels, messages, threads, reactions, files) for evaluation.
# The demo members use the reserved domain demo.invalid and cannot sign in. Running it again adds nothing.
# Do not use it on the workspace your company works in: there is no command to remove the demo data.
#
# Usage: deploy/scripts/demo.sh
set -euo pipefail
# shellcheck source=deploy/scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[[ $# -eq 0 ]] || die "unknown argument: $1"
require_env_file
have docker || die "docker is not installed"

warn "Demo data is for trying the product out. It cannot be removed again with a command."
confirm "Add demo members, channels and messages to this installation?" || die "aborted"
compose exec -T app /app demo seed
