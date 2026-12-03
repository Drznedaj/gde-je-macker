---
description: Run or resume one story end to end in this checkout or worktree: dev, PR, QA (+ UI QA), review (+ security review), sync with main, auto-merge. Usage /story 003
---
Run story $ARGUMENTS following `../pm/WORKFLOW.md` and docs/branching.md. You are the orchestrator; keep your own output short and never paste code.
**Commands must match the allow list, so keep them simple (this applies to every subagent too):** one command per call, no `$(...)`, backticks, heredocs or pipes into `gh`/`git`. Write comment and commit text to a file under `../pm/reports/tmp/` and pass it with `gh pr comment <n> --body-file <file>` or `git commit -s -F <file>`. Each agent posts its own verdict.
Other stories may be running at the same time in sibling worktrees (`../wt-NNN`). Touch only this story's files in scope, stay on this story's branch, and never check out `main` (it is checked out in another worktree).

1. **Setup.** `git fetch origin`. Read `../pm/stories/$ARGUMENTS-*.md` and pick its Owner agent. For each story under "Depends on", check its PR is merged (`gh pr list --state merged --search "<id> in:title"`). If one is not merged, write `BLOCKED: waiting on <id> <PR link if open>` to `../pm/reports/$ARGUMENTS.md` and stop. This blocks only this story.
2. **Resume check.** If an open PR already exists for `feature/$ARGUMENTS-*` (`gh pr list --state open --search "head:feature/$ARGUMENTS-"`), switch to that branch and go to step 7.
3. **Branch.** Unless already on `feature/$ARGUMENTS-*`: `git switch -c feature/$ARGUMENTS-<short-name> origin/main`.
4. **Dev.** Run the owner agent on the story. It commits locally. Require a passing `make test` (plus `make db-reset` if SQL changed). Until the first production deploy, schema changes edit `migrations/0001_init.sql` in place; never add a new migration file.
5. **Report and PR.** Write `../pm/reports/$ARGUMENTS.md` (max 200 words: dev report, later verdicts, then outcome) and keep it updated. Never commit it. `git push -u origin <branch>`, then `gh pr create` (title `<id> <story name>`, body = the dev report).
6. **Verify.** Each agent ends with `VERDICT: PASS` or `VERDICT: FAIL` plus findings, posted with `gh pr comment` (plain comments, not review threads: unresolved threads block merging).
   - **qa** against the acceptance criteria.
   - **ui-qa** if the diff touches `web/**`: start `npx -y http-server web -p 8088 -c-1` in the background (supports Range requests, needed for .pmtiles; use the port the story names if it gives one), let ui-qa drive `http://localhost:<port>/?mock=1` in the browser, stop only your own server afterwards. Screenshots go to `../pm/reports/ui-artifacts/` with file names starting `$ARGUMENTS-`, never into the repo. The reviewer agent cannot post comments: post its verdict on the PR for it, quoting it verbatim.
   - **reviewer** on `gh pr diff`.
   - **security-reviewer** on every PR with a code change (`server/**`, `web/**`, `migrations/`, `config/`, `docs/adr/`, deploy files). Its PASS is required to merge. It cannot post comments: post its verdict on the PR for it, quoting it verbatim.
   - On any FAIL, hand findings to the owner agent, push, and re-run only the agents that failed. Max 2 fix rounds, then stop with `RESULT: FAILED`.
7. **Sync with main.** `git fetch origin`. If `git merge-base --is-ancestor origin/main HEAD` fails, run `git merge --no-edit origin/main` (never rebase; force-push is blocked).
   - Conflicts: hand them to the owner agent to resolve within this story's scope, run `make test`, commit, `git push origin <branch>`. Re-run the reviewer (and security-reviewer if it ran before) on `gh pr diff` and post verdicts. If the conflict is in another story's files or a verdict fails, add `needs-human` and comment why.
   - No conflicts: `git push origin <branch>`.
8. **Merge decision.**
   - **needs-human** only when the diff touches `.github/`, `.claude/`, `.mcp.json`, `CLAUDE.md` or `LICENSE`, or step 6/7 could not reach all-PASS: `gh pr edit <n> --add-label needs-human` (create the label if missing), write why in the report, and finish. This is a normal end: do not wait.
   - Before merging, wait for CI with `gh pr checks <n> --watch`. If it fails, read `gh run view <run-id> --log-failed`, hand the error to the owner agent, push the fix, and wait again (counts as a fix round). Run the same checks locally first: `make test`, and `uv run --with openapi-spec-validator openapi-spec-validator docs/api/openapi.yaml` when the spec changed.
   - Otherwise, with all verdicts PASS: if the diff touches a sensitive area (section 4 of `../pm/WORKFLOW.md`), add label `post-merge-review` (owner skims these at sprint end). Then `gh pr merge <n> --auto --squash`. GitHub merges once the required check is green and the branch is up to date. Do not wait for it.
9. Never open doc-only PRs (stories, reports, spikes, ADR drafts). If the story produced no code change, stop after the report.
10. Finish with at most 5 lines. The last line is exactly one of: `RESULT: MERGING #<n>`, `RESULT: NEEDS-HUMAN #<n>`, `RESULT: BLOCKED <id>`, `RESULT: FAILED #<n>`. Write the same line at the end of the report.
