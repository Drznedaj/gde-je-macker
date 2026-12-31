# ADR 0014: Alert places with a radius the person chooses

Status: accepted (2026-12-31; story 094). Amends ADR 0007 (item 3: one home cell per device) and ADR 0009 (items 2, 3, 4: radius from `config/radius.yaml`, two stages, urban baseline).

## Context
The device sent one precision-6 geohash cell and the app drew that cell as a square, not centred on the person's location. The post's radius (0.3 to 1.6 km, widened after 24 h) decided who was alerted, so people could not choose how far they want to hear about lost pets, and could not be alerted around more than one place (home, work, a second home). The owner asked for a real circle, a choice of 2, 5 or 10 km and several places.

## Decision
1. **The person's choice decides.** A device has 1 to 5 places. A place is one precision-6 cell plus a radius of 2000, 5000 or 10000 m (default 2 km). Other radii are refused (400).
2. **We still never receive the exact pin.** The device sends cell and radius only. The pin and an optional label (Kuca, Posao, Drugo mesto) stay on that device and are never sent. The server stores `(subscription, cell, radius)` per place in `push_subscription_areas`; nothing else about a place.
3. **The circle is drawn on the device** as a true geodesic circle around the pin with the chosen radius, never a cell.
4. **Matching.** A place matches a post when the distance from the post's point to the nearest point of the place's cell box is at most the radius. Nobody inside the drawn circle is missed; somebody up to about 1 km outside (one cell) may be alerted, so texts say "oko 2 km". The server adds 1 % to the radius when it lists cells, so the model difference between the drawn circle and the server's haversine, and the separate clamping of latitude and longitude, never miss a device at the very edge.
5. **The post's rounded point is used, not the exact one** (same 3-decimal rule as the public API, `posts.Round3`). With chosen radii up to 10 km, matching on the exact point would let someone who controls many devices find an exact place by seeing who is alerted. This closes story 086 for alerts.
6. **One stage.** The alert goes out once, when moderation approves the post, for lost and found alike. The 24 h widening ends: the person's own radius is already wider. `alert_stage` values stay in the database; posts that were waiting for the old second stage are set to no due time by the migration and are never alerted again. One alert per device and post, even when several places match (the match query returns each device once, and `alert_sends` primary key (subscription, post) backs it). The 10 per day cap, species filter, skipping the post's owner device and the 2,000 devices per cell cap stay (devices per cell are counted, not places).
7. **Registration API.** `POST /alerts/subscriptions` takes `areas: [{cell, radius_m}]` (1 to 5). The list replaces the stored places, so a removed place stays removed. The old body `cells: [one]` (an open old page or old service worker) still works as one place of 2000 m, but only when the device has no places yet; when it has places, an old body changes none of them and only refreshes keys, language, species filter and `last_seen`. So an old client can never overwrite several places with one. Both fields in one body are refused. At most 5 places per device is enforced by a database trigger that locks the subscription row, so it also holds under concurrent writes.
8. **Retention.** Unchanged: 60 days without a refresh deletes the device and, by cascade, all its places; removal does the same; a re-registration after `pushsubscriptionchange` sends all places again. Logs carry counts only, never cells, radii per device or endpoints.
9. **`config/radius.yaml` stays** in the repo for later research (and its schema test), but no alert code reads it any more. The embedded copy and `RADIUS_CONFIG` are removed. `posts.radius_m` and the API field are left as they are.

## Matching cost
A 10 km radius covers about 660 cells at Beograd (2 km about 35, 5 km about 190). The worker lists these cells once per radius and runs one query that reads the places index `(radius_m, cell, subscription_id)` for the three radii and joins the devices; it never scans every registration. A test with 50,000 registrations checks the plan and the result.

## Consequences
- Migration `0004_alert_areas.sql` adds the places table and trigger, turns every existing registration into one place of 2000 m, and makes `push_subscriptions.cells` optional. The column is kept (old data, easy rollback) and no longer written or read; the Down migration restores it.
- Privacy: the server holds up to five coarse cells with a radius per device instead of one cell. A cell is about 0.9 x 0.6 km; the radius is one of three values. The privacy page says so.
- A device with a 10 km place near a busy area gets more alerts; the daily cap of 10 still holds.
- Rural posts are no longer alerted by the urban/rural classification of ADR 0009 item 4; the person's radius replaces it.
