# Site statistics

Anonymous daily totals, see ADR 0010. Nothing is stored on the visitor's device and nothing goes to a third party.

## Sending (client)
`POST /api/v1/stats` with `{"events":[{"e":"page_open"},{"e":"device","d":"phone"}]}` (JSON, sent with `sendBeacon` or `fetch` with `keepalive`; the page ignores the answer). At most 20 events and 2 KB per request. Send nothing when Global Privacy Control (`navigator.globalPrivacyControl`) or Do Not Track is on, on `/admin/`, and in mock mode.

## Fixed list
| Event | Dimension `d` | Meaning |
|---|---|---|
| `page_open` | none | one page load (also counts the daily unique visitor) |
| `device` | `phone`, `desktop` | once per page load |
| `lang` | `sr-Latn`, `sr-Cyrl`, `en` | once per page load |
| `source` | `direct`, `google`, `instagram`, `facebook`, `tiktok`, `viber`, `other` | once per page load, from `utm_source` or the referrer host |
| `post_opened`, `filter_used`, `post_shared`, `poster_opened`, `message_sent` | none | use |
| `city_picked` | city id from `cities.json` (`^[a-z0-9-]{2,40}$`) | city picked |
| `post_started`, `post_step2`, `post_step3`, `post_published`, `post_failed` | `lost`, `found` | posting steps |
| `alert_dialog_opened`, `alert_on`, `alert_off`, `alert_blocked`, `alert_unsupported` | none | alerts |

Anything else gets 400 and the whole batch is dropped. `visitors` is written by the server only.

## Server rules
- Visitor set: `HMAC(random daily key, address (IPv6 /64) + user agent)`, memory only, dropped with the key at midnight Europe/Belgrade; only its size is saved.
- Not counted (still answered 204): `Sec-GPC: 1`, `DNT: 1`, bot-like or empty user agents.
- Buffered in memory, saved about once a minute and at shutdown (table `site_stats`, additive upsert).
- Rate limit 30 requests per minute per client; body limit 2 KB.

## Reading (owner)
- `GET /api/v1/admin/stats?days=7|30|90` (header `X-Admin-Token`): daily visitors and page opens, totals per event and dimension, numbers from existing data, restart days. City counts of 1 to 4: `n` is null, `label` is `<5`.
- `GET /api/v1/admin/stats.csv?days=7|30|90`: columns `day,event,dim,count`.
- "Visitors" are summed per day; the same person on two days counts twice. Days with a restart may count some people twice.

## Adding an event
Edit the list in `server/internal/stats/stats.go`, the enum in `docs/api/openapi.yaml` and this table, then add the client call.

## Applying the migration
`migrations/0002_site_stats.sql` creates `site_stats` and `site_stats_restart_days` and grants them to `macker_app`. `make db-migrate` applies every file in `migrations/` in order; `deploy/deploy.sh` applies new files once, after a backup.
