#!/usr/bin/env bash
# Apply migrations/0001_init.sql (the "Up" section) to an EMPTY production database.
# First deploy only. Safe to re-run: if the schema is already there it stops with an error
# and changes nothing. It never drops or alters anything. The whole file runs in one
# transaction, so a failure leaves the database empty.
#
# Usage (from anywhere):  bash deploy/migrate.sh
set -euo pipefail
cd "$(dirname "$0")/.."

DC=(docker compose -f deploy/compose.yml)
FILE=migrations/0001_init.sql
PSQL=("${DC[@]}" exec -T db psql -U macker -d macker -v ON_ERROR_STOP=1)

[ -f "$FILE" ] || { echo "FAIL: $FILE not found (run from a full checkout)" >&2; exit 1; }

present=$("${PSQL[@]}" -tA -c "SELECT to_regclass('public.posts') IS NOT NULL")
if [ "$present" = "t" ]; then
  echo "FAIL: the schema already exists (table posts found). Nothing was changed." >&2
  echo "      This script only initialises an empty database. See docs/deploy.md." >&2
  exit 1
fi

echo "applying $FILE"
sed -n '/-- +goose Up/,/-- +goose Down/p' "$FILE" | sed '/-- +goose/d' | "${PSQL[@]}" --single-transaction -q
echo "OK: schema created"
