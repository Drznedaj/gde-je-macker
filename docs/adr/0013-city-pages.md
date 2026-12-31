# ADR 0013: Server-rendered city pages, indexable, and what they may show

Status: proposed (story 075; owner decision 30 and 31 Dec 2026). Builds on ADR 0002 (what the public sees), ADR 0003
(contact stays private), ADR 0005 (reunited posts) and ADR 0011 (share pages, single posts stay noindex).

## Context
Single posts are noindex on purpose (ADR 0011). Searches such as "nestali psi Beograd" need one page that search engines
and assistants without JavaScript can read, with the current posts of a city and plain advice text.

## Decision
1. **The Go server renders `GET /beograd/` (Latin) and `GET /beograd/cirilica/` (Cyrillic).** `/beograd` redirects (301)
   to `/beograd/`. One page per city, not one per kind: with few posts at launch three nearly empty pages would be worse.
   Cities are a list in `server/internal/posts/city.go`; only Beograd is on, a second city is one line there plus its path
   in `deploy/Caddyfile`. A city that is off is a plain 404.
2. **Which posts: approved posts only.** The app shows pending posts too (ADR 0002 stays as it is for the app), but this
   page is indexed by search engines, so it lists only posts that passed the check: active, `moderation = 'approved'`, not
   expired. A pending post is not listed until it is approved. A post is a candidate when it is within 60 km of the city
   centre (a distance limit in SQL, using the spatial index, so many posts elsewhere can never push the city's posts out) and
   its nearest city of the app's list is the page's city (the share-page rule). Three parts: lost dogs, lost cats, found
   pets; newest first, at most 24 each. Reunited posts are not listed (the kept-post gallery is a separate feature). Held,
   rejected, removed, deleted and expired posts are gone at the next request (no server-side cache).
3. **What may be shown (an allow list):** the cover photo (`/api/v1/media/{id}.webp`, which itself answers 404 for a post
   that is not public), the pet's name (cleaned, capped, "Bez imena" when empty), species, the date last seen and a link to
   `/p/{id}`. **Never:** contact, free text, coordinates, areas finer than the city, chip data, sex, the manage token. The
   query selects a fixed column list (`cityColumns`) and a test pins it. The point is read only to find the nearest city
   and is dropped in the store.
4. **Indexable:** no noindex, canonical, hreflang between the two scripts, Open Graph with the general picture. No JSON-LD:
   the CSP allows no inline script and the page does not need it. The page is also listed in `sitemap.xml`.
5. **Strict CSP unchanged:** no inline script or style, no JavaScript at all on these pages; the styles come from
   `/css/city.css`. All user text (the name) goes through `html/template`. The Cyrillic text is made from the Latin text by
   a fixed transliteration; pet names stay as typed.
6. **Limits and logs:** a per-client request limit (like the share pages, in memory), `Cache-Control: no-cache` so a deleted
   post cannot stay in a browser or shared cache, and the log line carries the route pattern only, never address or path
   detail. Reading is bounded: the newest 2000 approved posts within 60 km are read, and the city filter and the cap of 24
   run on those.
7. **Links into the app:** the buttons open `/?city=beograd&lang=<script>` (plus `&new=lost` or `&new=found`). The app uses
   `city` and `lang` for that visit only, removes them from the address and does not overwrite the saved city or language.
   The Cyrillic page keeps the script (`lang=sr-Cyrl`, `/privatnost/cirilica/`).
8. **Advice text** (first hours for a lost dog or cat, what to do when you find one, how alerts work) is fixed text in the
   code. It names no phone numbers, addresses, institutions, laws or statistics, and it describes what really happens: a
   post is on the map at once, goes through a short automatic check and is hidden if something is unclear.

## Consequences
- A post's name, photo and date become findable through the city page, while the post page itself stays noindex. When an
  owner deletes a post it disappears from the city page at the next request; search engines may keep a copy of the city
  page for a while, as with any page.
- A pending post is on the map but not on the city page for the first minutes, until it is approved.
- With more than 2000 approved posts within 60 km of one city, the oldest ones fall outside the scan. Revisit when that is
  near.
- ADR 0002, 0003 and 0011 are not changed.
