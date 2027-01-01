# Guides (story 076)

Static, indexable how-to pages under `/vodici/<slug>/` (sr-Latn) and `/vodici/<slug>/cirilica/` (sr-Cyrl). First guide: a pet ran away because of fireworks, `/vodici/ljubimac-pobegao-od-vatrometa/`. Built like the privacy page (`docs/privacy-page.md`): generated, committed, no script, no inline style, no Caddy change.

## Where things live
- Text: `web/tools/guides-content.mjs`, one entry per guide in `GUIDES`. Write the Latin text only; the sr-Cyrl page is made from it with `toCyrillic` from `web/tools/gen-legal.mjs`. Foreign names stay Latin with `{{K:Name}}`.
- Build: `node web/tools/gen-guides.mjs` writes the `index.html` files. `web/tests/guides076.test.mjs` fails if a page is out of date.
- Look: `web/css/guide.css` on `web/css/tokens.css` (16 px text, about 65 characters per line).
- Adding a guide: add an entry (paths, `updated`, `dateText`, title, description, sections), run the generator, add two `<url>` lines with `<lastmod>` to `web/sitemap.xml`, update the counts in the sitemap tests. Link it from where it helps (home footer: `LEGAL` in `web/js/config.js`, `legal.*` keys in the three dictionaries, `web/index.html`).
- The map link in a guide is `{{MAP}}`: it becomes `/?new=lost&lang=<script>` and opens the lost-pet form.
- Belgrade page: one link in the footer (`server/internal/posts/city.go`).

## Text changes
The owner approved the text word for word. Change it only with the owner's word, and change `updated` and `dateText` with it (the sitemap `lastmod` must match; a test compares them).
