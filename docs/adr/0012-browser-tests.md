# ADR 0012: Browser tests with Playwright, and how test hooks stay out of production

Status: proposed (story 092; owner request 31 Dec 2026: "we can't keep testing manually like this ... also have regression tests").

## Context
Five bugs in one day (071 to 091) were found by people or by the PM in a browser, not by CI. The unit tests of the
server and of the web code cannot see what only a real browser shows: the live Content-Security-Policy, the service
worker, the map, push, how the pages start. The PM and `ui-qa` checked these by hand, with limits.

## Decision
1. **`@playwright/test` 1.66.1, exact, dev only**, in `e2e/` with its own `package.json` and lock file.
   `make e2e` runs `npm ci --ignore-scripts` there. Nothing from `e2e/` is copied into the server image or the web
   folder. It is the only new dependency (needs the owner's approval, given with the story).
2. **A throwaway stack, the real front door.** `e2e/run.mjs` starts Postgres+PostGIS and Caddy with the real
   `deploy/Caddyfile` in a compose project named `gdm-t-e2e-*` (free ports, bound to 127.0.0.1, removed afterwards,
   also after a failure or a killed run), and runs the Go server built for tests on the host. The only change to the
   Caddyfile is the address of the server, and the runner refuses to start if anything else differs. It refuses to run
   when `SITE_URL` is not localhost, on a production host (the same `make db-guard` as the dev database targets), and it
   never connects to the dev database or to production.
3. **Fakes instead of outside services.** A fake AI answers approve, hold or reject by a marker in the text and records
   what it was sent. A fake push service accepts Web Push messages; the test decrypts them with its own key and hands
   them to the real service worker over DevTools. The tests never call Anthropic or a real push service.
4. **Test hooks cannot exist in the production binary.** The switches (where the AI client connects, where push
   requests go, relaxed write limits, a faster worker and statistics clock) live in files with the Go build tag `e2e`
   (`server/cmd/server/e2e_on.go`, `server/internal/push/e2e_hook.go`, `server/internal/posts/e2e_hook.go`). The normal
   build compiles `e2e_off.go` instead, which reads no environment variable. They are not an environment variable of
   the normal server. The tagged build also refuses to start unless `ENV=test` and `E2E_ALLOW=1`, and only accepts
   loopback addresses. The push host allow list is **unchanged** in both builds: the test endpoint is
   `fcm.googleapis.com`, only the connection is redirected. A Go test (`TestNormalBuildHasNoE2ESwitch`) builds the
   server both ways and checks that none of the switch names are in the normal binary and all are in the tagged one.
   `server/Dockerfile` builds without the tag.
5. **CI** runs the same suite as a new job in the same workflow (`ci.yml`), so a red result also stops the release.
   Pinned actions, `contents: read`, no secrets; browsers are installed in CI only. Locally the installed Google Chrome is used.
6. **Rule going forward:** every bug fix adds a regression test that fails without the fix; every new flow adds a test.

## Consequences
- A run takes about 2 minutes locally. Tests make their own data and run in parallel.
- Known limits: WebKit has no push and no DevTools protocol, so push tests run in Chromium only. The real push
  services, the real AI model and real photos from phones are not covered (the live smoke check is story 093).
- The fake AI never says "hold" by itself; a change of the real prompt is only checked for what it sends and what it
  says, not for how the model answers.
