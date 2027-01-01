// Story 076: builds the static guide pages (web/vodici/<slug>/ and <slug>/cirilica/) from web/tools/guides-content.mjs.
// Same idea as the privacy page (gen-legal.mjs, whose toCyrillic and helpers it reuses): the output is committed, no build
// step on the server, and a test fails if a page is out of date. Usage: node web/tools/gen-guides.mjs
import { writeFileSync, mkdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { LEGAL } from '../js/config.js';
import { esc, finish, keep } from './gen-legal.mjs';
import { GUIDES, UI, SITE, OG_IMAGE } from './guides-content.mjs';

export const GUIDE_LANGS = ['sr-Latn', 'sr-Cyrl'];
const fileOf = (guide, lang) => `${guide.paths[lang].slice(1)}index.html`; // relative to web/

/** Inline markup to HTML (still Latin; finish() makes the Cyrillic). */
function inline(s, lang, guide) {
  const re = /\*\*(.+?)\*\*|\[([^\]]+)\]\(([^)]+)\)|\{\{TEL:([^|}]+)\|([^}]+)\}\}|\{\{K:([^}]+)\}\}|\{\{DATE\}\}/g;
  let out = '';
  let last = 0;
  for (const m of s.matchAll(re)) {
    out += esc(s.slice(last, m.index));
    last = m.index + m[0].length;
    if (m[1] !== undefined) out += `<strong>${inline(m[1], lang, guide)}</strong>`;
    else if (m[2] !== undefined) {
      if (m[3] === '{{MAP}}') out += `<a href="/?new=lost&amp;lang=${lang}">${inline(m[2], lang, guide)}</a>`;
      else out += `<a href="${esc(m[3])}" rel="noopener">${inline(m[2], lang, guide)}</a>`;
    } else if (m[4] !== undefined) out += `<a href="tel:${m[4]}">${esc(m[5])}</a>`;
    else if (m[6] !== undefined) out += keep(esc(m[6]));
    else out += `<time datetime="${guide.updated}">${esc(guide.dateText)}</time>`;
  }
  return out + esc(s.slice(last));
}

const block = ([type, v], lang, guide) => {
  const f = (s) => inline(s, lang, guide);
  if (type === 'p') return `<p>${f(v)}</p>`;
  if (type === 'em') return `<p><em>${f(v)}</em></p>`;
  return `<${type}>\n${v.map((li) => `<li>${f(li)}</li>`).join('\n')}\n</${type}>`;
};

/** One page as HTML. guide is an entry of GUIDES; lang is sr-Latn or sr-Cyrl. */
export function render(guide, lang) {
  const f = (s) => finish(s, lang);
  const url = (l) => `${SITE}${guide.paths[l]}`;
  const title = f(esc(guide.title));
  const desc = f(esc(guide.desc));
  const sections = guide.sections.map((s) => `<section>\n<h2>${f(esc(s.h))}</h2>\n${s.body.map((b) => f(block(b, lang, guide))).join('\n')}\n</section>`).join('\n');
  const intro = guide.intro.map((b) => f(block(b, lang, guide))).join('\n');
  const switchLinks = GUIDE_LANGS.map((l) => {
    const label = l === 'sr-Latn' ? f(keep('Latinica')) : 'Ћирилица';
    return `<a href="${guide.paths[l]}" lang="${l}" hreflang="${l}"${l === lang ? ' aria-current="page"' : ''}>${label}</a>`;
  }).join('\n');
  return `<!doctype html>
<html lang="${lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${title}</title>
<meta name="description" content="${desc}">
<link rel="canonical" href="${url(lang)}">
${GUIDE_LANGS.map((l) => `<link rel="alternate" hreflang="${l}" href="${url(l)}">`).join('\n')}
<link rel="alternate" hreflang="x-default" href="${url('sr-Latn')}">
<meta property="og:type" content="article">
<meta property="og:site_name" content="Gde je Mačker">
<meta property="og:locale" content="sr_RS">
<meta property="og:url" content="${url(lang)}">
<meta property="og:title" content="${title}">
<meta property="og:description" content="${desc}">
<meta property="og:image" content="${OG_IMAGE}">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<link rel="icon" href="/favicon.ico" sizes="32x32">
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/css/tokens.css">
<link rel="stylesheet" href="/css/guide.css">
</head>
<body>
<header class="gd-head">
<a class="gd-brand" href="/?lang=${lang}">${lang === 'sr-Cyrl' ? 'Где је Мачкер' : UI.brand}</a>
<nav class="gd-nav" aria-label="${f(esc(UI.langNav))}">
${switchLinks}
</nav>
</header>
<main class="gd">
<h1>${f(esc(guide.h1))}</h1>
${intro}
${sections}
</main>
<footer class="gd-foot">
<a href="/?lang=${lang}">${f(UI.home)}</a>
<a href="${LEGAL.privacy[lang]}">${f(UI.privacy)}</a>
</footer>
</body>
</html>
`;
}

/** Every page: { 'vodici/<slug>/index.html': html, ... } relative to web/. */
export function allPages() {
  const pages = {};
  for (const g of GUIDES) for (const lang of GUIDE_LANGS) pages[fileOf(g, lang)] = render(g, lang);
  return pages;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const web = join(dirname(fileURLToPath(import.meta.url)), '..');
  for (const [rel, html] of Object.entries(allPages())) {
    mkdirSync(dirname(join(web, rel)), { recursive: true });
    writeFileSync(join(web, rel), html);
    console.log(`wrote web/${rel}`);
  }
}
