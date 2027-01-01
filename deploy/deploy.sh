#!/usr/bin/env bash
# Release one commit of origin/main on the production VM (story 067). Runs as the `deploy` user.
#
#   Automatic (GitHub Actions): authorized_keys forces this script for the deploy key:
#       command="/opt/gde-je-macker/deploy/deploy.sh --forced",restrict ssh-ed25519 AAAA...
#     The commit id comes from SSH_ORIGINAL_COMMAND and must be EXACTLY one 40-character lowercase
#     hex string. Anything else (flags, spaces, newlines, shell syntax, a short id, a branch name)
#     is rejected before git or docker is touched. Older commits than the deployed one are refused.
#   Manual, on the VM:   bash deploy/deploy.sh [--allow-older] [--check-only] <40-hex commit id>
#     --allow-older  lets you go back to an older commit (manual rollback; never in forced mode)
#     --check-only   fetch, validate and show what would change; changes nothing
#
# What a run does, in order (any failure before "switch" changes nothing running):
#   1 one run at a time (flock); 2 fetch, the commit must be on origin/main; 3 if every path changed
#   since the running commit is docs/rules only (docs/, .claude/, .github/, mobile/, CLAUDE.md,
#   README.md, CONTRIBUTING.md, LICENSE, .gitignore, .mcp.json), the server image tag is the running
#   commit and --allow-older is not used: log "nothing to deploy" and exit 0, nothing touched (a
#   failed diff or any other path releases; --check-only reports the same decision); 4 pull the
#   server image (ghcr.io, tagged with the commit); 5 validate the new compose file and Caddyfile;
#   6 migrations: if new files exist, take a backup (stop if it fails), then apply each one once, in
#   order, in a transaction, recorded in schema_migrations with its checksum; 7 switch checkout and
#   the server/caddy containers; 8 health check; on failure go back to the previous commit and image
#   and exit 1; 9 keep the 5 newest server images.
# Never touched: web/tiles/, deploy/.env, the database volume. The db container is not recreated.
# Schema rule (docs/deploy.md): a migration must work with the previous server version.
set -euo pipefail
# An SSH drop must not kill a deploy half way: ignore hang-up and broken pipe.
trap '' HUP PIPE

log() { printf '%s\n' "$*" || true; }
die() { log "FAIL: $*" >&2 || true; exit "${2:-1}"; }
reject() { log "REJECTED: $1" >&2 || true; exit 2; }

# Exactly 40 lowercase hex characters, nothing else (no newline, no space).
valid_sha() {
  [ "${#1}" -eq 40 ] || return 1
  case "$1" in *[!0-9a-f]*) return 1 ;; esac
  return 0
}

# Story 065: REDIRECT_DOMAINS must be empty or space-separated entries of the form [http://|https://]hostname
# (letters, digits, hyphens, dots; no port, path, wildcard or bare scheme), and then SITE_DOMAIN must be a
# plain host name too. Used by step 5; deploy-selftest.sh sources this file to test it.
redirect_check() { # redirect_check <site domain> <list>
  local host_re='([a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)*'
  local site=$1 h
  local -a items
  [ -n "$2" ] || return 0
  [[ $site =~ ^$host_re$ ]] || return 1
  read -r -a items <<< "$2"
  [ "${#items[@]}" -gt 0 ] || return 1
  for h in "${items[@]}"; do
    [[ $h =~ ^(https?://)?$host_re$ ]] || return 1
  done
  return 0
}
# Sourced (by the self-test): stop after the definitions above. Never true when the script is run.
[[ "${BASH_SOURCE[0]}" != "$0" ]] && return 0

# ---- 1. read the request (before anything else runs) ----
MODE=manual
ALLOW_OLDER=0
CHECK_ONLY=0
SHA=
if [ "${1-}" = "--forced" ]; then
  MODE=forced
  [ "$#" -eq 1 ] || reject "the forced command takes no arguments"
  [ "${SSH_ORIGINAL_COMMAND+set}" = set ] || reject "no commit id given (send exactly one 40-character commit id)"
  SHA=${SSH_ORIGINAL_COMMAND}
else
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --allow-older) ALLOW_OLDER=1 ;;
      --check-only) CHECK_ONLY=1 ;;
      -*) reject "unknown option" ;;
      *) [ -z "$SHA" ] || reject "give exactly one commit id"; SHA=$1 ;;
    esac
    shift
  done
fi
valid_sha "$SHA" || reject "the argument must be one full 40-character lowercase hex commit id (got ${#SHA} characters)"

cd "$(dirname "$0")/.."

# ---- environment, guards ----
ENV_FILE=${ENV_FILE:-deploy/.env}
# Value of KEY in the env file: last line wins; CR, " # comment", spaces and quotes removed.
envval() {
  sed -n "s/^$1=//p" "$ENV_FILE" | tail -n 1 | tr -d '\r' |
    sed -E "s/[[:space:]]+#.*\$//; s/^[[:space:]]+//; s/[[:space:]]+\$//; s/^\"(.*)\"\$/\\1/; s/^'(.*)'\$/\\1/"
}
RUN_ENV=
COMPOSE_OVERRIDE=
if [ -f "$ENV_FILE" ]; then
  RUN_ENV=$(envval ENV)
  COMPOSE_OVERRIDE=$(envval COMPOSE_OVERRIDE)
fi
# Dry-run settings are accepted only when the env file says ENV=dryrun.
if [ "$RUN_ENV" != "dryrun" ] && [ -n "$COMPOSE_OVERRIDE" ]; then
  die "COMPOSE_OVERRIDE is a local dry-run setting and is refused unless ENV=dryrun is set"
fi
# This script changes a running production stack: refuse on any other machine (same marker as the db-* guards).
if [ "$RUN_ENV" != "dryrun" ] && [ ! -f /etc/gde-je-macker/production ]; then
  die "this is not the production host (/etc/gde-je-macker/production is missing); nothing was changed"
fi

DC=(docker compose -f deploy/compose.yml)
[ -z "$COMPOSE_OVERRIDE" ] || DC+=(-f "$COMPOSE_OVERRIDE")

# ---- 2. one run at a time ----
if [ "$CHECK_ONLY" -eq 0 ]; then
  command -v flock >/dev/null || die "flock is not installed (apt-get install util-linux)"
  LOCK=$(git rev-parse --absolute-git-dir)/gdm-deploy.lock
  exec 9>"$LOCK"
  flock -w 300 9 || die "another deploy is still running (waited 5 minutes); nothing was changed"
fi

TMP=$(mktemp -d)
cleanup() { rm -rf "$TMP"; rm -f deploy/.compose.new.yml; }
trap cleanup EXIT

# ---- 3. the commit must be on origin/main ----
log "fetching origin/main"
git fetch --no-tags origin '+refs/heads/main:refs/remotes/origin/main' || die "git fetch failed; nothing was changed"
git cat-file -e "${SHA}^{commit}" 2>/dev/null || die "commit $SHA is unknown after fetching origin"
git merge-base --is-ancestor "$SHA" refs/remotes/origin/main || die "commit $SHA is not on origin/main; refused"
PREV=$(git rev-parse HEAD)
if [ "$SHA" != "$PREV" ] && git merge-base --is-ancestor "$SHA" "$PREV"; then
  if [ "$MODE" = forced ] || [ "$ALLOW_OLDER" -ne 1 ]; then
    die "commit $SHA is older than the deployed $PREV; use 'bash deploy/deploy.sh --allow-older $SHA' on the VM to go back on purpose"
  fi
fi
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  die "the checkout has local changes to tracked files; refusing to switch (nothing was changed)"
fi
# The release must never carry the map tiles or the secrets file (they are untracked, local to the VM).
if [ -n "$(git ls-tree -r --name-only "$SHA" -- web/tiles deploy/.env)" ]; then
  die "commit $SHA tracks web/tiles or deploy/.env; refused"
fi
# Migration files of the new commit (not migrations/dev/), in name order.
git ls-tree --name-only "$SHA" migrations/ | grep -E '^migrations/[0-9]{4}_[A-Za-z0-9_.-]+\.sql$' | LC_ALL=C sort > "$TMP/files" || true

# What runs now (for rollback, and for the "nothing to deploy" decision).
PREV_IMAGE=
PREV_TAG=
cid=$("${DC[@]}" ps -q server 2>/dev/null | head -n 1 || true)
if [ -n "$cid" ]; then
  ref=$(docker inspect --format '{{.Config.Image}}' "$cid" 2>/dev/null || true)
  case "${ref##*/}" in
    *:*) PREV_IMAGE=${ref%:*}; PREV_TAG=${ref##*:} ;;
  esac
fi

# Paths that have no effect on the running server. Anything else, and anything unknown, is a release.
noeffect_path() {
  case "$1" in
    docs/*|.claude/*|.github/*|mobile/*) return 0 ;;
    CLAUDE.md|README.md|CONTRIBUTING.md|LICENSE|.gitignore|.mcp.json) return 0 ;;
  esac
  return 1
}
# Succeeds (skip) only when every path changed between the running commit and the new one is on the
# list above, the server image tag is the running commit, and --allow-older is not used.
# Any doubt (diff fails, empty diff, other image tag) means release as before.
SKIP_REASON=
only_noeffect_changes() {
  [ "$ALLOW_OLDER" -eq 0 ] || return 1
  [ "$PREV_TAG" = "$PREV" ] || return 1
  git diff --name-only --no-renames -z "$PREV" "$SHA" > "$TMP/changed" 2>/dev/null || return 1
  local p n=0
  while IFS= read -r -d '' p; do
    n=$((n + 1))
    noeffect_path "$p" || return 1
  done < "$TMP/changed"
  [ "$n" -gt 0 ] || return 1
  SKIP_REASON="only docs/rules changed since $PREV"
  return 0
}

if [ "$CHECK_ONLY" -eq 1 ]; then
  log "OK: $SHA is on origin/main; deployed is $PREV"
  log "changes (migrations, Caddyfile, compose) from the deployed commit:"
  git diff --name-status "$PREV" "$SHA" -- migrations deploy/Caddyfile deploy/compose.yml || true
  if only_noeffect_changes; then
    log "decision: nothing to deploy: $SKIP_REASON"
  else
    log "decision: release"
  fi
  log "(check only: nothing was changed)"
  exit 0
fi

# ---- image name ----
if [ "$RUN_ENV" = dryrun ]; then
  IMAGE=gdm-server # built locally in a dry run, nothing is pulled
else
  IMAGE=$(envval GDM_IMAGE_REPO)
  if [ -z "$IMAGE" ]; then
    url=$(git remote get-url origin)
    url=${url%.git}
    repo=${url##*/}
    rest=${url%/*}
    owner=${rest##*[/:]}
    IMAGE=$(printf 'ghcr.io/%s/%s/server' "$owner" "$repo" | tr 'A-Z' 'a-z')
  fi
  case "$IMAGE" in
    *[!a-z0-9._/-]*|"") die "cannot work out the image name (set GDM_IMAGE_REPO in deploy/.env)" ;;
  esac
fi
TAG=$SHA

# dc: compose with the image the caller selected. The shell value beats SERVER_TAG in deploy/.env.
dc() { SERVER_IMAGE=$IMAGE SERVER_TAG=$TAG "${DC[@]}" "$@"; }
psql_db() { dc exec -T db psql -U macker -d macker -X -v ON_ERROR_STOP=1 "$@"; }
sha256() { if command -v sha256sum >/dev/null; then sha256sum | cut -d' ' -f1; else shasum -a 256 | cut -d' ' -f1; fi; }

log "deployed: $PREV (image ${PREV_IMAGE:-none}:${PREV_TAG:-none}); releasing: $SHA"

# ---- 3b. nothing to deploy? (no pull, backup, migration, checkout switch or container change) ----
if only_noeffect_changes; then
  log "nothing to deploy: $SKIP_REASON"
  exit 0
fi

# ---- 4. image ----
if [ "$RUN_ENV" = dryrun ]; then
  dc build server >/dev/null || die "dry-run image build failed; nothing was changed"
else
  docker pull -q "$IMAGE:$TAG" >/dev/null || die "cannot pull $IMAGE:$TAG (is the package public and the build finished?); nothing was changed"
  want=$(docker image inspect --format '{{.Architecture}}' "$IMAGE:$TAG")
  have=$(docker info --format '{{.Architecture}}')
  case "$have" in x86_64) have=amd64 ;; aarch64) have=arm64 ;; esac
  [ "$want" = "$have" ] || die "image is built for $want but this VM is $have (set the repository variable DEPLOY_PLATFORM); nothing was changed"
fi

# ---- 5. validate the new compose file and Caddyfile (nothing running is touched yet) ----
git show "$SHA:deploy/compose.yml" > deploy/.compose.new.yml
NEWC=(docker compose -f deploy/.compose.new.yml)
[ -z "$COMPOSE_OVERRIDE" ] || NEWC+=(-f "$COMPOSE_OVERRIDE")
SERVER_IMAGE=$IMAGE SERVER_TAG=$TAG "${NEWC[@]}" config --quiet || die "the new deploy/compose.yml is invalid (or needs a variable missing from deploy/.env); nothing was changed"
rm -f deploy/.compose.new.yml

git show "$SHA:deploy/Caddyfile" > "$TMP/Caddyfile"
CADDY_IMG=$(git show "$SHA:deploy/compose.yml" | sed -n 's/^ *image: *\(caddy:[^ ]*\).*/\1/p' | head -n 1)
[ -n "$CADDY_IMG" ] || die "caddy image not found in the new deploy/compose.yml"
# Story 065: the redirect hosts are checked with their real value (a bad one must fail here, before the
# switch), empty or unset as compose.yml renders it. Only host-name characters are allowed in it.
RD=
[ ! -f "$ENV_FILE" ] || RD=$(envval REDIRECT_DOMAINS)
SD=
[ ! -f "$ENV_FILE" ] || SD=$(envval SITE_DOMAIN)
# The real site name is used too, so a redirect host that repeats it is caught here.
redirect_check "$SD" "$RD" || die "REDIRECT_DOMAINS in $ENV_FILE must be space-separated host names (optionally with http:// or https://), and SITE_DOMAIN a plain host name; nothing was changed"
[ -n "$RD" ] || RD=http://redirect-unused.invalid
[[ $SD =~ ^[a-zA-Z0-9.-]+$ ]] || SD=example.test   # only reached with an empty list: as before, a dummy name
# Syntax check only: a dummy value stands in for the admin password hash.
docker run --rm -v "$TMP/Caddyfile:/etc/caddy/Caddyfile:ro" \
  -e "SITE_DOMAIN=$SD" -e ADMIN_BASIC_AUTH_USER=admin -e "REDIRECT_DOMAINS=$RD" \
  -e 'ADMIN_BASIC_AUTH_HASH=$2a$14$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234' \
  "$CADDY_IMG" caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 \
  || die "the new Caddyfile is invalid; nothing was changed"
log "validated: compose file, Caddyfile"

# ---- 6. migrations ----
tracked=$(psql_db -qAt -c "SELECT to_regclass('public.schema_migrations') IS NOT NULL") || die "cannot reach the database; nothing was changed"
: > "$TMP/applied"
if [ "$tracked" = t ]; then
  psql_db -qAt -F ' ' -c "SELECT filename, checksum FROM schema_migrations ORDER BY filename" > "$TMP/applied"
fi
if [ ! -s "$TMP/applied" ]; then
  # No table, or an empty one (a failed earlier bootstrap): if posts exists, 0001 was applied by migrate.sh
  # before story 067 and only its record is missing.
  has_posts=$(psql_db -qAt -c "SELECT to_regclass('public.posts') IS NOT NULL")
  [ "$has_posts" = t ] || die "the database is empty: run deploy/migrate.sh once (first deploy); nothing was changed"
  # Record it with the checksum of the file as it was in the deployed checkout.
  base=migrations/0001_init.sql
  base_sum=$(git show "$PREV:$base" | sha256)
  new_sum=$(git show "$SHA:$base" | sha256)
  [ "$base_sum" = "$new_sum" ] || die "$base changed since the first deploy; an applied migration must never be edited (add a new file); nothing was changed"
  # SQL goes on stdin (psql does not expand :'var' inside -c); table and record in ONE transaction.
  printf '%s\n' \
    "CREATE TABLE IF NOT EXISTS schema_migrations (filename text PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now());" \
    "INSERT INTO schema_migrations (filename, checksum) VALUES (:'fname', :'csum') ON CONFLICT DO NOTHING;" |
    psql_db -q --single-transaction -v fname=0001_init.sql -v csum="$base_sum" || die "cannot record 0001; nothing was changed"
  echo "0001_init.sql $base_sum" > "$TMP/applied"
  log "recorded 0001_init.sql as already applied"
fi

: > "$TMP/pending"
last_applied=$(awk 'END{print $1}' "$TMP/applied")
while IFS= read -r path; do
  [ -n "$path" ] || continue
  name=${path#migrations/}
  sum=$(git show "$SHA:$path" | sha256)
  old=$(awk -v n="$name" '$1==n{print $2}' "$TMP/applied")
  if [ -n "$old" ]; then
    [ "$old" = "$sum" ] || die "$name was already applied and has changed; refused (add a new migration file instead). Nothing was changed."
  else
    if [ -n "$last_applied" ] && [ "$name" \< "$last_applied" ]; then
      die "$name sorts before the last applied migration $last_applied; refused. Nothing was changed."
    fi
    echo "$name" >> "$TMP/pending"
  fi
done < "$TMP/files"

backup_db() {
  if [ "$RUN_ENV" = dryrun ] && [ "$(envval DRYRUN_SKIP_BACKUP)" = 1 ]; then
    log "dry run: backup skipped"
    return 0
  fi
  bash deploy/backup.sh
}

if [ -s "$TMP/pending" ]; then
  log "new migrations: $(tr '\n' ' ' < "$TMP/pending")"
  backup_db || die "the backup failed; no migration was applied and nothing was switched"
  while IFS= read -r name; do
    log "applying $name"
    body=$(git show "$SHA:migrations/$name" | awk '/-- \+goose Up/{u=1;next} /-- \+goose Down/{u=0} u && !/-- \+goose/{print}')
    [ -n "$body" ] || die "$name has no '-- +goose Up' section"
    sum=$(git show "$SHA:migrations/$name" | sha256)
    # The record is written in the same transaction as the migration.
    { printf "SET lock_timeout = '15s';\n%s\n;\n" "$body"
      printf "INSERT INTO schema_migrations (filename, checksum) VALUES (:'fname', :'csum');\n"; } |
      psql_db -q --single-transaction -v fname="$name" -v csum="$sum" \
      || die "$name failed and was rolled back; the old release keeps running"
  done < "$TMP/pending"
else
  log "no new migrations"
fi

# ---- 7. switch, health check, roll back on failure ----
healthy() { # 90 s at most; the server must answer /healthz 3 times in a row, on the expected image, without restarting
  local deadline=$((SECONDS + 90)) streak=0 sid img want="$1" restarts first=
  while [ "$SECONDS" -lt "$deadline" ]; do
    sid=$("${DC[@]}" ps -q server 2>/dev/null | head -n 1 || true)
    img=
    [ -z "$sid" ] || img=$(docker inspect --format '{{.Config.Image}}' "$sid" 2>/dev/null || true)
    restarts=
    [ -z "$sid" ] || restarts=$(docker inspect --format '{{.RestartCount}}' "$sid" 2>/dev/null || true)
    [ -z "$first" ] && first=$restarts
    if [ "$img" = "$want" ] && [ "$restarts" = "$first" ] &&
       dc exec -T caddy wget -q -T 5 -O /dev/null http://server:8080/healthz >/dev/null 2>&1; then
      streak=$((streak + 1))
      [ "$streak" -ge 3 ] && return 0
    else
      streak=0
      first=$restarts
    fi
    sleep 3
  done
  return 1
}

# The Caddyfile is a single-file bind mount; a git checkout replaces the file (new inode), so the
# running Caddy may still see the old one. Caddy has `admin off` (no reload possible): when the file
# changed in this release or the container sees a stale copy, recreate caddy (certificates live in a volume).
CADDY_CHANGED=0
git diff --quiet "$PREV" "$SHA" -- deploy/Caddyfile || CADDY_CHANGED=1
caddy_sync() {
  if [ "$CADDY_CHANGED" = 1 ] || ! dc exec -T caddy cat /etc/caddy/Caddyfile 2>/dev/null | cmp -s - deploy/Caddyfile; then
    log "recreating caddy to load the Caddyfile"
    dc up -d --no-build --no-deps --force-recreate caddy >/dev/null || return 1
    sleep 5
  fi
  dc exec -T caddy cat /etc/caddy/Caddyfile 2>/dev/null | cmp -s - deploy/Caddyfile || return 1
  dc exec -T caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 || return 1
}

release() { # the part that can be rolled back
  git checkout -q --detach "$SHA" || return 1
  dc up -d --no-build --no-deps server caddy >/dev/null || return 1
  caddy_sync || return 1
  healthy "$IMAGE:$TAG" || return 1
}

log "switching to $SHA"
if ! release; then
  log "UNHEALTHY: rolling back to $PREV" >&2
  git checkout -q --detach "$PREV" || log "could not check out $PREV" >&2
  if [ -n "$PREV_IMAGE" ]; then
    IMAGE=$PREV_IMAGE
    TAG=$PREV_TAG
    # Health first, then the message: it must tell the truth.
    { dc up -d --no-build --no-deps server caddy >/dev/null && caddy_sync; } || true
    if healthy "$IMAGE:$TAG"; then
      log "rolled back: $PREV is serving again" >&2
    else
      log "ROLLBACK FAILED: check 'docker compose -f deploy/compose.yml ps' and the logs on the VM" >&2
    fi
  else
    log "no previous image is known: the checkout is back at $PREV, the containers need a manual look" >&2
  fi
  exit 1
fi
log "healthy: $SHA is serving"

# ---- 8. keep the 5 newest server images (never the running or previous one) ----
prune_images() {
  local repo t n
  for repo in "$IMAGE" gdm-server; do
    [ "$repo" = "${prune_seen-}" ] && continue
    prune_seen=$repo
    n=0
    # `docker image ls` lists newest first.
    for t in $(docker image ls "$repo" --format '{{.Tag}}' 2>/dev/null); do
      [ "$t" != "<none>" ] || continue
      n=$((n + 1))
      [ "$n" -gt 5 ] || continue
      [ "$t" != "$TAG" ] && [ "$t" != "$PREV_TAG" ] || continue
      docker image rm "$repo:$t" >/dev/null 2>&1 || true
    done
  done
}
prune_images || true
log "OK: deployed $SHA"
