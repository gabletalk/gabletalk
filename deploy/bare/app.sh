#!/usr/bin/env bash
# Run a command of the installed app as the service user, with the settings in /etc/<name>/app.env.
# install.sh links it as /usr/local/bin/<name>-app. Run as root.
#
# Usage: <name>-app <command> [arguments]     e.g.  <name>-app version
#                                                   <name>-app admin create-owner --email you@example.com
#                                                   <name>-app desktop-release list   (commercial edition)
# Run <name>-app without a command for the list. The server itself runs as a service (systemctl).
set -euo pipefail
# shellcheck source=deploy/bare/lib.sh
source "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/lib.sh"

require_root
require_installed
[[ "${1:-}" != serve ]] || die "the server runs as a service: systemctl status|restart $APP_UNIT"
run_app "$@"
