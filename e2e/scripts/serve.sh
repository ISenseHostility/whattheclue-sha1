#!/usr/bin/env bash
# Starts everything the browser tests need: a fresh database, the development
# mail catcher and the application with the deterministic mock AI provider.
#
# Environment (all optional):
#   E2E_PORT                 application port                (default 18080)
#   E2E_SMTP_PORT            mail catcher SMTP port          (default 18025)
#   E2E_MAIL_PORT            mail catcher HTTP port          (default 18026)
#   E2E_POSTGRES_ADMIN_URL   connection used to (re)create the wtc_e2e database
#   E2E_DATABASE_URL         use this database as-is instead (it must be empty)
#   E2E_BINARY               use a prebuilt binary instead of building one
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
TMP="$ROOT/e2e/.tmp"
mkdir -p "$TMP"

PORT="${E2E_PORT:-18080}"
SMTP_PORT="${E2E_SMTP_PORT:-18025}"
MAIL_PORT="${E2E_MAIL_PORT:-18026}"

if [ -z "${E2E_DATABASE_URL:-}" ]; then
	ADMIN_URL="${E2E_POSTGRES_ADMIN_URL:-postgres://wtc:wtc@127.0.0.1:5432/postgres?sslmode=disable}"
	command -v psql >/dev/null || { echo "serve.sh: psql is required to create the test database (or set E2E_DATABASE_URL)" >&2; exit 1; }
	psql "$ADMIN_URL" -v ON_ERROR_STOP=1 -q \
		-c 'DROP DATABASE IF EXISTS wtc_e2e WITH (FORCE)' \
		-c 'CREATE DATABASE wtc_e2e'
	E2E_DATABASE_URL="$(printf '%s' "$ADMIN_URL" | sed -E 's#/[^/?]+(\?|$)#/wtc_e2e\1#')"
fi

BIN="${E2E_BINARY:-$TMP/whattheclue}"
if [ -z "${E2E_BINARY:-}" ]; then
	if [ ! -f "$ROOT/internal/webui/dist/index.html" ]; then
		echo "serve.sh: the web interface has not been built. Run 'make web' first." >&2
		exit 1
	fi
	(cd "$ROOT" && go build -o "$BIN" ./cmd/whattheclue)
fi

# Throwaway credentials for this run only. The tests read them from .tmp/.
ADMIN_PASSWORD="$(head -c 18 /dev/urandom | base64 | tr -d '/+=')Aa1"
SECRET="$(head -c 48 /dev/urandom | base64 | tr -d '\n')"
cat >"$TMP/run.json" <<JSON
{
	"baseURL": "http://127.0.0.1:$PORT",
	"mailURL": "http://127.0.0.1:$MAIL_PORT",
	"admin": { "username": "e2e-admin", "email": "admin@e2e.test", "password": "$ADMIN_PASSWORD" }
}
JSON

APP_ENV=development "$BIN" smtp-sink --smtp "127.0.0.1:$SMTP_PORT" --http "127.0.0.1:$MAIL_PORT" &
SINK=$!
trap 'kill "$SINK" 2>/dev/null || true' EXIT

# The mock provider is selected explicitly; any real credentials in the
# calling environment are removed so a test run can never spend money.
env -u ANTHROPIC_API_KEY -u ANTHROPIC_API_KEY_FILE -u ANTHROPIC_BASE_URL \
	APP_ENV=development \
	APP_PORT="$PORT" \
	APP_PUBLIC_URL="http://127.0.0.1:$PORT" \
	APP_LOG_LEVEL="${E2E_LOG_LEVEL:-warn}" \
	DATABASE_URL="$E2E_DATABASE_URL" \
	SESSION_SECRET="$SECRET" \
	AI_PROVIDER=mock \
	MOCK_AI_LATENCY_MS=150 \
	SEED_MYSTERIES=true \
	SEED_BACKFILL_DAYS=6 \
	MYSTERY_GENERATION_ENABLED=true \
	MYSTERY_AUTO_APPROVE=false \
	MYSTERY_BUFFER_DAYS=6 \
	SCHEDULER_INTERVAL=5s \
	RATE_LIMIT_ENABLED=false \
	SMTP_HOST=127.0.0.1 \
	SMTP_PORT="$SMTP_PORT" \
	SMTP_TLS=none \
	SMTP_FROM="WhatTheClue <no-reply@e2e.test>" \
	ADMIN_BOOTSTRAP_USERNAME=e2e-admin \
	ADMIN_BOOTSTRAP_EMAIL=admin@e2e.test \
	ADMIN_BOOTSTRAP_PASSWORD="$ADMIN_PASSWORD" \
	"$BIN" serve
