#!/usr/bin/env bash
# Restore the latest daily backup into a throwaway database and run a row-count sanity check.
# The live database is never touched; the throwaway one is dropped at the end.
#
# The age PRIVATE key is not on the VM, so supply it for this run only:
#   AGE_IDENTITY=/path/to/age-key.txt bash deploy/restore-test.sh
# Optional: BACKUP_KEY=daily/gdm-YYYYMMDD.dump.age to test a specific backup,
#           MIN_POSTS=N to require at least N rows in posts (default 0).
set -euo pipefail
cd "$(dirname "$0")/.."

ENV_FILE=${ENV_FILE:-deploy/.env}
[ -f "$ENV_FILE" ] || { echo "FAIL: $ENV_FILE not found" >&2; exit 1; }
# Value of KEY in the env file: last line wins; CR, " # comment", spaces and quotes removed.
# Only the BACKUP_* values (and the few settings below) are read, never the whole file: the
# database, admin and API secrets in it must not reach aws, age or docker as environment variables.
envval() {
  sed -n "s/^$1=//p" "$ENV_FILE" | tail -n 1 | tr -d '\r' |
    sed -E "s/[[:space:]]+#.*\$//; s/^[[:space:]]+//; s/[[:space:]]+\$//; s/^\"(.*)\"\$/\\1/; s/^'(.*)'\$/\\1/"
}
for v in BACKUP_S3_ENDPOINT BACKUP_S3_REGION BACKUP_S3_BUCKET BACKUP_S3_ACCESS_KEY BACKUP_S3_SECRET_KEY; do
  printf -v "$v" '%s' "$(envval "$v")"
done
# Optional settings: the shell wins, the env file is the fallback.
COMPOSE_OVERRIDE=${COMPOSE_OVERRIDE:-$(envval COMPOSE_OVERRIDE)}
AGE_BIN=${AGE_BIN:-$(envval AGE_BIN)}
AWS_BIN=${AWS_BIN:-$(envval AWS_BIN)}
AGE_IDENTITY=${AGE_IDENTITY:-$(envval AGE_IDENTITY)}
BACKUP_KEY=${BACKUP_KEY:-$(envval BACKUP_KEY)}
MIN_POSTS=${MIN_POSTS:-$(envval MIN_POSTS)}
if grep -q '^ENV=' "$ENV_FILE"; then ENV=$(envval ENV); fi
# Allow-list: COMPOSE_OVERRIDE is accepted only when ENV is explicitly dryrun.
if [ -n "${COMPOSE_OVERRIDE:-}" ] && [ "${ENV:-}" != "dryrun" ]; then
  echo "FAIL: COMPOSE_OVERRIDE is a local dry-run setting and is refused unless ENV=dryrun is set" >&2
  exit 1
fi
: "${AGE_IDENTITY:?set AGE_IDENTITY to the path of the age private key}"
[ -f "$AGE_IDENTITY" ] || { echo "FAIL: $AGE_IDENTITY not found" >&2; exit 1; }
for v in BACKUP_S3_ENDPOINT BACKUP_S3_REGION BACKUP_S3_BUCKET BACKUP_S3_ACCESS_KEY BACKUP_S3_SECRET_KEY; do
  [ -n "${!v:-}" ] || { echo "FAIL: $v is not set in $ENV_FILE" >&2; exit 1; }
done
case "$BACKUP_S3_ENDPOINT" in
  https://*) ;;
  *) echo "FAIL: BACKUP_S3_ENDPOINT must be an https:// URL (plain http would send the signed requests in the clear)" >&2; exit 1 ;;
esac

export AWS_ACCESS_KEY_ID=$BACKUP_S3_ACCESS_KEY
export AWS_SECRET_ACCESS_KEY=$BACKUP_S3_SECRET_KEY
export AWS_DEFAULT_REGION=$BACKUP_S3_REGION
s3() { "${AWS_BIN:-aws}" --endpoint-url "$BACKUP_S3_ENDPOINT" s3 "$@"; }
BUCKET="s3://$BACKUP_S3_BUCKET/backups"

DC=(docker compose -f deploy/compose.yml)
[ -z "${COMPOSE_OVERRIDE:-}" ] || DC+=(-f "$COMPOSE_OVERRIDE") # local dry run: deploy/compose.dev.yml
dbname="restore_test_$$"
tmp=$(mktemp -d)
chmod 700 "$tmp"
cleanup() {
  rm -rf "$tmp"
  # The only database drop in the deploy scripts: refuses any name that is not a throwaway restore_test_<digits>.
  # One string match (not line based): any non-digit after the prefix, even a newline, is refused.
  case "$dbname" in
    restore_test_ | restore_test_*[!0-9]*) refuse=1 ;;
    restore_test_[0-9]*) refuse=0 ;;
    *) refuse=1 ;;
  esac
  if [ "$refuse" = 1 ]; then
    echo "FAIL: refusing to drop a database that is not restore_test_<digits>" >&2; return 1
  fi
  "${DC[@]}" exec -T db psql -U macker -d postgres -q -c "DROP DATABASE IF EXISTS \"$dbname\" WITH (FORCE)" >/dev/null 2>&1 || true
}
trap cleanup EXIT

key=${BACKUP_KEY:-}
if [ -z "$key" ]; then
  latest=$(s3 ls "$BUCKET/daily/" | awk '{print $4}' | grep '^gdm-.*\.dump\.age$' | sort | tail -n 1 || true)
  [ -n "$latest" ] || { echo "FAIL: no backups found under $BUCKET/daily/" >&2; exit 1; }
  key="daily/$latest"
fi
echo "restoring $key into throwaway database $dbname"

s3 cp --only-show-errors "$BUCKET/$key" "$tmp/backup.age"

psql_db() { "${DC[@]}" exec -T db psql -U macker -d "$dbname" -v ON_ERROR_STOP=1 -tA "$@"; }
"${DC[@]}" exec -T db psql -U macker -d postgres -v ON_ERROR_STOP=1 -q -c "CREATE DATABASE \"$dbname\""
# Decrypt straight into pg_restore: the plaintext dump never touches the disk.
"${AGE_BIN:-age}" -d -i "$AGE_IDENTITY" "$tmp/backup.age" | "${DC[@]}" exec -T db pg_restore -U macker -d "$dbname" --no-owner --exit-on-error

echo "row counts (public schema):"
counts=$(psql_db -F ' ' -c "SELECT table_name, (xpath('/row/c/text()', query_to_xml(format('select count(*) as c from %I.%I', table_schema, table_name), false, true, '')))[1]::text FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE' AND table_name <> 'spatial_ref_sys' ORDER BY 1")
echo "$counts"

ntables=$(echo "$counts" | grep -c . || true)
# Compare with the live database instead of a hard-coded number, so adding a table never
# breaks this check. (A backup older than a schema change may differ: re-run after a new backup.)
live=$("${DC[@]}" exec -T db psql -U macker -d macker -v ON_ERROR_STOP=1 -tA -c "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE' AND table_name <> 'spatial_ref_sys'")
[ "$ntables" -ge 1 ] || { echo "FAIL: no tables restored" >&2; exit 1; }
[ "$ntables" -eq "$live" ] || { echo "FAIL: restored $ntables tables, the live database has $live" >&2; exit 1; }
posts=$(echo "$counts" | awk '$1 == "posts" {print $2}')
[ -n "$posts" ] || { echo "FAIL: table posts missing from the restore" >&2; exit 1; }
[ "$posts" -ge "${MIN_POSTS:-0}" ] || { echo "FAIL: posts has $posts rows, expected at least ${MIN_POSTS}" >&2; exit 1; }
echo "PASS: restored $ntables tables, posts=$posts"
