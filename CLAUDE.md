# CLAUDE.md: project rules for agents

Project: Gde je Mačker, a free open-source lost-pet map + alerts app for Serbia. MIT license. Read `README.md` first; deeper background lives in the Claude project docs and `docs/`.

## Non-negotiables
- No personal data: no accounts, no emails/phones in tables, no stored device locations. Alert devices subscribe to coarse geohash cells; exact filtering happens on the device.
- Posts are managed with a secret token (only its hash is stored).
- Strip EXIF from every uploaded photo (re-encode).
- The listing publishes immediately; the push alert is sent only after moderation approves.
- Sightings are NOT in the MVP. The `sightings` table exists; build no UI or endpoints for it yet.
- Stay inside your directories. Never edit files outside your story's listed scope.
- `config/radius.yaml` is owned by the data agent; every value needs an `evidence` note.
- **Production is live: `migrations/0001_init.sql` never changes.** Every schema change is a new `NNNN_*.sql` file (next number, in name order). Check with `make db-reset`.

## Stack
Go (stdlib net/http or chi, pgx, sqlc, goose-style SQL migrations) · Postgres 16 + PostGIS · vanilla ES-module JS (no framework), MapLibre GL, service worker · Capacitor for native shells.

## Token-saving rules
1. Work from the story file (`../pm/stories/NNN-*.md`). Read only files it names. No whole-repo scans.
2. Run linters/tests/codegen as commands and read only failures.
3. Report in under 200 words to `../pm/reports/NNN.md`: summary, files touched, open questions. No pasted code.
4. One story per session. State lives in `../pm/` (stories, reports), `docs/api/openapi.yaml`, ADRs and `../pm/BOARD.md`.
5. Max two fix rounds per PR, then stop and ask the human.
6. Prefer the standard library and tiny dependencies. Use scripts, not LLM calls, for deterministic work.

## Flow
PM writes `../pm/stories/NNN-*.md` -> dev agent implements on a branch -> QA agent tests against the acceptance criteria -> reviewer (read-only) comments -> agents merge small PRs when checks and verdicts pass; the owner merges big ones. Run it with `/story <story-id>` (`.claude/commands/story.md`). A merge to `main` is a release (automatic deploy, no approval step). Full rules: `../pm/WORKFLOW.md` and docs/branching.md. Several stories can run at once, each in its own worktree (../pm/WORKFLOW.md section 8)

### Where things live
- `../pm/` (next to the repo, never committed): stories, reports, spike notes, ADR drafts.
- Repo: code, migrations, `docs/api/openapi.yaml`, accepted ADRs, `CLAUDE.md`, CI, `config/radius.yaml`.
- `../pm/BOARD.md` holds status and decisions (PM edits it; agents only read it); Claude project docs hold long-form research.

### Story lifecycle
1. Owner runs `/story NNN`; the agent reads `../pm/stories/NNN-*.md` and works on `feature/NNN-*`.
2. The agent writes its report to `../pm/reports/NNN.md` (not committed, never in a PR).
3. qa, ui-qa (if `web/**` changed, real browser via Playwright MCP), reviewer and security-reviewer (every code PR) post PASS/FAIL as PR comments. Max 2 fix rounds, then stop and ask the PM.

### PR and merge rules
- PRs are for code only. No PR for stories, reports, spikes or ADR drafts; an ADR ships in the PR of the story that implements it.
- A merge to `main` is a release. Small PRs merge by agent (`gh pr merge <n> --auto --squash`) when all verdicts (qa, reviewer, security-reviewer, ui-qa if run) PASS and CI is green: bug fixes, texts, styling, tests, docs, small polish of something that exists.
- Big PRs get the label `needs-human` and only the owner merges them: the diff touches `migrations/`, `deploy/`, `.github/`, `.claude/`, `.mcp.json`, `CLAUDE.md`, `LICENSE`, `config/radius.yaml` or `docs/adr/`; code for manage tokens, admin login, photo storage, contact/message data, alert sending, moderation or statistics; a new or removed feature; a breaking API change; a new dependency; or a verdict that is not PASS. In doubt: big. Other stories keep running.
- A story may say "Merge: owner". It may not make a big PR small.
- `web/**` without a ui-qa PASS never merges by agent: end NEEDS-HUMAN; the PM does the browser check first.

## Commits
Use the repo-local git identity (GitHub no-reply). Sign off commits (`-s`). Branch yourself: `feature/<story-id>-<short-name>` from the latest `main` (see docs/branching.md). Commit message = one short imperative sentence. Agents may push `feature/*` branches and open PRs; never push or commit to `main`, never force-push, never merge with admin override.

## Local environment
- **Python only through uv and a project venv.** `uv venv` creates `.venv/` (gitignored); install with `uv pip install -r requirements-dev.txt`, run with `uv run ...`. One-off tools: `uv run --with <pkg> <cmd>`. Never `pip`, `pip3` or installs into the system or pyenv Python.
- Docker runs through Rancher Desktop; use `make db-up` / `make db-migrate` (the Makefile detects `docker compose` vs `docker-compose`).
- Agents run in Claude Code on the owner's machine; the PM chat cannot run Docker.

## Browser tests (story 092, ADR 0012, docs/testing.md)
- `make e2e` runs the real site (Caddy, server, database, fake AI and push) on a throwaway stack in a real browser. CI runs it on every PR.
- **Every bug fix adds a regression test** with the story number in its name, in `e2e/tests/80-regression.spec.mjs` (or the unit test layer when no browser is needed). It must fail without the fix: break the fix once, see it fail, restore.
- **Every new flow adds an e2e test** in `e2e/tests/`. Import `test` from `e2e/lib/test.mjs`: it fails a test on console errors, CSP violations, foreign hosts and manage tokens in URLs.
- A green `make e2e` replaces the ui-qa and PM browser check for the flows it covers (ui-qa/PM still check what is new and not yet covered, such as layout and looks).
- Test hooks exist only in files with the Go build tag `e2e`; never read an `E2E_*` variable in code that the normal build compiles.

## Checks (once code exists)
- Go: `cd server && go vet ./... && go test ./...`
- SQL: `migrations/0001_init.sql` applies cleanly to an empty Postgres+PostGIS (`make db-reset`).
- Web: `ui-qa` drives `npx -y http-server web -p 8088 -c-1` (Range support for .pmtiles) with `?mock=1` in headless Chromium.
- API spec: `uv run --with openapi-spec-validator openapi-spec-validator docs/api/openapi.yaml`.
- Web: no build step required; lint with the configured linter when added.
