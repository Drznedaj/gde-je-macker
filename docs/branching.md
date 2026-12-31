# Branching and review flow

## Branches
- `main`: the only long-lived branch. Always deployable. Protected: changes arrive only by pull request.
- `feature/<story-id>-<short-name>`: one branch per story, always cut from the latest `main`.
  Examples: `feature/003-server-skeleton`, `feature/004-web-map-list`.
  Not tied to a story (docs, CI, chores): `feature/chore-<short-name>`. Fixes: `feature/fix-<short-name>`.
- A separate dev/staging environment, when we have one, is deployed from a feature branch or a tag, not from a `develop` branch.

`<story-id>` is the three-digit story number assigned by the maintainers (stories are kept outside the repo). Outside contributors: open an issue first and use `feature/fix-<short-name>` or `feature/chore-<short-name>`. `<short-name>` is 2-4 lowercase words joined by hyphens.

## Commits
- One short plain sentence in the imperative describing the change, for example `Add healthz endpoint with db check`. No prefixes or ticket numbers (the branch carries the story id).
- Sign off every commit (`git commit -s`, DCO). Keep commits small; several per story is normal.

## Who does what
Automated with `/story <story-id>` (see `.claude/commands/story.md`): dev agent branches, commits and pushes; PR is opened with `gh`; qa and reviewer agents post PASS/FAIL verdicts as PR comments; small PRs (bug fixes, texts, styling, tests, docs, small polish of something that exists) merge by agent (`gh pr merge <n> --auto --squash`) when all verdicts PASS and required checks are green. A merge to `main` is a release. Big PRs get the `needs-human` label and only the owner merges them: the diff touches `migrations/`, `deploy/`, `.github/`, `.claude/`, `.mcp.json`, `CLAUDE.md`, `LICENSE`, `config/radius.yaml` or `docs/adr/`; code for manage tokens, admin login, photo storage, contact/message data, alert sending, moderation or statistics; a new or removed feature; a breaking API change; a new dependency; or a verdict that is not PASS. In doubt: big. A story may say "Merge: owner" but may not make a big PR small. A PR that changes `web/**` without a ui-qa PASS never merges by agent. needs-human PRs don't block other stories; only stories that depend on them wait.

## Migrations
Production is live: `migrations/0001_init.sql` never changes, and every schema change is a new `NNNN_*.sql` file (see docs/deploy.md, "Schema compatibility rule").

Max two fix rounds per story; after that the PM (chat) re-scopes the story. Releases are tags (`vX.Y.Z`) on `main`.

## Pull requests
- Title: story id and name, for example `003 Server skeleton`.
- Body: the story id, the dev agent's report (under 200 words), anything not done. PRs are for code only; never open a PR that only adds stories, reports or notes.
- One story per PR. Merge origin/main into the branch if main moved (never rebase; force-push is blocked).

## Branch protection (GitHub ruleset on `main`)
Restrict deletions, require linear history, require a pull request (0 approvals while there is one human; squash merge only), require status check `Migrations, OpenAPI/config validation, Go tests` with branches up to date, block force pushes. Delete feature branches after merge.
