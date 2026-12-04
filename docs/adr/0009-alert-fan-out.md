# ADR 0009: Alert fan-out on approval, widened after 24 h

Status: accepted (2026-12-05; story 056; builds on ADR 0007).

## Context
ADR 0007 fixed the transport (own fan-out, Web Push, precision-6 home cell per device). This ADR fixes how an approved post becomes pushes.

## Decision
1. **Queue = the posts table.** The approve hook (moderation worker verdict or admin decision) sets `posts.alert_due_at = now()` on the first approval (`alert_stage = 'none'`). The alerts worker claims due posts with `FOR UPDATE SKIP LOCKED` and moves `alert_stage` (`none -> initial -> widened`) in the same statement, so a restart or a second server never sends a stage twice. A crash between claim and send loses that stage rather than sending it twice. An edit that is approved again never alerts again.
2. **Covering.** The server lists the precision-6 cells whose box lies within the radius of the post point (distance from the post to the nearest point of the cell box). A device is therefore at most about 1 km beyond the radius, which matters because web devices must show every push they get. Typical sizes at Beograd: 800 m is 10 cells, 1.6 km is 26, 5 km is 180 (spike 022 upper bounds 12, 35, 234).
3. **Stages.** Stage 1 on approval with the stage 1 radius from `config/radius.yaml` (via `internal/radius`, clamped by the config). Stage 2 after `stage2_after_hours` for a **lost** post that is still `active` and `approved`; it goes only to the ring (stage 2 cells minus stage 1 cells), so nobody gets a post twice. Reunited, expired, removed, held or rejected posts never widen. *Found* posts get stage 1 only (decision by the PM, can be changed).
4. **Density.** The urban/rural classifier does not exist yet: `posts.density` stays NULL and the radius is computed as **urban baseline**. (`internal/radius` alone treats an unknown density as rural; the worker passes urban on purpose.) Radii use species, indoor/outdoor, sex and neutered as the post has them.
5. **Filters.** A subscription with `species_filter` only gets posts of those species (NULL = all). The post's own owner device (its `post_owner_push` endpoint) is skipped. Native transports are out of scope.
6. **Noise cap.** At most 10 alerts per subscription in a rolling 24 h; extra alerts are dropped silently and only counted in a log line (counts, never ids). A failed send does not use up the cap.
7. **Send.** A bounded pool (16) through the existing push sender: `TTL 86400`, `Urgency high`, `Topic` = the post id without hyphens (the header allows 32 characters, a UUID has 36). Response handling is unchanged (404 and 410 delete the subscription, 429 and 5xx retry, at most 3 tries). Before every batch of 200 subscriptions the worker re-checks that the post is still `active` and `approved`.
8. **Payload** (no personal data): `{type: "alert", post_id, title}`; the title is short and in the subscription's language (sr-Latn default, sr-Cyrl, en), for example "Nestao pas u blizini". No coordinates, contact, chip number or description.
9. **What is stored.** `alert_sends(subscription_id, post_id, sent_at)`: ids and a timestamp only, written after a successful send. It enforces the cap and one alert per post and device, cascades with the post and the subscription, and a sweep deletes rows older than 2 days. Jobs that are more than 12 hours late (for example while `ALERTS_OPT_IN` was off) are dropped, so a switch-on never sends old news.
10. **Switch.** `ALERTS_OPT_IN` (now default `true` in deploy) turns on both the web opt-in and this worker.

## Consequences
- Delivery is at most once per stage, never at least once.
- The radius table is embedded in the binary (`server/internal/alerts/default_radius.yaml`); a test keeps it identical to `config/radius.yaml`. `RADIUS_CONFIG` can point at a file instead.
- Until the density classifier exists, rural posts get urban-sized alerts (smaller than the config's rural multipliers would give for dogs).
