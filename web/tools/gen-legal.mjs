// Story 084: builds the static privacy and terms pages (web/privatnost/, web/uslovi/ and the sr-Cyrl and en versions)
// from web/tools/legal-content.mjs. The output is committed (no build step on the server); a test fails if a page is
// out of date. Usage: node web/tools/gen-legal.mjs   (or: make legal-pages is not needed, run the command above)
import { writeFileSync, mkdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { LEGAL, LANGS } from '../js/config.js';
import { SOURCE, UPDATED, CONTROLLER, SITE, NAMES, OWNER_CHECKS } from './legal-content.mjs';

const KEEP0 = '';
const KEEP1 = '';
export const keep = (s) => `${KEEP0}${s}${KEEP1}`;

const L2C = {
  a: 'а', b: 'б', c: 'ц', č: 'ч', ć: 'ћ', d: 'д', đ: 'ђ', e: 'е', f: 'ф', g: 'г', h: 'х', i: 'и', j: 'ј', k: 'к', l: 'л',
  m: 'м', n: 'н', o: 'о', p: 'п', r: 'р', s: 'с', š: 'ш', t: 'т', u: 'у', v: 'в', z: 'з', ž: 'ж',
};
const DIGRAPH = { lj: 'љ', nj: 'њ', dž: 'џ' };
const isUpper = (c) => c !== c.toLowerCase();

/** Serbian Latin to Cyrillic. Digraphs lj, nj, dž become one letter. Only call it on text, never on markup. */
export function toCyrillic(s) {
  let out = '';
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    const two = (c + (s[i + 1] ?? '')).toLowerCase();
    if (DIGRAPH[two]) { out += isUpper(c) ? DIGRAPH[two].toUpperCase() : DIGRAPH[two]; i++; continue; }
    const m = L2C[c.toLowerCase()];
    out += m ? (isUpper(c) ? m.toUpperCase() : m) : c;
  }
  return out;
}

const C2L = { ...Object.fromEntries(Object.entries(L2C).map(([l, c]) => [c, l])), љ: 'lj', њ: 'nj', џ: 'dž' };
/** Cyrillic back to Latin (tests: the controller address must read the same in both scripts). */
export function toLatin(s) {
  let out = '';
  for (const c of s) {
    const m = C2L[c.toLowerCase()];
    if (!m) { out += c; continue; }
    out += isUpper(c) ? m[0].toUpperCase() + m.slice(1) : m;
  }
  return out;
}

export const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/** Turns the text parts of an HTML string into Cyrillic (sr-Cyrl) and removes the keep marks. Markup is left alone. */
export const finish = (s, lang) => {
  const parts = s.split(/(<!--[\s\S]*?-->|<[^>]+>|[\s\S]*?)/);
  const out = parts.map((p, i) => (i % 2 ? p : lang === 'sr-Cyrl' ? toCyrillic(p) : p)).join('');
  return out.replace(/[]/g, '');
};

const pathOf = (kind, lang) => LEGAL[kind][lang];
const fileOf = (kind, lang) => `${pathOf(kind, lang).slice(1)}index.html`; // relative to web/

function expand(text, lang, ui) {
  return text
    .replace(/\{\{OC:(\w+)\}\}/g, (_, id) => {
      if (!OWNER_CHECKS[id]) throw new Error(`unknown OWNER-CHECK id ${id}`);
      return `<!-- OWNER-CHECK ${id}: ${OWNER_CHECKS[id]} -->`;
    })
    .replace(/\{\{EMAIL\}\}/g, `<a href="mailto:${CONTROLLER.email}">${keep(CONTROLLER.email)}</a>`)
    .replace(/\{\{CTRL\}\}/g, `${keep(CONTROLLER.name)}, ${CONTROLLER.street}, ${CONTROLLER.town}`)
    .replace(/\{\{N:(\w+)\}\}/g, (_, n) => {
      if (!NAMES[n]) throw new Error(`unknown name ${n}`);
      return keep(lang === 'sr-Cyrl' ? NAMES[n] : n);
    })
    .replace(/\{\{K:([^}]+)\}\}/g, (_, k) => keep(k))
    .replace(/\{\{L:(privacy|terms)\|([^}]+)\}\}/g, (_, k, label) => `<a href="${pathOf(k, lang)}">${label}</a>`)
    .replace(/\{\{POV\}\}/g, `${ui.commissioner} (<a href="https://www.poverenik.rs/" rel="noopener">${keep('poverenik.rs')}</a>)`)
    .replace(/\{\{A:dpa\|([^}]+)\}\}/g, (_, label) => `<a href="https://www.anthropic.com/legal/data-processing-addendum" rel="noopener">${label}</a>`);
}

const LANG_LABEL = { 'sr-Latn': 'Latinica', 'sr-Cyrl': 'Ћирилица', en: 'English' };

/** One page as HTML. kind is 'privacy' or 'terms'; lang one of LANGS. */
export function render(kind, lang) {
  const src = SOURCE[lang === 'en' ? 'en' : 'sr-Latn'];
  const ui = src.ui;
  const c = src[kind];
  const other = kind === 'privacy' ? 'terms' : 'privacy';
  const f = (s) => finish(expand(s, lang, ui), lang);
  const url = (l) => `${SITE}${pathOf(kind, l)}`;
  const title = f(c.title);
  const desc = esc(f(c.desc));
  const ogLocale = lang === 'en' ? 'en_GB' : 'sr_RS';
  const body = c.sections.map((s, i) => {
    const blocks = s.body.map(([t, v]) => (t === 'p' ? `<p>${f(v)}</p>` : `<ul>\n${v.map((li) => `<li>${f(li)}</li>`).join('\n')}\n</ul>`)).join('\n');
    return `<section id="s${i + 1}">\n<h2>${f(s.h)}</h2>\n${blocks}\n</section>`;
  }).join('\n');
  const langNav = LANGS.map((l) => (l === lang
    ? `<a href="${pathOf(kind, l)}" lang="${l}" hreflang="${l}" aria-current="page">${LANG_LABEL[l]}</a>`
    : `<a href="${pathOf(kind, l)}" lang="${l}" hreflang="${l}">${LANG_LABEL[l]}</a>`)).join('\n');
  return `<!doctype html>
<html lang="${lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${title}</title>
<meta name="description" content="${desc}">
<link rel="canonical" href="${url(lang)}">
${LANGS.map((l) => `<link rel="alternate" hreflang="${l}" href="${url(l)}">`).join('\n')}
<link rel="alternate" hreflang="x-default" href="${url('sr-Latn')}">
<meta property="og:type" content="website">
<meta property="og:site_name" content="Gde je Mačker">
<meta property="og:locale" content="${ogLocale}">
<meta property="og:url" content="${url(lang)}">
<meta property="og:title" content="${esc(title)}">
<meta property="og:description" content="${desc}">
<link rel="icon" href="/favicon.ico" sizes="32x32">
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/css/tokens.css">
<link rel="stylesheet" href="/css/legal.css">
</head>
<body>
<header class="lg-head">
<a class="lg-brand" href="/?lang=${lang}">${f('Gde je Mačker')}</a>
<nav class="lg-nav" aria-label="${esc(f(ui.langNav))}">
${langNav}
</nav>
</header>
<main class="lg">
<h1>${f(c.h1)}</h1>
<p class="lg-meta">${f(ui.updated)} <time datetime="${UPDATED}">${f(ui.dateText)}</time></p>
<nav class="lg-nav lg-docs" aria-label="${esc(f(ui.pageNav))}">
<a href="${pathOf(other, lang)}">${f(ui[other])}</a>
<a href="/?lang=${lang}">${f(ui.home)}</a>
</nav>
<section class="lg-summary" id="summary">
<h2>${f(c.summaryH)}</h2>
<ul>
${c.summary.map((li) => `<li>${f(li)}</li>`).join('\n')}
</ul>
</section>
${body}
</main>
<footer class="lg-foot">
<h2>${f(ui.contactH)}</h2>
<p>${f(ui.ctrlLabel)} ${f('{{CTRL}}')}</p>
<p>${f(ui.contactP)} ${f('{{EMAIL}}')}</p>
</footer>
</body>
</html>
`;
}

/** Every page: { 'privatnost/index.html': html, ... } relative to web/. */
export function allPages() {
  const pages = {};
  for (const kind of ['privacy', 'terms']) for (const lang of LANGS) pages[fileOf(kind, lang)] = render(kind, lang);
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
