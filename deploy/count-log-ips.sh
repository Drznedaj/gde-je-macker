#!/usr/bin/env bash
# Reads log lines on stdin and prints how many contain a client-IP-looking string: IPv4,
# IPv6 (full and short forms such as fe80::1, ::1, 2001:db8::5) or a remote_ip/client_ip field.
# Exits 0 and prints 0 when there are none. Empty input (e.g. failed `logs`) warns on stderr
# and exits 1, so the check never passes vacuously. Used for the "no client IPs in logs" check:
#   docker compose -f deploy/compose.yml logs --no-log-prefix caddy | bash deploy/count-log-ips.sh
# Self-test (proves the pattern is not vacuous): bash deploy/count-log-ips.sh --selftest
set -u

V4='([0-9]{1,3}\.){3}[0-9]{1,3}'
V6FULL='([0-9a-f]{1,4}:){7}[0-9a-f]{1,4}'
V6SHORT='([0-9a-f]{1,4}:){1,6}:([0-9a-f]{1,4}(:[0-9a-f]{1,4}){0,5})?|::[0-9a-f]{1,4}(:[0-9a-f]{1,4}){0,5}'
PATTERN="$V4|$V6FULL|$V6SHORT|remote_ip|client_ip"

if [ "${1:-}" = "--selftest" ]; then
  bad=0
  for s in '1.2.3.4' 'ip 192.168.0.10:5000' 'fe80::1' '::1' '2001:db8::5' '2001:db8:0:0:0:0:0:5' '::ffff:10.0.0.1' '"remote_ip":"x"'; do
    [ "$(printf '%s\n' "$s" | bash "$0")" = "1" ] || { echo "FAIL: not detected: $s" >&2; bad=1; }
  done
  for s in '{"level":"info","ts":1700000000.123,"msg":"handled request","status":200}' 'time 12:30:45 done' 'v1.2.3'; do
    [ "$(printf '%s\n' "$s" | bash "$0")" = "0" ] || { echo "FAIL: false positive: $s" >&2; bad=1; }
  done
  if printf '' | bash "$0" >/dev/null 2>&1; then echo "FAIL: empty input must exit non-zero" >&2; bad=1; fi
  [ "$bad" = 0 ] && echo "OK: pattern detects IPv4 and IPv6 forms, ignores clean lines"
  exit "$bad"
fi

input=$(cat)
if [ -z "$input" ]; then
  echo "WARN: read zero log lines (did 'docker compose logs' fail?); refusing to report 0 IPs" >&2
  exit 1
fi
printf '%s\n' "$input" | grep -ciE -- "$PATTERN" || true
