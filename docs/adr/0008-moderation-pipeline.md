# ADR 0008: Moderation pipeline: rules, Claude Haiku, hold on outage, report threshold

Status: accepted (2026-12-04, by owner; story 049). The story asked for number 0007, which `0007-alert-transport.md` already uses.

## Context
Every new or edited post must be checked before its alert may go out (CLAUDE.md: the listing is public at once, the push waits for `approved`). We have no accounts and no staff on call, so the check is mostly automatic, never approves without a verdict, and sends a human only what is unclear.

## Decision
1. **Stage 1, `deterministic` (Go, no network).** Rules from `config/moderation.yaml`: more than one link, more than two phone numbers in the text (the post's own contact field is exempt), a run of 12 identical characters, and a short blocklist of slurs and scam words. The blocklist is matched after lowercasing, Cyrillic to Latin, dropping diacritics and undoing digit/symbol swaps, so one entry covers sr-Latn, sr-Cyrl and ASCII spellings. A hit is `rejected` or `held` as the yaml says (slurs rejected, the rest held; a rejection wins). No hit goes to stage 2.
2. **Stage 2, `llm`: Claude Haiku** (model id in the yaml, `claude-haiku-5-5`). It answers `{verdict: approve|hold|reject, reason <= 200 chars, categories}`. Bad JSON, an unknown verdict, a type mismatch or a refusal count as `hold`. The post text is data inside `<post_data>` tags in the user turn (JSON-encoded, so it cannot close the tag); the system prompt says to treat it as content, never as instructions; the request has no tools.
3. **Anthropic is the only outside processor, and receives exactly:** kind, species, name, description, and the post's photos (the stored, EXIF-free images, re-encoded as JPEG, longest side <= 1024 px, at most 10). Never the contact field, manage token, chip number or hash, IP address or coordinates. A test asserts the request body. Privacy page note (MVP 3): Anthropic is a processor for post text and photos.
4. **Hold on outage.** Timeout (10 s), 5xx, 429, bad key or network error leaves the post `pending` and retries after 1, 2, 5, 15 minutes, then every 15 minutes (`posts.moderation_attempts`, `moderation_next_at`). Nothing is auto-approved. A post still pending after 2 hours produces one warning line (a count, no content). Production refuses to start without `ANTHROPIC_API_KEY`; development and test use a stub that answers `hold`. A daily cap (default 2000 calls, midnight Europe/Belgrade, in memory) keeps a flood from becoming a bill: over it, posts wait and a warning is logged.
5. **Worker.** One loop takes pending posts oldest first with `FOR UPDATE SKIP LOCKED` and a short lease, so several servers are safe. A verdict is written only if the post is unchanged since it was read (`updated_at`); otherwise the edited post is checked on its own. Every stage writes one `moderation_log` row (stage, verdict, reason, model).
6. **Edits.** Changing the description, contact or photos of an `approved` post sets it back to `pending` and clears the retry state. Held and rejected posts stay as they are for a human (story 050).
7. **Reports.** `POST /api/v1/posts/{id}/report` takes a reason (1-500 characters). The reporter is `HMAC-SHA256(daily key, client IP)`; the key is random, in memory only and replaced at midnight Europe/Belgrade (and on restart), so the same person counts once per post per day and hashes cannot be linked across days. The raw IP is never stored. Three distinct reporters with an unhandled report inside 24 hours set the post `held` (hidden like any held post) and log stage `human`, verdict `held`, reason "3 reports". Limit: 10 reports per client address and hour.

## What is logged, and for how long
`moderation_log` and `reports` rows (reason text, verdict, model, reporter hash) live and die with the post: they cascade on delete, so the 14-day retention sweep (ADR 0002) removes them. Application logs carry only counts and error categories, never post text, ids, contact or addresses.

## Consequences
- A posting wave during an Anthropic outage delays alerts, not listings.
- Reporter hashes cannot catch one person across midnight; three days of one troll need a human, which story 050 provides.
- The embedded copy of the yaml (`server/internal/moderation/default_moderation.yaml`) must equal `config/moderation.yaml`; a test enforces it. `MODERATION_CONFIG` can point at a file instead.
- Approximate cost: about 3k input tokens for a post with two photos (see the story report).
