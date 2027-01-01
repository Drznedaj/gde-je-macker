# Browser tests (story 092, ADR 0012)

## Run
`make e2e` starts a throwaway stack (Postgres, Caddy with the real `deploy/Caddyfile`, the Go server built with
`-tags e2e`, a fake AI and a fake push service), runs the tests in a real browser and removes the stack. It needs Docker
(Rancher Desktop), Go and Node, and on a Mac the installed Google Chrome (nothing is downloaded). About 2 minutes.

- One test: `make e2e E2E_ARGS="--grep 088"`, or one file: `E2E_ARGS="tests/80-regression.spec.mjs"`, one browser: `E2E_ARGS="--project=phone-chrome"`.
- Without the map file: `make e2e E2E_NO_TILES=1` (the app must work without `serbia.pmtiles` too; CI never has it).
- WebKit locally (needs `npx playwright install webkit` by hand): `make e2e E2E_WEBKIT=1`.
- It never touches the dev database (port 5432) or production, and refuses to run when `SITE_URL` is not localhost.

## Debug
A failed test keeps a screenshot and a trace in `e2e/test-results/`; open a trace with
`cd e2e && npx playwright show-trace test-results/<folder>/trace.zip`. The server log of the run is `e2e/.stack/server.log`
(deleted at the next run). If a run was killed hard, the next run removes ALL leftover `gdm-t-e2e-*` stacks (containers,
networks, volumes) first, but never the stack of a run that is still going (runs register their process in the system temp
folder). At the end a run asks Docker whether anything with its project label is left; if so it says so and exits with an
error. `make e2e-cleanup-test` proves this (a failing run, a SIGTERM, old leftovers; about 25 seconds).

## Add a test
- A file in `e2e/tests/NN-name.spec.mjs`; import `test` and `expect` from `../lib/test.mjs`, never from `@playwright/test`
  (that import adds the checks below). Helpers: `lib/api.mjs` (make a post, wait until it is public, admin calls, what the
  fake AI and push received), `lib/ui.mjs` (the wizard, manage link), `lib/push.mjs` (push in Chromium).
- Make your own data (`createPost`, a unique name from `unique()`); other tests run at the same time on the same site.
  Never rely on order, never sleep: wait for what you expect (`expect(...)`, `expect.poll`).
- Every test fails by itself on a console error, a CSP violation, a request to another host, or a manage token in a URL.
  A test that expects an error says so with `allow(page, /pattern/)`.
- A regression test has the story number in its name (`'088 ...'`) and must fail without the fix: break the fix on
  purpose once, see it fail, restore.
- Tests that need push or DevTools carry `@chromium-only` in the name (WebKit skips them).
- The page speaks English in tests (saved language); a test for another language starts with `lang: null` or sets it.

## CI
In `.github/workflows/ci.yml` three jobs run in parallel, one per project (`phone-chrome`, `desktop-chrome`, `iphone-webkit`), each with its
own throwaway stack; one failing job does not cancel the others. The stack, the fakes and the tests run on the runner. Only the browsers
run in Playwright's official image (`mcr.microsoft.com/playwright`, pinned by digest, `--network host`; `e2e/run.mjs` starts it when `E2E_BROWSER_IMAGE` is set, with Chromium told to trust the stack's certificate key, and
labels it with the stack's project so the normal cleanup removes it; the tests connect through `PW_TEST_CONNECT_WS_ENDPOINT`). So CI has no apt and no browser download; on a Mac nothing changes (installed Chrome).
The image tag must equal the `@playwright/test` version in `e2e/package.json`: a step fails with a clear message when they differ.
When you update Playwright, change the version, the image tag and the digest together.
The job "Browser tests (real browser, throwaway stack)" is green only when all three passed (also red when one was cancelled or skipped).
1 retry (a test that passes only on the retry is reported as flaky); traces and screenshots are uploaded after a failure, one artifact per project.
`make e2e-cleanup-test` runs once, in the phone-chrome job.
