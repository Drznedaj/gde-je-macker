#!/usr/bin/env bash
# Nightly database backup: pg_dump -Fc, encrypted with age to a PUBLIC key, uploaded to the
# object store under backups/. Keeps 14 daily and 8 weekly (first of each week) copies.
# The age PRIVATE key is never on this machine; keep it offline (see docs/deploy.md).
# Needs on the host: docker compose, age, aws (AWS CLI v2).
#
# Reads deploy/.env: BACKUP_AGE_RECIPIENT, BACKUP_S3_ENDPOINT (https URL), BACKUP_S3_REGION,
# BACKUP_S3_BUCKET, BACKUP_S3_ACCESS_KEY, BACKUP_S3_SECRET_KEY.
# Optional: AGE_BIN / AWS_BIN = paths to age / aws when they are not on PATH (local dry run);
# BACKUP_HEALTHCHECK_URL = https ping URL (for example healthchecks.io), called only after success.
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
for v in BACKUP_AGE_RECIPIENT BACKUP_S3_ENDPOINT BACKUP_S3_REGION BACKUP_S3_BUCKET BACKUP_S3_ACCESS_KEY BACKUP_S3_SECRET_KEY BACKUP_HEALTHCHECK_URL; do
  printf -v "$v" '%s' "$(envval "$v")"
done
# Optional settings: the shell wins, the env file is the fallback.
COMPOSE_OVERRIDE=${COMPOSE_OVERRIDE:-$(envval COMPOSE_OVERRIDE)}
AGE_BIN=${AGE_BIN:-$(envval AGE_BIN)}
AWS_BIN=${AWS_BIN:-$(envval AWS_BIN)}
if grep -q '^ENV=' "$ENV_FILE"; then ENV=$(envval ENV); fi
# Allow-list: COMPOSE_OVERRIDE is accepted only when ENV is explicitly dryrun.
if [ -n "${COMPOSE_OVERRIDE:-}" ] && [ "${ENV:-}" != "dryrun" ]; then
  echo "FAIL: COMPOSE_OVERRIDE is a local dry-run setting and is refused unless ENV=dryrun is set" >&2
  exit 1
fi

for v in BACKUP_AGE_RECIPIENT BACKUP_S3_ENDPOINT BACKUP_S3_REGION BACKUP_S3_BUCKET BACKUP_S3_ACCESS_KEY BACKUP_S3_SECRET_KEY; do
  [ -n "${!v:-}" ] || { echo "FAIL: $v is not set in $ENV_FILE" >&2; exit 1; }
done
case "$BACKUP_S3_ENDPOINT" in
  https://*) ;;
  *) echo "FAIL: BACKUP_S3_ENDPOINT must be an https:// URL (plain http would send the signed requests in the clear)" >&2; exit 1 ;;
esac
case "$BACKUP_AGE_RECIPIENT" in
  age1*) ;;
  *) echo "FAIL: BACKUP_AGE_RECIPIENT must be an age public key (age1...)" >&2; exit 1 ;;
esac

export AWS_ACCESS_KEY_ID=$BACKUP_S3_ACCESS_KEY
export AWS_SECRET_ACCESS_KEY=$BACKUP_S3_SECRET_KEY
export AWS_DEFAULT_REGION=$BACKUP_S3_REGION
s3() { "${AWS_BIN:-aws}" --endpoint-url "$BACKUP_S3_ENDPOINT" s3 "$@"; }
BUCKET="s3://$BACKUP_S3_BUCKET/backups"

DC=(docker compose -f deploy/compose.yml)
[ -z "${COMPOSE_OVERRIDE:-}" ] || DC+=(-f "$COMPOSE_OVERRIDE") # local dry run: deploy/compose.dev.yml
tmp=$(mktemp -d)
chmod 700 "$tmp"
trap 'rm -rf "$tmp"' EXIT

day=$(date -u +%Y%m%d)
name="gdm-$day.dump.age"
out="$tmp/$name"

# Dump straight into age: no plaintext file ever touches the disk. pipefail makes a failed
# dump abort before anything is uploaded.
"${DC[@]}" exec -T db pg_dump -U macker -d macker -Fc | "${AGE_BIN:-age}" -r "$BACKUP_AGE_RECIPIENT" -o "$out"
[ -s "$out" ] || { echo "FAIL: empty backup" >&2; exit 1; }

s3 cp --only-show-errors "$out" "$BUCKET/daily/$name"
# Weekly copy: the first backup of each ISO week (Monday start) that has no weekly copy yet.
# Normally that is Monday's run; a missed day just moves it to the next successful run.
# date differs between GNU (VM) and BSD (macOS): try GNU's -d first, then BSD's -v.
back=$(( $(date -u +%u) - 1 ))
monday=$(date -u -d "-$back days" +%Y%m%d 2>/dev/null || date -u -v-"$back"d +%Y%m%d)
latest_weekly=$(s3 ls "$BUCKET/weekly/" | awk '{print $4}' | grep '^gdm-.*\.dump\.age$' | sort | tail -n 1 || true)
latest_weekly=${latest_weekly#gdm-}
latest_weekly=${latest_weekly%.dump.age}
if [ -z "$latest_weekly" ] || [ "$latest_weekly" -lt "$monday" ]; then
  s3 cp --only-show-errors "$out" "$BUCKET/weekly/$name"
fi
echo "uploaded $name ($(wc -c < "$out" | tr -d ' ') bytes)"

# prune <prefix> <keep>: delete all but the newest <keep> objects (names sort by date).
prune() {
  local prefix=$1 keep=$2 old
  # "all but the newest N" without GNU-only `head -n -N`: awk works the same on BSD and GNU.
  old=$(s3 ls "$BUCKET/$prefix/" | awk '{print $4}' | grep '^gdm-.*\.dump\.age$' | sort | awk -v k="$keep" '{a[NR]=$0} END {for (i = 1; i <= NR - k; i++) print a[i]}' || true)
  for f in $old; do
    echo "pruning $prefix/$f"
    s3 rm --only-show-errors "$BUCKET/$prefix/$f"
  done
}
prune daily 14
prune weekly 8

# Dead-man check (optional): ping only after a fully successful run, so the monitor alerts when
# pings stop (backup failed, timer stopped, VM down). A failed ping never fails the backup.
case "$BACKUP_HEALTHCHECK_URL" in
  "") ;;
  https://*) curl -fsS -m 10 --retry 3 -o /dev/null "$BACKUP_HEALTHCHECK_URL" || echo "WARN: could not ping BACKUP_HEALTHCHECK_URL" >&2 ;;
  *) echo "WARN: BACKUP_HEALTHCHECK_URL must be an https:// URL; not pinged" >&2 ;;
esac
