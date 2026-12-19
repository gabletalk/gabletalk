#!/usr/bin/env bash
# Local development: PostgreSQL (Docker), the Go server and the Vite dev server.
#
#   make dev                       # or: scripts/dev.sh
#   API_PORT=18080 WEB_PORT=5173   # override the ports if they are taken
#
# First run: writes .env.dev with fresh random secrets (git-ignored), migrates the
# database and creates the owner account owner@example.com. The owner's one-time
# password is printed once; sign in at http://localhost:$WEB_PORT and change it.
# Ctrl-C stops the server and the web client; `make dev-down` stops PostgreSQL.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
API_PORT="${API_PORT:-18080}"
WEB_PORT="${WEB_PORT:-5173}"
ENV_DEV="$ROOT/.env.dev"

command -v docker >/dev/null || { echo "Docker is required" >&2; exit 1; }
command -v go >/dev/null || { echo "Go is required" >&2; exit 1; }
command -v pnpm >/dev/null || { echo "pnpm is required (corepack enable)" >&2; exit 1; }

if [[ ! -f "$ENV_DEV" ]]; then
  umask 077
  cat >"$ENV_DEV" <<EOF
DATABASE_URL=postgres://app@localhost:5432/app?sslmode=disable
APP_ENCRYPTION_KEY=$(openssl rand -base64 32)
SESSION_SECRET=$(openssl rand -hex 32)
COOKIE_SECURE=false
STORAGE_LOCAL_PATH=$ROOT/.dev-data/files
EOF
  echo "Wrote $ENV_DEV"
fi
set -a; source "$ENV_DEV"; set +a
export APP_PUBLIC_URL="http://localhost:$WEB_PORT" DEV_ALLOWED_ORIGINS="http://localhost:$WEB_PORT" HTTP_ADDR="127.0.0.1:$API_PORT"

docker compose -f deploy/docker-compose.dev.yml up -d --wait
[[ -d node_modules ]] || pnpm install
pnpm brand >/dev/null

mkdir -p .dev-data
# commercial modules are compiled in when this checkout has them
GO_TAGS=""; [[ -d server/internal/commercial ]] && GO_TAGS=commercial
go -C server build -tags "$GO_TAGS" -o "$ROOT/.dev-data/app" ./cmd/app
APP="$ROOT/.dev-data/app"
"$APP" migrate
if "$APP" admin create-owner --email owner@example.com 2>/dev/null; then
  echo "^ Owner account created. Copy the one-time password now."
fi

"$APP" serve &
SERVER_PID=$!
trap 'kill $SERVER_PID 2>/dev/null || true' EXIT INT TERM
echo "Open http://localhost:$WEB_PORT  (API on $HTTP_ADDR)"
DEV_API_TARGET="http://127.0.0.1:$API_PORT" pnpm --filter ./apps/web exec vite --port "$WEB_PORT" --strictPort
