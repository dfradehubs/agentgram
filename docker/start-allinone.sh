#!/bin/sh
set -e
export CONFIG_PATH="${CONFIG_PATH:-/config/config.yaml}"
export MIGRATIONS_PATH="${MIGRATIONS_PATH:-/migrations}"
export BACKEND_URL="${BACKEND_URL:-http://127.0.0.1:8080}"
export HOSTNAME="${HOSTNAME:-0.0.0.0}"

# The API and Next.js both read PORT: give each its own, or the API inherits
# the web port and dies with "address already in use".
PORT="${API_PORT:-${PORT:-8080}}" /server &
PORT="${WEB_PORT:-3000}" exec node --max-http-header-size=65536 /app/server.js
