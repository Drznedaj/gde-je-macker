# Privacy page and terms (story 084)

Public pages, in three languages: `/privatnost/` and `/uslovi/` (sr-Latn), `/privatnost/cirilica/` and `/uslovi/cirilica/` (sr-Cyrl), `/privacy/` and `/terms/` (en). They say who runs the site, what is stored, for how long, who else sees it and what people can ask for.

## Where the text lives
- Text: `web/tools/legal-content.mjs` (sr-Latn and en). The sr-Cyrl pages are made from the Latin text, so the scripts cannot differ.
- Build: `node web/tools/gen-legal.mjs` writes the six `index.html` files. They are committed; `web/tests/legal084.test.mjs` fails if a page is out of date.
- Look: `web/css/legal.css` on `web/css/tokens.css`. No script, no inline style (CSP).
- Sentences the owner or a lawyer must confirm are HTML comments `<!-- OWNER-CHECK id: ... -->` (not visible). The list of ids is `OWNER_CHECKS` in the content file. No visible placeholder may remain (a test fails on `[Dopuniti`, `[To be completed` and the like). Do not merge a text change that removes a marker without the owner's word.
- Date: change `UPDATED` in the content file and the six `<lastmod>` lines in `web/sitemap.xml` (a test compares them).
- Links in the app: footer in `web/index.html` (`.legal-links`), the note at the end of the post form (step 3), the alerts dialog (`alerts.js`), the private message box (`messages.js`). They open in a new tab so typed text is not lost. Keys `legal.*` in the three dictionaries.

## Which code changes need a page update
Update the page (and the date) in the same PR when a change touches any of these:

| Change | Page section |
|---|---|
| New field on a post or message, a changed limit, rounding of the public point (`round3`, ADR 0002) | When you publish a post, Private messages |
| Photo handling: re-encode, storage provider or bucket location, EXIF stripping | When you publish a post, Who else sees data |
| Contact handling or its visibility | When you publish a post |
| Chip number handling (ADR 0006) | Chip number |
| Retention: `RetentionPeriod`, `DefaultLifetime`, orphan photo age, `SubscriptionMaxAge`, alert send cleanup, backup counts (`deploy/backup.sh`), keeping reunited posts (ADR 0005) | How long we keep data |
| Alerts: cell precision, what a subscription stores, daily cap, new transports (FCM, APNs), push services allowlist (ADR 0007, 0009) | Alerts about lost pets, Who else sees data |
| Moderation: what is sent to Anthropic, a new processor or model, checks on messages, the report rules (ADR 0008) | Private messages, Reports, Automatic check, Who else sees data, Transfer abroad |
| Site statistics: any new event or dimension, new storage (ADR 0010, `docs/stats.md`) | Statistics |
| Anything kept on the device: a new `localStorage`, `sessionStorage`, `IndexedDB` key or cookie | On your device |
| IP address use, logging (Caddyfile log filters, server logs), any new third-party host, script, font or map source | IP address and the map, Who else sees data |
| Hosting, backup (object lock 56 days, noncurrent versions 1 day, 14 daily + 8 weekly: `deploy/host-setup.md`) or mail provider changes | Who else sees data |
| A new feature that collects or shows personal data (accounts, sightings, comments) | Everything; also the Terms |
| Contact address or controller details | The constants in `legal-content.mjs` |

Stories for alerts, storage, moderation and statistics must say in their report whether the page needed a change.

## Server
Caddy serves `/privatnost/` and the others from `web/` with its default directory index, and redirects `/privatnost` to `/privatnost/`. No Caddy change is needed. Nothing rewrites paths to `index.html`, and the service worker has no fetch handler, so the pages are plain static files.
