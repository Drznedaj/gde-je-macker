#!/usr/bin/env bash
# Self-test for deploy/deploy.sh: the forced command and the commit checks. Needs only bash and git
# (no docker, no VM): it works on a copy of the script in a throwaway git repo with a local "origin".
# Run: make deploy-forced-selftest
set -u
SRC=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
fails=0
ok() { echo "ok:   $1"; }
bad() { echo "FAIL: $1" >&2; fails=$((fails + 1)); }

# expect <name> <expected exit code> <command...>  (stdout/stderr go to $T/out)
expect() {
  local name=$1 want=$2; shift 2
  "$@" > "$T/out" 2>&1
  local rc=$?
  if [ "$rc" -eq "$want" ]; then ok "$name (exit $rc)"; else bad "$name: exit $rc, wanted $want"; sed 's/^/      /' "$T/out" >&2; fi
}

# ---- throwaway origin and checkout ----
G=(git -c user.name=t -c user.email=t@example.test -c commit.gpgsign=false)
"${G[@]}" init -q -b main --bare "$T/origin.git" || exit 1
"${G[@]}" clone -q "$T/origin.git" "$T/vm" 2>/dev/null || exit 1
cd "$T/vm" || exit 1
mkdir -p deploy migrations
cp "$SRC/deploy/deploy.sh" deploy/deploy.sh
echo "caddy:2.11.9-alpine" > deploy/Caddyfile
echo "services: {}" > deploy/compose.yml
echo "-- +goose Up" > migrations/0001_init.sql
"${G[@]}" add . && "${G[@]}" commit -q -m c1 && C1=$("${G[@]}" rev-parse HEAD)
echo "-- +goose Up" >> migrations/0001_init.sql
echo "-- +goose Up
SELECT 1;" > migrations/0002_x.sql
"${G[@]}" add . && "${G[@]}" commit -q -m c2 && C2=$("${G[@]}" rev-parse HEAD)
"${G[@]}" push -q origin HEAD:main 2>/dev/null
# a commit that is NOT on main
"${G[@]}" checkout -q -b side && echo x > side.txt && "${G[@]}" add . && "${G[@]}" commit -q -m side && CSIDE=$("${G[@]}" rev-parse HEAD)
"${G[@]}" push -q origin side 2>/dev/null
"${G[@]}" checkout -q --detach "$C2"
printf 'ENV=dryrun\n' > deploy/.env  # untracked: dry-run mode skips the production-host marker

# ---- stub git/docker that record any call: the rejected inputs must never reach them ----
mkdir "$T/stubs"
for b in git docker flock; do
  printf '#!/bin/sh\necho "$0 $*" >> "%s/called"\nexit 99\n' "$T/stubs" > "$T/stubs/$b"
  chmod +x "$T/stubs/$b"
done
run_forced() { # run_forced <SSH_ORIGINAL_COMMAND> [extra args]
  local cmd=$1; shift
  env PATH="$T/stubs:$PATH" SSH_ORIGINAL_COMMAND="$cmd" bash deploy/deploy.sh --forced "$@"
}
reject() { # reject <name> <input>
  rm -f "$T/stubs/called" "$T/pwned"
  expect "forced rejects: $1" 2 run_forced "$2"
  if [ -e "$T/stubs/called" ] || [ -e "$T/pwned" ]; then bad "forced input '$1' reached git/docker or ran a command"; fi
}
S=$C2
reject "empty" ""
reject "branch name" "main"
reject "short sha" "${S:0:7}"
reject "39 hex" "${S:0:39}"
reject "41 hex" "${S}a"
reject "uppercase" "$(printf '%s' "$S" | tr 'a-f' 'A-F')"
reject "sha and command" "$S; touch $T/pwned"
reject "sha and and" "$S && touch $T/pwned"
reject "sha and pipe" "$S | touch $T/pwned"
reject "command substitution" "\$(touch $T/pwned)"
reject "backticks" "\`touch $T/pwned\`"
reject "trailing newline" "$S
"
reject "newline then command" "$S
touch $T/pwned"
reject "two ids" "$S $S"
reject "leading space" " $S"
reject "option" "--check-only"
reject "option and id" "--allow-older $S"
reject "ref syntax" "$S^{commit}"
reject "path traversal" "../../$S"
reject "quoted" "'$S'"
rm -f "$T/stubs/called"
expect "forced rejects: no SSH_ORIGINAL_COMMAND" 2 env -u SSH_ORIGINAL_COMMAND PATH="$T/stubs:$PATH" bash deploy/deploy.sh --forced
expect "forced rejects: extra argument" 2 run_forced "$S" "$S"
expect "forced rejects: extra option" 2 run_forced "$S" --allow-older
[ ! -e "$T/stubs/called" ] || bad "a forced rejection called git, docker or flock"
expect "manual rejects: abbreviated id" 2 bash deploy/deploy.sh --check-only "${S:0:10}"
expect "manual rejects: unknown option" 2 bash deploy/deploy.sh --evil "$S"

# ---- story 065: REDIRECT_DOMAINS check of step 5 (redirect_check, sourced from deploy.sh; runs nothing else) ----
rc_ok() { expect "redirect_check accepts: $2" 0 bash -c '. deploy/deploy.sh; redirect_check "$@"' _ "$1" "$2"; }
rc_no() { expect "redirect_check refuses: $2 (site '$1')" 1 bash -c '. deploy/deploy.sh; redirect_check "$@"' _ "$1" "$2"; }
rc_ok gdejemacker.rs ""
rc_ok "" ""
rc_ok "not a host!" ""
rc_ok gdejemacker.rs "www.gdejemacker.rs gdejemacker.com www.gdejemacker.com xn--80afdeab8ao3b5d4j.xn--90a3ac www.xn--80afdeab8ao3b5d4j.xn--90a3ac"
rc_ok gdejemacker.rs "http://old.example.org https://x.example.org"
rc_ok localhost "www.localhost"
for bad in "http://" "https://" ":80" "a.example.org:8080" "a.example.org/x" "http://a.example.org/x" "*" "*.example.org" "a.example.org,b.example.org" "a.example.org {" "ftp://a.example.org" "-a.example.org" "a..example.org" "a.example.org;x" 'a$b.example.org' " "; do
  rc_no gdejemacker.rs "$bad"
done
rc_no "" "a.example.org"
rc_no "http://gdejemacker.rs" "a.example.org"
rc_no "gdejemacker.rs:443" "a.example.org"
rc_no "a b" "a.example.org"

# ---- commit checks (--check-only: fetch and validate, change nothing) ----
expect "check-only: id on origin/main" 0 bash deploy/deploy.sh --check-only "$C2"
expect "check-only: refuses older id without --allow-older" 1 bash deploy/deploy.sh --check-only "$C1"
grep -q "older than the deployed" "$T/out" || bad "older-id refusal has no explanation"
expect "check-only: --allow-older accepts the older id" 0 bash deploy/deploy.sh --check-only --allow-older "$C1"
expect "check-only: commit not on origin/main" 1 bash deploy/deploy.sh --check-only "$CSIDE"
grep -q "not on origin/main" "$T/out" || bad "side-branch refusal has no explanation"
expect "check-only: unknown commit" 1 bash deploy/deploy.sh --check-only 0123456789abcdef0123456789abcdef01234567
before=$("${G[@]}" rev-parse HEAD)
[ "$before" = "$C2" ] || bad "check-only moved HEAD"

# a release that tracks web/tiles or deploy/.env is refused
"${G[@]}" checkout -q -B main "$C2" && mkdir -p web/tiles && echo x > web/tiles/serbia.pmtiles
"${G[@]}" add -f web/tiles/serbia.pmtiles && "${G[@]}" commit -q -m tiles && C3=$("${G[@]}" rev-parse HEAD)
"${G[@]}" push -q origin main 2>/dev/null
"${G[@]}" checkout -q --detach "$C2"
expect "check-only: commit that tracks web/tiles" 1 bash deploy/deploy.sh --check-only "$C3"
grep -q "tracks web/tiles" "$T/out" || bad "tracked-tiles refusal has no explanation"

# a checkout with local changes is refused
echo "local edit" >> deploy/Caddyfile
expect "check-only: tracked file modified on the VM" 1 bash deploy/deploy.sh --check-only "$C2"
"${G[@]}" checkout -q -- deploy/Caddyfile

# ---- story 081: nothing to deploy when only docs/rules changed since the RUNNING commit ----
# Fake docker: reports a running server container on image gdm-server:$FAKE_TAG. flock always succeeds.
mkdir "$T/fake"
printf '#!/bin/sh\ncase "$*" in\n  *" ps "*) echo fakecid ;;\n  inspect*) echo "gdm-server:$FAKE_TAG" ;;\nesac\nexit 0\n' > "$T/fake/docker"
printf '#!/bin/sh\nexit 0\n' > "$T/fake/flock"
chmod +x "$T/fake/docker" "$T/fake/flock"
# History on main, forked from C2: D1 docs only; D2 web + docs; D3 docs only; D4 unknown top-level
# path; D5 moves a file from web/ to docs/.
"${G[@]}" checkout -q -B main "$C2"
mkdir -p docs web foo
echo a > docs/a.md && echo r > README.md && "${G[@]}" add docs README.md && "${G[@]}" commit -q -m d1 && D1=$("${G[@]}" rev-parse HEAD)
echo b > web/a.js && echo c >> docs/a.md && "${G[@]}" add docs web && "${G[@]}" commit -q -m d2 && D2=$("${G[@]}" rev-parse HEAD)
echo d >> docs/a.md && "${G[@]}" add docs && "${G[@]}" commit -q -m d3 && D3=$("${G[@]}" rev-parse HEAD)
echo e > foo/x.txt && "${G[@]}" add foo && "${G[@]}" commit -q -m d4 && D4=$("${G[@]}" rev-parse HEAD)
"${G[@]}" mv web/a.js docs/a.js && "${G[@]}" commit -q -m d5 && D5=$("${G[@]}" rev-parse HEAD)
"${G[@]}" push -q -f origin main 2>/dev/null
# decide <running commit> <image tag> <new commit> [extra option]: sets $T/out via --check-only
decide() {
  "${G[@]}" checkout -q --detach "$1"
  env PATH="$T/fake:$PATH" FAKE_TAG="$2" bash deploy/deploy.sh --check-only ${4:+"$4"} "$3" > "$T/out" 2>&1
}
check_decision() { # check_decision <name> <skip|release> <running> <tag> <new> [option]
  local name=$1 want=$2
  decide "$3" "$4" "$5" "${6-}"
  if [ "$want" = skip ]; then
    grep -q "decision: nothing to deploy: only docs/rules changed since $3" "$T/out" && ok "$name" || { bad "$name: expected skip"; sed 's/^/      /' "$T/out" >&2; }
  else
    grep -q "decision: release" "$T/out" && ok "$name" || { bad "$name: expected release"; sed 's/^/      /' "$T/out" >&2; }
  fi
}
check_decision "skip: docs and README only" skip "$C2" "$C2" "$D1"
check_decision "release: docs plus web/" release "$D1" "$D1" "$D2"
check_decision "release: docs-only after a code commit that never went live" release "$C2" "$C2" "$D3"
check_decision "skip: docs-only after the code commit went live" skip "$D2" "$D2" "$D3"
check_decision "release: unknown top-level path" release "$D3" "$D3" "$D4"
check_decision "release: file moved from web/ to docs/" release "$D4" "$D4" "$D5"
check_decision "release: running image tag differs from the checkout" release "$D2" "$C2" "$D3"
check_decision "release: no known running server image" release "$D2" "" "$D3"
check_decision "release: --allow-older never skips" release "$D2" "$D2" "$D3" --allow-older
check_decision "release: same commit again" release "$D2" "$D2" "$D2"

# A real (not check-only) skip run: exit 0, nothing but the read-only container lookups is touched.
"${G[@]}" checkout -q --detach "$C2"
expect "skip run: docs-only release exits 0" 0 env PATH="$T/fake:$PATH" FAKE_TAG="$C2" bash deploy/deploy.sh "$D1"
grep -q "nothing to deploy: only docs/rules changed since $C2" "$T/out" || bad "skip run did not log the reason"
[ "$("${G[@]}" rev-parse HEAD)" = "$C2" ] || bad "skip run moved the checkout"
grep -q "deployed: $C2" "$T/out" || bad "skip run did not log the deployed commit first"

# without the production marker (and without ENV=dryrun) the script refuses on a dev machine
if [ ! -e /etc/gde-je-macker/production ]; then
  rm deploy/.env
  expect "refuses on a host without the production marker" 1 bash deploy/deploy.sh --check-only "$C2"
  grep -q "not the production host" "$T/out" || bad "marker refusal has no explanation"
  printf 'COMPOSE_OVERRIDE=deploy/compose.dev.yml\n' > deploy/.env
  expect "refuses COMPOSE_OVERRIDE without ENV=dryrun" 1 bash deploy/deploy.sh --check-only "$C2"
else
  echo "skip: marker tests (this host has /etc/gde-je-macker/production)"
fi

if [ "$fails" -ne 0 ]; then echo "deploy-forced-selftest: $fails FAILED" >&2; exit 1; fi
echo "OK: deploy.sh forced-command and commit checks"
