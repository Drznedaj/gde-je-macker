# ADR 0010: Anonymous site statistics

Status: accepted (2026-12-30; story 078). Builds on ADR 0002 (no personal data) and ADR 0005 (anonymous outcome statistics).

## Context
The owner wants to see how many people visit, where they come from and how far they get, to improve the site. The project promises no accounts, no personal data and no tracking, and sends nothing to third parties (strict CSP).

## Decision
1. **Nothing on the visitor's device.** No cookie, no localStorage, no id. The page sends nothing at all when Global Privacy Control or Do Not Track is on, on `/admin/`, and in mock mode. The server also ignores events whose request carries `Sec-GPC: 1` or `DNT: 1`.
2. **Daily totals only.** Table `site_stats(day, event, dim, n)`: a day (Europe/Belgrade), an event from a fixed list, one dimension and a count. No row per visit or visitor, no IP, no user agent, no post id, no coordinates or geohash cell, no search text, no time finer than a day. `site_stats_restart_days(day)` marks days with a server restart.
3. **Fixed list.** The server refuses (400) any event or dimension not on the list in `docs/stats.md`; the dimension of `city_picked` is a city id checked by pattern and capped at 300 distinct values per day. The full referrer is never sent: the page maps `utm_source` or the referrer host to one of direct, google, instagram, facebook, tiktok, viber, other.
4. **Unique visitors per day.** The server keeps, in memory only, a set of `HMAC-SHA256(random daily key, client address + user agent)` (IPv6 by /64, truncated to 16 bytes). The key is random per process and day. At midnight Europe/Belgrade the key and the set are dropped and only the set's size is added to the `visitors` row. A person is never recognised on another day, so there is no weekly or monthly unique count, only "sum of daily visitors", and the admin page says so. The set is capped at 500,000 entries.
5. **Restarts.** A restart (every release) empties the set, so that day may count some people twice. The first save of a process for a day that already has a `visitors` row marks the day; the admin page shows the mark.
6. **Buffer.** Counts are buffered in memory and added to the table about once a minute and at shutdown. A database failure keeps the buffer for the next try; a crash loses at most a minute of statistics. Statistics never block or break a page or an API call.
7. **Abuse.** `POST /api/v1/stats` has a 2 KB body limit, at most 20 events per batch and 30 requests per minute per client (salted hash of the address in memory, never stored), answers 204, and does not count obvious bots or requests without a user agent. Counts can still be inflated by a determined person; they are for orientation, not for billing.
8. **Reading.** `GET /api/v1/admin/stats?days=7|30|90` and `/admin/stats.csv` sit behind the existing admin token and rate limits. City counts of 1 to 4 are returned as "<5". A few numbers come from existing data (alert registrations, active posts, posts waiting for review, reunited) without new collection.
9. **Logs.** Nothing about a visitor is logged: no address, user agent, referrer or event content. Failures log only a row count.

## Consequences
- The first migration after launch (`0002_site_stats.sql`) is applied by `deploy/deploy.sh` with a backup first.
- Ratios between steps are rough: each event counts once per page load, and opted-out visitors and bots are missing.
- Adding an event means editing the list in `server/internal/stats`, the OpenAPI enum and `docs/stats.md`.
