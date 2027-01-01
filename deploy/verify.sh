#!/usr/bin/env bash
# Post-deploy checks against a running site. Prints PASS/FAIL (or SKIP) per check and exits
# non-zero if any check FAILS.
#
# Usage: bash deploy/verify.sh https://example.org
# Env:   CACERT=/path/root.crt  trust an extra CA (Caddy's internal CA in the local dry run)
#        REDIRECT_HOSTS="a b"   optional: also check these redirect-only hosts (story 065)
#        SKIP_PORT_CHECKS=1     skip the closed-port checks (local runs, where a dev
#                               Postgres may legitimately listen on 5432)
set -u

URL=${1:-}
case "$URL" in
  https://*) ;;
  *) echo "usage: $0 https://<domain>" >&2; exit 2 ;;
esac
URL=${URL%/}
hostport=${URL#https://}
hostport=${hostport%%/*}
host=${hostport%%:*}

curl_opts=(-sS --max-time 15)
[ -n "${CACERT:-}" ] && curl_opts+=(--cacert "$CACERT")

fails=0
pass() { echo "PASS  $1"; }
fail() { echo "FAIL  $1${2:+ ($2)}"; fails=$((fails + 1)); }
skip() { echo "SKIP  $1${2:+ ($2)}"; }
check() { # check <name> <command...>
  local name=$1; shift
  if "$@" >/dev/null 2>&1; then pass "$name"; else fail "$name"; fi
}

# 1. TLS: a request that verifies the certificate chain and host name succeeds.
if curl "${curl_opts[@]}" -o /dev/null "$URL/"; then pass "TLS: valid certificate"; else fail "TLS: valid certificate" "curl could not verify it"; fi

# 2. http:// redirects to https://
loc=$(curl "${curl_opts[@]}" -o /dev/null -w '%{http_code} %{redirect_url}' "http://$host/" 2>/dev/null || true)
case "$loc" in
  30[1278]\ https://*) pass "http redirects to https" ;;
  *) fail "http redirects to https" "got: ${loc:-no answer}" ;;
esac

# 3. Security headers on the home page.
hdrs=$(curl "${curl_opts[@]}" -D - -o /dev/null "$URL/" | tr -d '\r')
hdr() { printf '%s\n' "$hdrs" | grep -i "^$1:" | head -n 1; }
has() { hdr "$1" | grep -qi -- "$2"; }

check_header() { # check_header <header> <substring> <label>
  if has "$1" "$2"; then pass "header: $3"; else fail "header: $3"; fi
}
check_header strict-transport-security 'max-age=' "Strict-Transport-Security"
check_header x-content-type-options 'nosniff' "X-Content-Type-Options nosniff"
check_header referrer-policy 'no-referrer' "Referrer-Policy no-referrer"
check_header permissions-policy 'geolocation=(self)' "Permissions-Policy geolocation=(self)"
if [ -n "$(hdr content-security-policy)" ]; then
  pass "header: Content-Security-Policy present"
  if hdr content-security-policy | grep -qE "unsafe-inline|unsafe-eval"; then fail "CSP has no unsafe-inline/unsafe-eval"; else pass "CSP has no unsafe-inline/unsafe-eval"; fi
else
  fail "header: Content-Security-Policy present"
fi
if hdr server | grep -qi 'caddy'; then fail "Server header hidden"; else pass "Server header hidden"; fi

# 4. Health check (the server serves /healthz unversioned; /api/v1/healthz does not exist).
body=$(curl "${curl_opts[@]}" -w '\n%{http_code}' "$URL/healthz" 2>/dev/null || true)
if [ "$(printf '%s\n' "$body" | tail -n 1)" = "200" ]; then pass "GET /healthz answers 200"; else fail "GET /healthz answers 200" "got: $(printf '%s' "$body" | tail -n 1)"; fi

# 5. A missing photo gives a plain client error and no internals.
out=$(curl "${curl_opts[@]}" -w '\n%{http_code}' "$URL/api/v1/media/does-not-exist.webp" 2>/dev/null || true)
code=$(printf '%s\n' "$out" | tail -n 1)
resp=$(printf '%s\n' "$out" | sed '$d')
case "$code" in
  400|404) pass "GET /api/v1/media/<missing> is $code" ;;
  *) fail "GET /api/v1/media/<missing> is 400/404" "got: $code" ;;
esac
if printf '%s' "$resp" | grep -qiE 'goroutine|panic|\.go:[0-9]|/src/|pgx|postgres|sql|stack|traceback|s3://|amazonaws|secret'; then
  fail "missing media leaks no internals" "body looks like a stack trace or driver error"
else
  pass "missing media leaks no internals"
fi

# 5a. Share page for an unknown post (story 074): 404, not indexed, no hint why, picture 404 too.
sid=00000000-0000-4000-8000-000000000000
for p in "p/$sid" "p/$sid/slika.jpg"; do
  sh=$(curl "${curl_opts[@]}" -D - -o /dev/null "$URL/$p" 2>/dev/null | tr -d '\r' || true)
  scode=$(printf '%s\n' "$sh" | head -n 1 | awk '{print $2}')
  if [ "$scode" = "404" ] && printf '%s\n' "$sh" | grep -i '^x-robots-tag:' | grep -qi 'noindex'; then
    pass "GET /$p of an unknown post is 404 with noindex"
  else
    fail "GET /$p of an unknown post is 404 with noindex" "got: ${scode:-no answer}"
  fi
done

# 5b. Development-only files in web/ are not served.
for p in fixtures/posts.json tests/helpers.test.mjs tools/run-tests.mjs README.md; do
  c=$(curl "${curl_opts[@]}" -o /dev/null -w '%{http_code}' "$URL/$p" 2>/dev/null || true)
  if [ "$c" = "404" ]; then pass "dev-only file /$p answers 404"; else fail "dev-only file /$p answers 404" "got: ${c:-no answer}"; fi
done

# 6. Optional: basemap answers byte ranges (only if tiles were copied to the VM).
tcode=$(curl "${curl_opts[@]}" -o /dev/null -w '%{http_code}' -r 0-99 "$URL/tiles/serbia.pmtiles" 2>/dev/null || true)
case "$tcode" in
  206) pass "pmtiles Range request gives 206" ;;
  404) skip "pmtiles Range request" "web/tiles/serbia.pmtiles not present" ;;
  *) fail "pmtiles Range request gives 206" "got: $tcode" ;;
esac

# 6b. A missing file on a long-cache path answers 404 and must not be cacheable (a browser could
# otherwise remember a missing map for 30 days).
mh=$(curl "${curl_opts[@]}" -D - -o /dev/null "$URL/tiles/does-not-exist.pmtiles" 2>/dev/null | tr -d '\r' || true)
mcode=$(printf '%s\n' "$mh" | head -n 1 | awk '{print $2}')
if [ "$mcode" != "404" ]; then
  fail "missing /tiles file answers 404" "got: ${mcode:-no answer}"
elif printf '%s\n' "$mh" | grep -i '^cache-control:' | grep -qi 'max-age=[1-9]'; then
  fail "404 on a long-cache path is not cacheable" "cache-control still has max-age"
else
  pass "404 on a long-cache path is not cacheable"
fi

# 7. Ports that must not be reachable from outside. Run this script from ANOTHER machine,
# not from the VM itself, or the check says nothing about the firewall.
if [ "${SKIP_PORT_CHECKS:-}" = "1" ]; then
  skip "port 5432 closed" "SKIP_PORT_CHECKS=1"
  skip "port 8080 closed" "SKIP_PORT_CHECKS=1"
else
  for p in 5432 8080; do
    if nc -z -w 3 "$host" "$p" >/dev/null 2>&1; then fail "port $p closed from outside"; else pass "port $p closed from outside"; fi
  done
fi

# 8. Optional (story 065): redirect-only hosts. Set REDIRECT_HOSTS to the space-separated list (the same
# value as REDIRECT_DOMAINS in deploy/.env). Without it nothing here runs.
for rh in ${REDIRECT_HOSTS:-}; do
  rh=${rh#http://}; rh=${rh#https://}
  # https: valid certificate (curl verifies it), permanent redirect that keeps method, path and query.
  rr=$(curl "${curl_opts[@]}" -o /dev/null -w '%{http_code} %{redirect_url}' "https://$rh/admin/x?a=1&b=2" 2>&1 || true)
  case "$rr" in
    "308 $URL/admin/x?a=1&b=2"|"301 $URL/admin/x?a=1&b=2") pass "redirect host $rh: ${rr%% *} to the main site, path and query kept (valid TLS)" ;;
    *) fail "redirect host $rh: permanent redirect over valid TLS" "got: ${rr:-no answer}" ;;
  esac
  # http:// ends on the main site (one or two steps).
  rf=$(curl "${curl_opts[@]}" -L --max-redirs 3 -o /dev/null -w '%{url_effective}' "http://$rh/x?a=1" 2>/dev/null || true)
  case "$rf" in
    "$URL/x?a=1") pass "redirect host $rh: http:// ends on the main site" ;;
    *) fail "redirect host $rh: http:// ends on the main site" "got: ${rf:-no answer}" ;;
  esac
  # It serves nothing itself: the answer to the home page has no body of the app (a redirect has a tiny body at most).
  rb=$(curl "${curl_opts[@]}" -w '%{size_download}' -o /dev/null "https://$rh/" 2>/dev/null || true)
  if [ -n "$rb" ] && [ "$rb" -lt 200 ] 2>/dev/null; then pass "redirect host $rh: serves no content"; else fail "redirect host $rh: serves no content" "body size: ${rb:-none}"; fi
done

echo
if [ "$fails" -gt 0 ]; then echo "$fails check(s) FAILED"; exit 1; fi
echo "all checks passed"
