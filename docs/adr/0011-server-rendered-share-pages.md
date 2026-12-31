# ADR 0011: Server-rendered share pages, noindex, and what they may show

Status: proposed (story 074; owner decision 30 Dec 2026: single posts do not appear in Google). Builds on ADR 0002
(retention and what the public sees), ADR 0003 (contact stays private) and ADR 0005 (kept reunited posts).

## Context
A shared post was `https://gdejemacker.rs/#/p/{id}`. Facebook, Viber and WhatsApp never see the part after `#`, so every
shared pet showed the same general preview, and our photos are WebP only, which previews do not reliably show.

## Decision
1. **The Go server renders `GET /p/{id}`** (a small HTML page with Open Graph and Twitter tags) and
   **`GET /p/{id}/slika.jpg`** (a 1200x630 JPEG made on request, nothing stored). People are moved on to the app
   at `/#/p/{id}` by an external script (the CSP allows no inline script); without JavaScript a plain link does it.
2. **What may be shown (an allow list):** kind, species, the pet's name, the nearest city of the app's own city list
   (never coordinates), the date last seen, and the first photo. **Never:** contact (ADR 0003), the free text, the exact
   or rounded place, chip data, sex and other attributes, the manage token. The page query selects only these columns, so
   a new field must be added on purpose; a test enforces the list.
3. **Same visibility as the public API** (ADR 0002): rejected, held, removed, deleted, expired and unknown posts give one
   identical 404 page with general tags and no hint why. A reunited post is shown only when the owner chose to keep it
   (ADR 0005), as "Name je ponovo kod kuće" (neutral: a kept post no longer knows the sex) with the cover photo, nothing else. Visibility is checked on every request, also for
   the picture.
4. **Noindex, on purpose.** Both routes send `X-Robots-Tag: noindex` and the page has a robots meta tag, but
   `robots.txt` does not block `/p/`, because preview robots must be able to read the page. Single posts stay out of
   search results; city pages (story 075) will bring searches. When an owner deletes a post, no copy stays in a search
   index. `Cache-Control: no-cache` on the page and `public, max-age=300, must-revalidate` on the picture keep stale
   copies short-lived.
5. **Limits:** at most 2 pictures rendered at once (others wait up to 3 seconds for a free slot, at most 16 waiting, then 503 with `Retry-After`), a size and pixel limit before
   decoding the stored WebP, and a per-client request limit like the other public routes. No new dependency: the existing
   WebP library decodes, the standard library encodes the JPEG.
6. **Logs** carry the route pattern only (`GET /p/{id}`), never the id, the name or the client address.

## Consequences
- Previews show the pet, name, city and date. A name is user text, so every value is escaped by `html/template`, and
  control characters are removed and the length is capped.
- **Facebook, Viber, WhatsApp and others keep their own copy of a preview (and the image) for a while after a post is
  deleted, hidden or marked reunited.** We cannot purge it; the page and picture themselves turn 404 at once. The owner
  should know this when deleting a post that was shared.
- A pet's name can contain something the owner typed on purpose (a number, a place). It is the only user-typed text
  shown; it is already public on the post itself.
- The embedded city list (`server/internal/posts/cities.json`) is a copy of `web/data/cities.json` (the Docker build
  context is `server/`); a test fails when they differ.
- ADR 0002 and ADR 0003 are not changed; this ADR only adds a new public surface that follows them.
