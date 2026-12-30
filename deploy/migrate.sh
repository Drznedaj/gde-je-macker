#!/usr/bin/env bash
# Apply migrations/0001_init.sql (the "Up" section) to an EMPTY production database.
# First deploy only. Safe to re-run: if the schema is already there it stops with an error
# and changes nothing. It never drops or alters anything. The whole file runs in one
# transaction, so a failure leaves the database empty. Later migrations are applied by
# deploy/deploy.sh (story 067), not by this script.
#
# Usage (from anywhere):  bash deploy/migrate.sh
set -euo pipefail
cd "$(dirname "$0")/.."

# Only for COMPOSE_OVERRIDE (local dry run); compose reads deploy/.env by itself.
ENV_FILE=${ENV_FILE:-deploy/.env}
# Value of KEY in the env file: last line wins; CR, " # comment", spaces and quotes removed.
envval() {
  sed -n "s/^$1=//p" "$ENV_FILE" | tail -n 1 | tr -d '\r' |
    sed -E "s/[[:space:]]+#.*\$//; s/^[[:space:]]+//; s/[[:space:]]+\$//; s/^\"(.*)\"\$/\\1/; s/^'(.*)'\$/\\1/"
}
if [ -f "$ENV_FILE" ]; then
  COMPOSE_OVERRIDE=$(envval COMPOSE_OVERRIDE)
  # The env file decides ENV (a stray ENV in the shell is only the fallback).
  if grep -q '^ENV=' "$ENV_FILE"; then ENV=$(envval ENV); fi
fi
# Allow-list: COMPOSE_OVERRIDE is accepted only when ENV is explicitly dryrun.
if [ -n "${COMPOSE_OVERRIDE:-}" ] && [ "${ENV:-}" != "dryrun" ]; then
  echo "FAIL: COMPOSE_OVERRIDE is a local dry-run setting and is refused unless ENV=dryrun is set" >&2
  exit 1
fi
DC=(docker compose -f deploy/compose.yml)
[ -z "${COMPOSE_OVERRIDE:-}" ] || DC+=(-f "$COMPOSE_OVERRIDE") # local dry run: deploy/compose.dev.yml
FILE=migrations/0001_init.sql
PSQL=("${DC[@]}" exec -T db psql -U macker -d macker -v ON_ERROR_STOP=1)

[ -f "$FILE" ] || { echo "FAIL: $FILE not found (run from a full checkout)" >&2; exit 1; }

# The server connects as macker_app (data access only). The migration creates that role without a
# password; this script then sets POSTGRES_APP_PASSWORD on it. Checked first so a bad value stops
# the run before anything is changed. Only letters and digits: it goes into a URL and a SQL literal.
APP_PW=$(envval POSTGRES_APP_PASSWORD)
case "$APP_PW" in
  "") echo "FAIL: POSTGRES_APP_PASSWORD is not set in $ENV_FILE" >&2; exit 1 ;;
  *[!A-Za-z0-9]*) echo "FAIL: POSTGRES_APP_PASSWORD may contain only letters and digits (use: openssl rand -hex 24)" >&2; exit 1 ;;
esac
[ "${#APP_PW}" -ge 16 ] || { echo "FAIL: POSTGRES_APP_PASSWORD must be at least 16 characters" >&2; exit 1; }

present=$("${PSQL[@]}" -tA -c "SELECT to_regclass('public.posts') IS NOT NULL")
if [ "$present" = "t" ]; then
  echo "FAIL: the schema already exists (table posts found). Nothing was changed." >&2
  echo "      This script only initialises an empty database. See docs/deploy.md." >&2
  exit 1
fi

echo "applying $FILE"
sed -n '/-- +goose Up/,/-- +goose Down/p' "$FILE" | sed '/-- +goose/d' | "${PSQL[@]}" --single-transaction -q
echo "OK: schema created"
# Record 0001 as applied (deploy/deploy.sh applies every later migration once and refuses a changed one).
# The checksum is of the file as applied; the name table is created here, not by a migration file.
if command -v sha256sum >/dev/null; then SUM=$(sha256sum < "$FILE" | cut -d' ' -f1); else SUM=$(shasum -a 256 < "$FILE" | cut -d' ' -f1); fi
"${PSQL[@]}" -q -v fname=0001_init.sql -v csum="$SUM" <<'SQL'
CREATE TABLE IF NOT EXISTS schema_migrations (filename text PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now());
INSERT INTO schema_migrations (filename, checksum) VALUES (:'fname', :'csum') ON CONFLICT DO NOTHING;
SQL
echo "OK: 0001_init.sql recorded in schema_migrations"
# The password goes in on stdin, not on the command line, so it is not visible in a process list.
printf "ALTER ROLE macker_app PASSWORD '%s';\n" "$APP_PW" | "${PSQL[@]}" -q
echo "OK: macker_app password set"
