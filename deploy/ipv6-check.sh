#!/usr/bin/env bash
# Story 103: visitors keep their own address on IPv4 and IPv6 behind caddy (docs/deploy.md, "IPv6 visitors").
#
# Run it with `make deploy-ipv6-check`. It needs only Docker (same on a Mac and on Linux) and changes nothing
# that exists: everything it creates is named gdm-c103-chk-* and is removed at the end, also after a failure.
#
# How: a throwaway docker:29-dind container plays the server. Inside it runs the REAL deploy/compose.yml and
# deploy/Caddyfile (caddy and the network "edge" exactly as in production); only the server image is swapped for
# a tiny stand-in that answers with the address it was given in X-Forwarded-For. Next to the stand-in, on an
# outer network with IPv4 and IPv6, two small containers play visitors with their own addresses.
#
# Checks: (a) two IPv6 visitors arrive with their own, different addresses; (b) an IPv4 visitor arrives with its
# own address; (c) a made-up X-Forwarded-For from a visitor does not get through; (d) only 80/tcp, 443/tcp and
# 443/udp are published, on IPv4 and IPv6, and the server port, the database port and Caddy's admin port do not answer.
#
# Variables (all optional):
#   IPV6_COMPOSE_FILE  compose file to test (default deploy/compose.yml). Point it at a copy of an older file to
#                      see the check fail; the copy needs no other files, the real Caddyfile is used with it.
#   IPV6_SWITCH_FROM   compose file to start from. The script then switches to IPV6_COMPOSE_FILE with the
#                      commands deploy.sh uses, checks that only caddy is restarted, measures how long the site
#                      does not answer, and rolls back.
# Option: --print-dind-digest  prints the current digest of docker:29-dind (to bump the pin below).
set -euo pipefail

# Pinned by digest (multi-arch index, checked 2027-01-02). Bump: make deploy-ipv6-check IPV6_CHECK_ARGS=--print-dind-digest
DIND_IMAGE='docker:29-dind@sha256:2e5afaf0dca61bfd7da2939d4d446772b9fdcd2f9da0d18a4613d4a454dfb30c'

if [ "${1:-}" = "--print-dind-digest" ]; then
  docker buildx imagetools inspect docker:29-dind | sed -n 's/^Digest: *//p' | head -n 1
  exit 0
fi

cd "$(dirname "$0")/.."
COMPOSE_UNDER_TEST=${IPV6_COMPOSE_FILE:-deploy/compose.yml}
SWITCH_FROM=${IPV6_SWITCH_FROM:-}
[ -f "$COMPOSE_UNDER_TEST" ] || { echo "no such compose file: $COMPOSE_UNDER_TEST" >&2; exit 2; }
[ -z "$SWITCH_FROM" ] || [ -f "$SWITCH_FROM" ] || { echo "no such compose file: $SWITCH_FROM" >&2; exit 2; }
[ -f deploy/Caddyfile ] || { echo "run from the repository (deploy/Caddyfile missing)" >&2; exit 2; }

NET=gdm-c103-chk-net
VM=gdm-c103-chk-vm
VA=gdm-c103-chk-a
VB=gdm-c103-chk-b
# Outer network (IPv4 + IPv6 ULA). Addresses are fixed so the answers can be compared exactly.
SUBNET4=10.103.7.0/24
SUBNET6=fd00:103:7::/64
VM4=10.103.7.10
VM6=fd00:103:7::10
A4=10.103.7.21
A6=fd00:103:7::a1
B6=fd00:103:7::b2
B4=10.103.7.22
FAKE=203.0.113.9

caddy_image_of() { sed -n 's/^ *image: *\(caddy:[^ ]*\).*/\1/p' "$1" | head -n 1; }
CADDY_IMAGE=$(caddy_image_of "$COMPOSE_UNDER_TEST")
[ -n "$CADDY_IMAGE" ] || { echo "caddy image not found in $COMPOSE_UNDER_TEST" >&2; exit 2; }
if [ -n "$SWITCH_FROM" ] && [ "$(caddy_image_of "$SWITCH_FROM")" != "$CADDY_IMAGE" ]; then
  echo "the two compose files use different caddy images; the check loads one" >&2; exit 2
fi

cleanup() {
  docker rm -f -v "$VM" "$VA" "$VB" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
}
trap 'rc=$?; cleanup; exit $rc' EXIT
trap 'exit 130' INT TERM
cleanup   # leftovers of an earlier, killed run (only our own names)

fails=0
ok() { echo "ok:   $1"; }
bad() { echo "FAIL: $1" >&2; fails=$((fails + 1)); }
expect_eq() { # description wanted got
  if [ "$3" = "$2" ]; then ok "$1 (server saw $3)"; else bad "$1: wanted '$2', the server saw '${3:-nothing}'"; fi
}

echo "== stand-in server: $DIND_IMAGE"
docker image inspect "$CADDY_IMAGE" >/dev/null 2>&1 || docker pull "$CADDY_IMAGE" >/dev/null
docker network create --ipv6 --subnet "$SUBNET4" --subnet "$SUBNET6" "$NET" >/dev/null
docker run -d --privileged --name "$VM" --network "$NET" --ip "$VM4" --ip6 "$VM6" \
  -e DOCKER_TLS_CERTDIR= "$DIND_IMAGE" >/dev/null
# Visitors: the caddy image only for its busybox (wget, nc); they just sleep.
docker run -d --name "$VA" --network "$NET" --ip "$A4" --ip6 "$A6" --entrypoint sleep "$CADDY_IMAGE" 3600 >/dev/null
docker run -d --name "$VB" --network "$NET" --ip "$B4" --ip6 "$B6" --entrypoint sleep "$CADDY_IMAGE" 3600 >/dev/null

for _ in $(seq 1 60); do docker exec "$VM" docker info >/dev/null 2>&1 && break; sleep 1; done
docker exec "$VM" docker info >/dev/null 2>&1 || { echo "the stand-in's Docker did not start" >&2; exit 1; }
docker save "$CADDY_IMAGE" | docker exec -i "$VM" docker load >/dev/null
# The image may be known in the stand-in by tag only; a reference with a digest is then pulled by compose itself.

# Files in the stand-in: the real Caddyfile, the compose file under test, and the swapped server.
docker exec "$VM" mkdir -p /stack/deploy /stack/web
docker cp deploy/Caddyfile "$VM:/stack/deploy/Caddyfile"
put_compose() { docker cp "$1" "$VM:/stack/deploy/compose.yml"; }
docker exec -i "$VM" sh -c 'cat > /stack/deploy/Server' <<'EOF'
{
	admin off
}
:8080 {
	respond /healthz ok
	respond "server sees: {header.X-Forwarded-For} (sent by {remote_host})"
}
EOF
# Only the server service is replaced: same name, same port, same networks (edge and backend) as in compose.yml.
docker exec -i "$VM" sh -c 'cat > /stack/deploy/override.yml' <<EOF
services:
  server:
    image: $CADDY_IMAGE
    build: !reset null
    environment: !reset null
    depends_on: !reset null
    user: "0"
    command: [caddy, run, --config, /etc/caddy/Server, --adapter, caddyfile]
    volumes: ["./Server:/etc/caddy/Server:ro"]
    tmpfs: [/data, /config]
EOF

# Dummy values only; SITE_DOMAIN=:80 makes the real Caddyfile answer plain HTTP on any host name (no certificates).
dc() {
  docker exec -w /stack/deploy \
    -e SITE_DOMAIN=:80 -e ADMIN_BASIC_AUTH_USER=admin \
    -e 'ADMIN_BASIC_AUTH_HASH=$2a$14$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234' \
    -e POSTGRES_PASSWORD=x -e POSTGRES_APP_PASSWORD=x -e CHIP_HMAC_KEY=x -e PUSH_TOPIC_KEY=x \
    -e ANTHROPIC_API_KEY=x -e ADMIN_TOKEN_HASH=x \
    "$VM" docker compose -f compose.yml -f override.yml "$@"
}
release() { # the command deploy.sh runs
  put_compose "$1"
  dc up -d --no-build --no-deps server caddy >/dev/null 2>"${TMPDIR:-/tmp}/gdm-c103-chk-up.log" \
    || { cat "${TMPDIR:-/tmp}/gdm-c103-chk-up.log" >&2; echo "compose up failed" >&2; exit 1; }
}
seen() { # container url [wget options...]: the address the stand-in server reports
  local c=$1 u=$2; shift 2
  docker exec "$c" wget -q -T 4 -O - "$@" "$u" 2>/dev/null | sed -n 's/^server sees: \(.*\) (sent by .*/\1/p' | head -n 1 || true
}
healthy() { for _ in $(seq 1 30); do [ "$(docker exec "$VA" wget -q -T 2 -O - "http://$VM4/healthz" 2>/dev/null || true)" = ok ] && return 0; sleep 1; done; return 1; }
started() { dc ps -q "$1" | xargs -I{} docker exec "$VM" docker inspect -f '{{.State.StartedAt}}' {}; }

if [ -n "$SWITCH_FROM" ]; then
  echo "== release: $SWITCH_FROM -> $COMPOSE_UNDER_TEST"
  release "$SWITCH_FROM"
  healthy || { echo "the starting stack never became healthy" >&2; exit 1; }
  server_before=$(started server)
  docker exec -d "$VA" sh -c 'echo $$ > /tmp/probe.pid; while :; do if wget -q -T 1 -O /dev/null http://'"$VM4"'/healthz; then s=ok; else s=fail; fi; echo "$(cut -d" " -f1 /proc/uptime) $s"; sleep 0.05; done > /tmp/probe.log 2>&1'
  sleep 2
  release "$COMPOSE_UNDER_TEST"
  healthy || bad "after the release the site does not answer"
  sleep 2
  gap() { docker exec "$VA" sh -c 'kill $(cat /tmp/probe.pid) 2>/dev/null; awk '"'"'$2=="ok"{ if(last!="" && $1-last>max) max=$1-last; last=$1 } END{ printf "%.1f", max+0 }'"'"' /tmp/probe.log'; }
  echo "info: the site was away for about $(gap) seconds during the release (only caddy is recreated)"
  [ "$(started server)" = "$server_before" ] && ok "the server was not restarted by the release" || bad "the release restarted the server"
else
  echo "== release: $COMPOSE_UNDER_TEST"
  release "$COMPOSE_UNDER_TEST"
  healthy || { echo "the stack never became healthy" >&2; exit 1; }
fi

echo "== visitors"
a6=$(seen "$VA" "http://[$VM6]/api/v1/x")
b6=$(seen "$VB" "http://[$VM6]/api/v1/x")
expect_eq "IPv6 visitor A arrives with its own address" "$A6" "$a6"
expect_eq "IPv6 visitor B arrives with its own address" "$B6" "$b6"
[ -n "$a6" ] && [ "$a6" != "$b6" ] && ok "the two IPv6 visitors are told apart" || bad "the two IPv6 visitors look the same ('$a6' and '$b6')"
expect_eq "IPv4 visitor arrives with its own address" "$A4" "$(seen "$VA" "http://$VM4/api/v1/x")"
expect_eq "made-up X-Forwarded-For does not get through (IPv6)" "$A6" "$(seen "$VA" "http://[$VM6]/api/v1/x" --header "X-Forwarded-For: $FAKE")"
expect_eq "made-up X-Forwarded-For does not get through (IPv4)" "$A4" "$(seen "$VA" "http://$VM4/api/v1/x" --header "X-Forwarded-For: $FAKE")"

echo "== from outside"
published=$(docker exec "$VM" docker ps --format '{{.Ports}}' | tr ',' '\n' | sed 's/^ *//')
for fam in v4 v6; do
  if [ "$fam" = v4 ]; then pat='^0\.0\.0\.0:'; else pat='^\[::\]:'; fi
  got=$(printf '%s\n' "$published" | grep -E "$pat" | sed -E 's/^.*:([0-9]+)->[0-9]+\/(tcp|udp)$/\1\/\2/' | LC_ALL=C sort -u | tr '\n' ' ')
  if [ "$got" = "443/tcp 443/udp 80/tcp " ]; then ok "published on $fam: $got"; else bad "published on $fam: '$got', wanted '443/tcp 443/udp 80/tcp '"; fi
done
reach() { docker exec "$VA" sh -c "nc -w 2 '$1' '$2' </dev/null >/dev/null 2>&1"; }
for h in "$VM4" "$VM6"; do
  reach "$h" 80 && ok "$h:80 answers" || bad "$h:80 does not answer"
  for p in 8080 2019 5432; do reach "$h" "$p" && bad "$h:$p answers from outside" || ok "$h:$p does not answer"; done
done

if [ -n "$SWITCH_FROM" ]; then
  echo "== rollback: $COMPOSE_UNDER_TEST -> $SWITCH_FROM"
  release "$SWITCH_FROM"
  healthy && ok "the site answers after the rollback" || bad "the site does not answer after the rollback"
  [ "$(started server)" = "$server_before" ] && ok "the rollback did not restart the server" || bad "the rollback restarted the server"
fi

if [ "$fails" -gt 0 ]; then echo "deploy-ipv6-check: $fails check(s) FAILED" >&2; exit 1; fi
echo "deploy-ipv6-check: OK"
