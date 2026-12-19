#!/usr/bin/env bash
# Simulate a server upgrade while pages stay open (tests the "new version available" banner).
# Rebuilds the dev API with a version number and restarts ONLY the API process started by
# scripts/dev.sh; Vite keeps running, so open pages are not reloaded and just reconnect.
#   scripts/dev-upgrade-api.sh 0.0.2
# The new API runs in the background (log: .dev-data/api.log); stop it with
#   kill $(lsof -t -iTCP:18080 -sTCP:LISTEN)
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${1:?usage: scripts/dev-upgrade-api.sh <version>}"
API_PORT="${API_PORT:-18080}"
WEB_PORT="${WEB_PORT:-5173}"
APP="$ROOT/.dev-data/app"

[[ -f "$ROOT/.env.dev" ]] || { echo "Run scripts/dev.sh first." >&2; exit 1; }
set -a; source "$ROOT/.env.dev"; set +a
export APP_PUBLIC_URL="http://localhost:$WEB_PORT" DEV_ALLOWED_ORIGINS="http://localhost:$WEB_PORT" HTTP_ADDR="127.0.0.1:$API_PORT"

go -C "$ROOT/server" build -ldflags "-X server/internal/buildinfo.Version=$VERSION" -o "$APP.new" ./cmd/app
# stop whatever listens on the API port (dev.sh starts it with a relative path, so match by port)
OLD="$(lsof -nP -t -iTCP:"$API_PORT" -sTCP:LISTEN || true)"
[[ -n "$OLD" ]] && kill $OLD
for _ in $(seq 1 50); do lsof -nP -t -iTCP:"$API_PORT" -sTCP:LISTEN >/dev/null || break; sleep 0.1; done
mv "$APP.new" "$APP"
"$APP" migrate
nohup "$APP" serve >"$ROOT/.dev-data/api.log" 2>&1 &
PID=$!
for _ in $(seq 1 50); do curl -fs "http://$HTTP_ADDR/healthz" >/dev/null && break; sleep 0.1; done
if ! kill -0 "$PID" 2>/dev/null || ! curl -fs "http://$HTTP_ADDR/healthz" >/dev/null; then
  echo "The API did not start; see .dev-data/api.log" >&2; tail -5 "$ROOT/.dev-data/api.log" >&2; exit 1
fi
echo "API restarted as version $VERSION (pid $PID). Open pages show the refresh banner after they reconnect."
