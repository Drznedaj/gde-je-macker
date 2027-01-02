# ADR 0005: Keep reunited posts with consent; always keep anonymous outcome statistics

Status: accepted (2026-11-30, by owner). Amends point 3 of ADR 0002.

## Decision
1. **Reunited posts can be kept indefinitely, only with the poster's opt-in.** When the owner marks a post as reunited (manage token), they get one clear choice, default **off**: "Show in 'We helped them get found'" (sr-Latn: "Prikaži u odeljku „Pomogli smo da se pronađu“", sr-Cyrl: "Помогли смо да се пронађу"). The choice can be changed or the post deleted later with the same manage token.
2. **A kept post shows only the pet's name and one photo** (owner decision 30 Nov: "keep the pic and name public, nothing else"). The cover photo (position 0) is kept; all other photos are deleted. **Everything else is deleted at the moment it is marked reunited:** description, location (exact and rounded), dates shown to the public, sex/neutered/goes-outside, contact, private messages, push registrations, reports. Internally the row keeps only id, status, keep flag, name, the cover photo and a reunited month for ordering. The stats row (point 4) is written first, so nothing useful is lost.
   Kept posts never appear on the map (they have no location); they show as a "Pomogli smo da se pronađu" (sr-Cyrl "Помогли смо да се пронађу", en "We helped them get found") gallery: photo + name.
3. **Without consent** (and for expired/removed posts) the existing sweep still hard-deletes 14 days after the post stops being active.
4. **Statistics always survive,** with no link to any post or device: one `post_outcomes` row per closed post: kind, species, outcome (reunited/expired/removed), coarse area (geohash precision 5, about 5 km, or municipality), month (not day) of posting, days until outcome (bucketed), photo count, whether contact was given (bool), alert radius class. Extends the existing `reunion_distances` idea.
5. **Photo storage:** kept posts' photos must never be auto-expired, so the bucket gets **no blanket lifecycle rule**; the app sweep is the only deleter (or a lifecycle rule scoped to a prefix that kept photos never use, if Hetzner supports prefix filters).

## Why
Success stories build trust and show the map works; stats help tune radius and alerts. Consent plus keeping only a name and one photo keeps it inside the "no personal data" rule: nothing left can point to where the owner lives.

## Open
- Legal backlog (doc 00, ZZPL): privacy policy text for kept posts and the opt-in wording.
- Without consent, should the 14-day grace still apply after reunion, or delete at once? PM default: keep 14 days (owner may undo a mistaken "reunited").

## Implementation notes (story 026)
- Marking reunited is `POST /posts/{id}/reunite` with `keep` (default false). Repeating it with the other `keep` value later changes the choice: true to false deletes the post at once, false to true is allowed within the 14-day grace.
- The outcome row of an expired or removed post is written when the sweep (or the owner) deletes the post, a reunited post's row when it is marked reunited. Each post therefore leaves exactly one row, and none is ever written twice when an expired post is renewed.
- A kept row sets `kind`, `species`, location and `last_seen_at` to NULL (a table CHECK allows this only for kept reunited posts). Its timestamps hold only the first day of the reunited month.

## Clarification (story 034)
- Open abuse reports are not deleted at reunite (they hold only post id, reason, times); the gallery lists only approved kept posts without an open report, and `posts.SweepableOrModeratable` is the shared guard that keeps kept posts with moderation pending or approved out of retention deletion and any future moderation worker's deletes; held, rejected or removed kept posts stay sweepable.

## Amendment (story 105)
- The guard `posts.SweepableOrModeratable` changes: a kept post is never deleted while it is held or has an open abuse report, because a person has to look first. Kept posts that are pending or approved without an open report stay as before. A rejected kept post with no open report is deleted 14 days after the decision (the newest `rejected` moderation row), no longer at the next run. Keeping a post removes its moderation rows; without a `rejected` row the 14 days count from the post's `expires_at` (for a kept post, the first day of the month after the reunion).
- The admin can hide, restore and delete any post, kept ones included. The delete is the same as the owner's (same anonymous outcome row, none for a kept post, which wrote it at reunion).
