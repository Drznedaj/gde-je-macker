# Share pages: `/p/{id}` and `/p/{id}/slika.jpg`

Story 074, decision record: `docs/adr/0011-server-rendered-share-pages.md`. These two routes are NOT part of
`docs/api/openapi.yaml` (that file is only `/api/v1`). Caddy sends `/p/*` to the Go server; the code is
`server/internal/posts/share.go`.

## `GET /p/{id}`: the page
- Small HTML page in Serbian Latin (`html/template`, everything escaped). It carries the link-preview tags
  (`og:title`, `og:description`, `og:url`, `og:image` with width, height and alt, `og:site_name`, `og:locale`,
  `twitter:card`), a robots meta tag `noindex`, the photo, a few facts and a normal link to `/#/p/{id}`.
- People land in the app: `<script src="/js/share-open.js" defer>` (external, the CSP allows no inline script) replaces
  the location with `/#/p/{id}`, passing `utm_source` (or the source worked out from the referrer) and `?lang=` on.
  Without JavaScript the link on the page does the same by hand.
- Title: "Nestao pas: Reks, Beograd", "Pronađena mačka, Niš" (gender follows the species; no name = species only).
  Description: species, city, date last seen, then "Pogledajte oglas i javite se vlasniku ako ga vidite." (lost) or
  "... javite se ako je ovo vaš pas." (found). The city is the nearest entry of the app's list
  (`web/data/cities.json`, embedded copy in `server/internal/posts/cities.json`, a test keeps them equal). Dates are in
  Europe/Belgrade time.
- Visibility is the same as the public `GET /api/v1/posts/{id}` (active, moderation pending or approved, not
  expired), plus kept reunited posts (ADR 0005), which show "Reks je ponovo kod kuće" and the cover photo only, with no
  redirect script. Anything else (rejected, held, removed, deleted, expired, not reunited-and-kept, unknown id, bad
  id) is the same 404 page ("Ovaj oglas više nije dostupan", a button "Pogledajte mapu"): general preview tags, no hint why. All pages use `/css/tokens.css` and `/css/share.css`, no inline style.
- Headers: `X-Robots-Tag: noindex`, `Cache-Control: no-cache`, `X-Content-Type-Options: nosniff`.
- Limit per client: 600 requests per hour (429 + Retry-After). Link-preview robots share addresses, so it is generous.

## `GET /p/{id}/slika.jpg`: the preview picture
- JPEG 1200x630: the first photo, scaled to fit whole (never cut off) and centred on a plain background in the app's
  colour (`#4F46E5`). No metadata (re-encoded from pixels). Made on every request, nothing is stored.
- Same visibility check as the page on every request; no photo or not visible = 404. A page without a photo uses
  `/img/og-image.png` as `og:image`.
- At most 2 pictures are rendered at the same time; others wait up to 3 seconds for a free slot (at most 16 waiting; a closed connection stops waiting), then get 503 with `Retry-After`. The stored WebP is read with
  a size limit (8 MiB) and a pixel limit (4 million) before decoding. Per client: 120 per hour.
- Headers: `Cache-Control: public, max-age=300, must-revalidate`, `X-Robots-Tag: noindex`.

## What is never on the page, in tags, logs or headers
Contact, the post's free text, the exact place or any coordinates, chip data, sex, neutered, manage token. The
query that feeds the page selects only kind, species, name, the location (turned into the nearest city at once), date and the first photo id
(`shareView`); a test fails if a field is added. Logs carry the route pattern (`GET /p/{id}`), never the id.

## Configuration
`SITE_URL` (optional, default `https://gdejemacker.rs`) is the origin used for absolute URLs in the tags.

## Checks
`deploy/verify.sh` asks for an unknown id and expects 404 with `X-Robots-Tag: noindex` for both routes.
Facebook, Viber and others keep their own copy of a preview for a while after a post is deleted; we cannot purge it.
