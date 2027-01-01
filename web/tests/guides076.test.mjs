// Story 076: the fireworks guide. Static pages in two scripts, generated from one Latin source, complete without
// JavaScript, indexable, linked from the app and the Belgrade page. The pages are generated (web/tools/gen-guides.mjs);
// this test also fails if they are stale.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { LEGAL } from '../js/config.js';
import { render, allPages, GUIDE_LANGS } from '../tools/gen-guides.mjs';
import { toCyrillic } from '../tools/gen-legal.mjs';
import { GUIDES, SITE, OG_IMAGE } from '../tools/guides-content.mjs';

const p = (rel) => fileURLToPath(new URL(rel, import.meta.url));
const read = (rel) => readFileSync(p(rel), 'utf8');
const guide = GUIDES.find((g) => g.id === 'fireworks');
const fileFor = (g, lang) => `..${g.paths[lang]}index.html`;
const page = (g, lang) => read(fileFor(g, lang));
const all = GUIDES.flatMap((g) => GUIDE_LANGS.map((lang) => ({ g, lang, html: page(g, lang) })));
const body = (h) => h.replace(/<!--[\s\S]*?-->/g, '').replace(/<head>[\s\S]*?<\/head>/, '');
const text = (h) => body(h).replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ');
const count = (h, re) => (h.match(re) ?? []).length;

// The links of the approved text (PM folder, guides/pobegao-od-vatrometa.md), in order; {MAP} is the app's lost-pet form.
const SOURCE_LINKS = [
  'https://www.veterinabeograd.rs/prijavite-nestanak-ljubimca',
  'https://www.veterinabeograd.rs/traze-ih-vlasnici',
  '{MAP}',
  'https://pmc.ncbi.nlm.nih.gov/articles/PMC5789300/',
  'https://www.cats.org.uk/help-and-advice/lost-found-and-feral-cats/lost-a-cat',
  'https://www.humaneworld.org/en/resources/what-do-if-you-lose-your-pet',
  'https://www.maddiesfund.org/what-you-dont-know-about-lost-pets-can-hurt-them.htm',
  'https://katalbrecht.substack.com/p/do-not-call-a-loose-stray-dog',
  'https://www.battersea.org.uk/pet-advice/dog-advice/dogs-and-fireworks',
  'https://www.battersea.org.uk/pet-advice/cat-advice/cats-and-fireworks',
  'https://www.veterinabeograd.rs/prijavite-nestanak-ljubimca',
];
const hrefs = (h) => [...body(h).matchAll(/<a href="([^"]+)"/g)].map((m) => m[1]);

test('both pages exist and are up to date with the generator', () => {
  for (const g of GUIDES) for (const lang of GUIDE_LANGS) {
    assert.ok(existsSync(p(fileFor(g, lang))), `${g.id} ${lang}`);
    assert.equal(page(g, lang), render(g, lang), `${g.id} ${lang} is stale: run node web/tools/gen-guides.mjs`);
  }
  assert.equal(Object.keys(allPages()).length, GUIDES.length * 2);
  assert.deepEqual(guide.paths, { 'sr-Latn': '/vodici/ljubimac-pobegao-od-vatrometa/', 'sr-Cyrl': '/vodici/ljubimac-pobegao-od-vatrometa/cirilica/' });
});

test('head: language, title, description, canonical, hreflang, Open Graph article with the general picture, icons, indexable', () => {
  const titles = new Set();
  for (const { g, lang, html } of all) {
    assert.match(html, new RegExp(`<html lang="${lang}">`));
    assert.match(html, new RegExp(`<link rel="canonical" href="${SITE}${g.paths[lang]}">`));
    for (const l of GUIDE_LANGS) assert.match(html, new RegExp(`<link rel="alternate" hreflang="${l}" href="${SITE}${g.paths[l]}">`));
    assert.match(html, new RegExp(`<link rel="alternate" hreflang="x-default" href="${SITE}${g.paths['sr-Latn']}">`));
    const title = html.match(/<title>([^<]+)<\/title>/)[1];
    const desc = html.match(/<meta name="description" content="([^"]+)"/)[1];
    assert.ok(title.includes(lang === 'sr-Cyrl' ? 'Где је Мачкер' : 'Gde je Mačker'), title);
    assert.ok(desc.length >= 120 && desc.length <= 160, `${lang} description length ${desc.length}`);
    assert.ok(!titles.has(title)); titles.add(title);
    assert.match(html, /<meta property="og:type" content="article">/);
    assert.match(html, new RegExp(`<meta property="og:image" content="${OG_IMAGE}">`));
    assert.equal(OG_IMAGE, `${SITE}/img/og-image.png`);
    assert.ok(existsSync(p('../img/og-image.png')));
    assert.match(html, /<link rel="icon" href="\/favicon\.ico"/);
    assert.match(html, /<link rel="icon" href="\/favicon\.svg"/);
    assert.doesNotMatch(html, /noindex|ld\+json/);
  }
});

test('sitemap lists both pages with the date of the content', () => {
  const s = read('../sitemap.xml');
  for (const lang of GUIDE_LANGS) {
    const re = new RegExp(`<loc>${SITE}${guide.paths[lang]}</loc>\\s*<lastmod>([^<]+)</lastmod>`);
    assert.equal(s.match(re)?.[1], guide.updated, lang);
  }
  assert.match(guide.updated, /^\d{4}-\d{2}-\d{2}$/);
  for (const { g, html } of all) assert.equal(html.match(/<time datetime="([^"]+)">/)[1], g.updated);
});

test('no script, no inline style, no handler, only our own stylesheet, nothing from other hosts but outbound anchors', () => {
  for (const { lang, html } of all) {
    assert.doesNotMatch(html, /<script/i, lang);
    assert.doesNotMatch(html, /<style/i, lang);
    assert.doesNotMatch(html, /\sstyle\s*=/i, lang);
    assert.doesNotMatch(html, /\son[a-z]+\s*=/i, lang);
    assert.doesNotMatch(html, /javascript:/i, lang);
    assert.deepEqual([...html.matchAll(/<link rel="stylesheet" href="([^"]+)"/g)].map((m) => m[1]), ['/css/tokens.css', '/css/guide.css'], lang);
    assert.match(html, /<meta name="viewport" content="width=device-width, initial-scale=1">/);
    for (const m of html.matchAll(/<(?:link|meta)[^>]+(?:href|content)="(https?:\/\/[^"]+)"/g)) assert.ok(m[1].startsWith(SITE), `${lang}: ${m[1]}`);
  }
  const css = read('../css/guide.css');
  assert.match(css, /var\(--bg\)/);
  assert.match(css, /font:16px/);
  assert.match(css, /max-width:65ch/);
  assert.match(css, /overflow-wrap:anywhere/);
  assert.match(css, /min-height:var\(--tap\)/);
  assert.doesNotMatch(css, /@import|url\(http/);
});

test('structure: one h1, h2 sections, numbered list stays ol, bold stays, date in time', () => {
  for (const { lang, html } of all) {
    assert.equal(count(html, /<h1>/g), 1, lang);
    assert.equal(count(html, /<h2>/g), 8, lang);
    assert.equal(count(html, /<ol>/g), 1, lang);
    assert.equal(count(html, /<\/ol>/g), 1, lang);
    assert.ok(html.indexOf('<h1>') < html.indexOf('<h2>'));
    const olItems = html.match(/<ol>([\s\S]*?)<\/ol>/)[1];
    assert.equal(count(olItems, /<li>/g), 3, lang);
    assert.ok(count(html, /<strong>/g) >= 15, lang);
    assert.equal(count(html, /<time datetime="2027-01-01">/g), 1, lang);
  }
  const [a, b] = GUIDE_LANGS.map((l) => page(guide, l));
  for (const re of [/<h2>/g, /<li>/g, /<p>/g, /<strong>/g, /<em>/g, /<a /g, /<section>/g]) assert.equal(count(b, re), count(a, re), String(re));
});

test('phone is a tel: link that dials 011 276 43 66; the extension stays text', () => {
  for (const { lang, html } of all) {
    assert.ok(html.includes('<a href="tel:+381112764366">011 276 43 66</a>, '), lang);
    assert.equal(count(html, /href="tel:/g), 1);
    assert.match(text(html), /011 276 43 66 , (lokal|локал) 115/);
  }
});

test('every link of the source is on both pages, in order; outside links open in the same tab with rel=noopener', () => {
  for (const { lang, html } of all) {
    const want = SOURCE_LINKS.map((u) => (u === '{MAP}' ? `/?new=lost&amp;lang=${lang}` : u));
    // The tel: and the app links are not outside links.
    assert.deepEqual(hrefs(html).filter((h) => h !== 'tel:+381112764366' && !['/?lang=' + lang, LEGAL.privacy[lang]].includes(h) && !h.startsWith('/vodici/')), want, lang);
    for (const m of body(html).matchAll(/<a href="(https?:[^"]+)"([^>]*)>/g)) assert.equal(m[2], ' rel="noopener"', m[1]);
    assert.doesNotMatch(html, /target=/);
  }
  const lat = page(guide, 'sr-Latn');
  assert.ok(lat.includes('<a href="/?new=lost&amp;lang=sr-Latn">ovde na mapi</a>'));
  assert.ok(!/lang=sr-Latn/.test(body(page(guide, 'sr-Cyrl')).replace(/hreflang="sr-Latn"/g, '').replace(/lang="sr-Latn"/g, '')));
});

test('the latin text keeps the approved wording (spot checks of first, middle and last sentences)', () => {
  const t = text(page(guide, 'sr-Latn'));
  for (const s of [
    'Krenite u potragu odmah i počnite od kuće, dvorišta i najbližih komšija, jer se uplašen ljubimac često sakrije blizu.',
    'tri četvrtine pronađenih bile su na manje od 500 metara od mesta gde su nestale',
    'radnim danima od 7.30 do 15.30',
    '„Ne jurite ga i ne dozivajte ga, samo javite gde ste ga videli.“',
    'Srpska nova godina, u noći između 13. i 14. januara',
    'Ovaj tekst ne zamenjuje savet veterinara. Poslednja izmena: 1. januar 2027.',
    'Veterina Beograd: prijava nestanka',
  ]) assert.ok(t.includes(s), s);
});

test('Cyrillic page is the Latin text in Cyrillic: no Latin words left except the foreign names and the switch', () => {
  const t = text(page(guide, 'sr-Cyrl'));
  const left = t.replaceAll('Cats Protection', '').replaceAll('Humane World for Animals', '').replaceAll('Battersea', '').replace(/Latinica/g, '');
  assert.ok(!/[A-Za-zČĆŠŽĐčćšžđ]/.test(left), `Latin letters left: ${left.match(/\S*[A-Za-zČĆŠŽđčćšž]\S*/)?.[0]}`);
  for (const w of ['Хуанг', 'Кет Олбрехт', 'љубимац', 'њихов', 'хиљаду', 'стручњакиња', 'храмље', '„Траже их власници“', 'Ћирилица']) assert.ok(t.includes(w), w);
  assert.equal(toCyrillic('Njiva, ljubimac, džep, Huang'), 'Њива, љубимац, џеп, Хуанг');
  assert.ok(t.includes('Cats Protection') && t.includes('Humane World for Animals') && t.includes('Battersea'));
});

test('header with brand link and script switch, footer with back to the map and privacy, in the right script', () => {
  const lat = page(guide, 'sr-Latn');
  const cyr = page(guide, 'sr-Cyrl');
  assert.ok(lat.includes('<a class="gd-brand" href="/?lang=sr-Latn">Gde je Mačker</a>'));
  assert.ok(cyr.includes('<a class="gd-brand" href="/?lang=sr-Cyrl">Где је Мачкер</a>'));
  for (const html of [lat, cyr]) {
    assert.ok(html.includes(`<a href="${guide.paths['sr-Latn']}" lang="sr-Latn" hreflang="sr-Latn"`));
    assert.ok(html.includes(`<a href="${guide.paths['sr-Cyrl']}" lang="sr-Cyrl" hreflang="sr-Cyrl"`));
  }
  assert.match(lat, /<footer class="gd-foot">\n<a href="\/\?lang=sr-Latn">Nazad na mapu<\/a>\n<a href="\/privatnost\/">Privatnost<\/a>/);
  assert.match(cyr, /<footer class="gd-foot">\n<a href="\/\?lang=sr-Cyrl">Назад на мапу<\/a>\n<a href="\/privatnost\/cirilica\/">Приватност<\/a>/);
  for (const html of [lat, cyr]) for (const m of html.matchAll(/href="(\/[^"?]*)"/g)) {
    assert.ok(existsSync(p(`..${m[1]}${m[1].endsWith('/') ? 'index.html' : ''}`)), m[1]);
  }
});

test('the app footer links to the guide in every language; the config and the dictionaries agree', () => {
  const html = read('../index.html');
  assert.match(html, /<a href="\/vodici\/ljubimac-pobegao-od-vatrometa\/" data-legal="guide_fireworks" data-i18n="legal\.guide_fireworks">Pobegao od vatrometa: šta da radite<\/a>/);
  assert.deepEqual(LEGAL.guide_fireworks, { ...guide.paths, en: guide.paths['sr-Latn'] });
  const want = { 'sr-Latn': 'Pobegao od vatrometa: šta da radite', 'sr-Cyrl': 'Побегао од ватромета: шта да радите', en: 'Pet ran away from fireworks (in Serbian)' };
  for (const [l, s] of Object.entries(want)) assert.equal(JSON.parse(read(`../i18n/${l}.json`))['legal.guide_fireworks'], s, l);
  assert.equal(toCyrillic(want['sr-Latn']), want['sr-Cyrl']);
});

test('the Belgrade page links to the guide in both scripts (server template)', () => {
  const go = read('../../server/internal/posts/city.go');
  assert.match(go, /guide := "\/vodici\/ljubimac-pobegao-od-vatrometa\/"/);
  assert.match(go, /<a href="\{\{\.GuideURL\}\}">\{\{\.Guide\}\}<\/a>/);
  assert.match(go, /Guide: tr\("Pobegao od vatrometa: šta da radite"\)/);
});

test('no caddy rewrite or service-worker fetch handler gets in the way of the static pages', () => {
  assert.doesNotMatch(read('../../deploy/Caddyfile'), /try_files|rewrite\s/);
  assert.doesNotMatch(read('../sw.js'), /addEventListener\('fetch'/);
});
