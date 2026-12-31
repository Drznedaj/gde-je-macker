// Story 084: privacy and terms pages. Three languages, same facts everywhere, indexable, no inline code (CSP),
// linked from the app. The pages are generated (web/tools/gen-legal.mjs); this test also fails if they are stale.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { LEGAL, LANGS } from '../js/config.js';
import { render, allPages, toLatin, toCyrillic } from '../tools/gen-legal.mjs';
import { CONTROLLER, UPDATED, OWNER_CHECKS, SITE } from '../tools/legal-content.mjs';

const p = (rel) => fileURLToPath(new URL(rel, import.meta.url));
const read = (rel) => readFileSync(p(rel), 'utf8');
const KINDS = ['privacy', 'terms'];
const fileFor = (kind, lang) => `..${LEGAL[kind][lang]}index.html`;
const page = (kind, lang) => read(fileFor(kind, lang));
const all = KINDS.flatMap((kind) => LANGS.map((lang) => ({ kind, lang, html: page(kind, lang) })));
const stripComments = (h) => h.replace(/<!--[\s\S]*?-->/g, '');
const text = (h) => stripComments(h).replace(/<head>[\s\S]*?<\/head>/, '').replace(/<[^>]+>/g, ' ');
const count = (h, re) => (h.match(re) ?? []).length;

test('every page exists in sr-Latn, sr-Cyrl and en, and is up to date with the generator', () => {
  for (const kind of KINDS) for (const lang of LANGS) {
    assert.ok(existsSync(p(fileFor(kind, lang))), `${kind} ${lang}`);
    assert.equal(page(kind, lang), render(kind, lang), `${kind} ${lang} is stale: run node web/tools/gen-legal.mjs`);
  }
  assert.equal(Object.keys(allPages()).length, 6);
  assert.deepEqual(LEGAL.privacy, { 'sr-Latn': '/privatnost/', 'sr-Cyrl': '/privatnost/cirilica/', en: '/privacy/' });
  assert.deepEqual(LEGAL.terms, { 'sr-Latn': '/uslovi/', 'sr-Cyrl': '/uslovi/cirilica/', en: '/terms/' });
});

test('html lang, canonical, hreflang, own title and description', () => {
  const titles = new Set();
  for (const { kind, lang, html } of all) {
    assert.match(html, new RegExp(`<html lang="${lang}">`));
    assert.match(html, new RegExp(`<link rel="canonical" href="${SITE}${LEGAL[kind][lang]}">`));
    for (const l of LANGS) assert.match(html, new RegExp(`<link rel="alternate" hreflang="${l}" href="${SITE}${LEGAL[kind][l]}">`));
    assert.match(html, new RegExp(`<link rel="alternate" hreflang="x-default" href="${SITE}${LEGAL[kind]['sr-Latn']}">`));
    const title = html.match(/<title>([^<]+)<\/title>/)[1];
    const desc = html.match(/<meta name="description" content="([^"]+)"/)[1];
    assert.ok(title.length > 10 && title.includes(lang === 'sr-Cyrl' ? 'Где је Мачкер' : 'Gde je Mačker'), title);
    assert.ok(desc.length > 40 && desc.length <= 160, `${kind} ${lang} description length ${desc.length}`);
    assert.ok(!titles.has(title), `duplicate title ${title}`);
    titles.add(title);
    assert.doesNotMatch(html, /noindex/);
    assert.equal(html.match(/<h1>([^<]+)<\/h1>/)?.[1].length > 3, true);
  }
});

test('sitemap lists all six pages with the date of the last change', () => {
  const s = read('../sitemap.xml');
  for (const kind of KINDS) for (const lang of LANGS) {
    assert.ok(s.includes(`<loc>${SITE}${LEGAL[kind][lang]}</loc>`), `${kind} ${lang}`);
  }
  assert.equal(count(s, new RegExp(`<lastmod>${UPDATED}</lastmod>`, 'g')), 6);
});

test('date of last change is on every page and the same everywhere', () => {
  for (const { kind, lang, html } of all) {
    assert.equal(html.match(/<time datetime="([^"]+)">/)[1], UPDATED, `${kind} ${lang}`);
  }
  assert.match(UPDATED, /^\d{4}-\d{2}-\d{2}$/);
});

test('controller, email and address are the same in all versions', () => {
  const latin = `${CONTROLLER.name}, ${CONTROLLER.street}, ${CONTROLLER.town}`;
  for (const { kind, lang, html } of all) {
    const t = text(html).replace(/\s+/g, ' ');
    assert.ok(html.includes(`href="mailto:${CONTROLLER.email}"`), `${kind} ${lang} email link`);
    assert.ok(t.includes(CONTROLLER.email), `${kind} ${lang} email text`);
    assert.equal(count(html, /mailto:/g) > 0, true);
    // No other address in a mailto
    for (const m of html.matchAll(/mailto:([^"]+)"/g)) assert.equal(m[1], CONTROLLER.email);
    if (lang === 'sr-Cyrl') {
      const m = t.match(/Kepler 22b, ([^,]+), ([А-Яа-яЂђЈјЉљЊњЋћЏџ]+)/u);
      assert.ok(m, `${kind} cyrillic address`);
      assert.equal(`${CONTROLLER.name}, ${toLatin(m[1])}, ${toLatin(m[2])}`, latin);
    } else {
      assert.ok(t.includes(latin), `${kind} ${lang} address`);
    }
  }
  assert.equal(CONTROLLER.email, 'info@gdejemacker.rs');
  assert.equal(latin, 'Kepler 22b, Branka Radičevića 57, Lazarevac');
});

test('the three versions of a page have the same structure and the same owner markers', () => {
  for (const kind of KINDS) {
    const [a, b, c] = LANGS.map((l) => page(kind, l));
    for (const re of [/<h2>/g, /<li>/g, /<p>/g, /<section /g, /OWNER-CHECK /g, /class="lg-todo"/g, /<a href="mailto:/g, /<a href="https:\/\/www\.poverenik\.rs\/"/g]) {
      assert.equal(count(b, re), count(a, re), `${kind} sr-Cyrl ${re}`);
      assert.equal(count(c, re), count(a, re), `${kind} en ${re}`);
    }
    const ids = (h) => [...h.matchAll(/OWNER-CHECK (\w+):/g)].map((m) => m[1]).join(',');
    assert.equal(ids(b), ids(a));
    assert.equal(ids(c), ids(a));
  }
});

test('Cyrillic pages are the Latin text in Cyrillic (no Latin words left except names we keep)', () => {
  for (const kind of KINDS) {
    const t = text(page(kind, 'sr-Cyrl')).replace(/\s+/g, ' ');
    const left = t
      .replaceAll(CONTROLLER.email, '').replaceAll('Kepler 22b', '').replaceAll('poverenik.rs', '').replaceAll('metoda.rs', '')
      .replace(/Anthropic|Hetzner|HMAC|Do Not Track|Global Privacy Control|localStorage|sessionStorage|IndexedDB/g, '')
      .replace(/Latinica|English/g, '');
    assert.ok(!/[A-Za-zČĆŠŽĐčćšžđ]/.test(left), `Latin letters left in the Cyrillic ${kind} page: ${left.match(/\S*[A-Za-zČĆŠŽđčćšž]\S*/)?.[0]}`);
  }
  assert.equal(toCyrillic('Njiva, ljubimac, džep, Džon, Đorđe'), 'Њива, љубимац, џеп, Џон, Ђорђе');
});

test('no inline script or style, nothing from other hosts (CSP)', () => {
  for (const { kind, lang, html } of all) {
    const w = `${kind} ${lang}`;
    assert.doesNotMatch(html, /<script/i, w);
    assert.doesNotMatch(html, /<style/i, w);
    assert.doesNotMatch(html, /\sstyle\s*=/i, w);
    assert.doesNotMatch(html, /\son[a-z]+\s*=/i, w);
    assert.doesNotMatch(html, /javascript:/i, w);
    assert.deepEqual([...html.matchAll(/<link rel="stylesheet" href="([^"]+)"/g)].map((m) => m[1]), ['/css/tokens.css', '/css/legal.css'], w);
    for (const m of html.matchAll(/(?:src|href)="(https?:\/\/[^"]+)"/g)) {
      // Only outbound anchors (the Commissioner), canonical and alternate links of our own site
      assert.ok(m[1].startsWith(SITE) || m[1] === 'https://www.poverenik.rs/' || m[1] === 'https://www.anthropic.com/legal/data-processing-addendum',`${w}: ${m[1]}`);
    }
    assert.match(html, /<meta name="viewport" content="width=device-width, initial-scale=1">/);
  }
  const css = read('../css/legal.css');
  assert.match(css, /var\(--bg\)/);
  assert.match(css, /@media print/);
  assert.match(read('../css/tokens.css'), /prefers-color-scheme:dark/);
  assert.doesNotMatch(css, /@import|url\(http/);
});

test('OWNER-CHECK markers are HTML comments only, never visible text, and every marker is declared', () => {
  for (const { kind, lang, html } of all) {
    assert.doesNotMatch(text(html), /OWNER-CHECK/, `${kind} ${lang}`);
    for (const m of html.matchAll(/<!-- OWNER-CHECK (\w+): ([^]*?) -->/g)) {
      assert.ok(OWNER_CHECKS[m[1]], `${kind} ${lang} unknown id ${m[1]}`);
      assert.ok(!m[2].includes('--'));
    }
    assert.equal(count(html, /<!--/g), count(html, /<!-- OWNER-CHECK /g));
  }
  const used = new Set(all.flatMap(({ html }) => [...html.matchAll(/OWNER-CHECK (\w+):/g)].map((m) => m[1])));
  for (const id of Object.keys(OWNER_CHECKS)) assert.ok(used.has(id), `declared but never used: ${id}`);
});

test('every page links to the other page, the other languages and the app; links resolve to files', () => {
  for (const { kind, lang, html } of all) {
    const other = kind === 'privacy' ? 'terms' : 'privacy';
    assert.ok(html.includes(`href="${LEGAL[other][lang]}"`), `${kind} ${lang} -> ${other}`);
    for (const l of LANGS) assert.ok(html.includes(`<a href="${LEGAL[kind][l]}" lang="${l}" hreflang="${l}"`), `${kind} ${lang} -> ${l}`);
    assert.ok(html.includes(`href="/?lang=${lang}"`));
    for (const m of html.matchAll(/href="(\/[^"?]*)"/g)) {
      const rel = `..${m[1]}${m[1].endsWith('/') ? 'index.html' : ''}`;
      assert.ok(existsSync(p(rel)), `${kind} ${lang}: ${m[1]} does not exist`);
    }
  }
});

test('facts on the page match the code constants they describe', () => {
  const postsStore = read('../../server/internal/posts/store.go');
  assert.match(postsStore, /RetentionPeriod = 14 \* 24 \* time\.Hour/); // "14 days after it ends"
  assert.match(postsStore, /DefaultLifetime = 30 \* 24 \* time\.Hour/); // "a post lasts 30 days"
  assert.match(postsStore, /func round3\(f float64\) float64 \{\n\tr := math\.Floor\(math\.Abs\(f\)\*1000\+0\.5\) \/ 1000/); // "about 100 m" (3 decimals)
  assert.match(read('../../server/internal/push/subscriptions.go'), /SubscriptionMaxAge = 60 \* 24 \* time\.Hour/); // "60 days"
  assert.match(read('../../server/internal/posts/handler.go'), /OrphanPhotoAge = time\.Hour/); // "about 1 hour"
  assert.match(read('../../deploy/backup.sh'), /Keeps 14 daily and 8 weekly/); // "14 daily and 8 weekly copies"
  assert.match(read('../js/config.js'), /cellPrecision: 6/); // "about 0.6 x 0.9 km"
  for (const { lang, html } of all.filter((x) => x.kind === 'privacy')) {
    const t = text(html);
    for (const n of ['30', '14', '60', '100', '500', '15']) assert.ok(t.includes(n), `${lang} mentions ${n}`);
  }
});

test('the app links to the pages: footer, post form, alerts dialog, private message box', () => {
  const html = read('../index.html');
  // Footer
  const foot = html.match(/<nav class="legal-links"[^>]*>([\s\S]*?)<\/nav>/)[1];
  assert.match(foot, /href="\/privatnost\/" target="_blank" rel="noopener" data-legal="privacy"/);
  assert.match(foot, /href="\/uslovi\/" target="_blank" rel="noopener" data-legal="terms"/);
  // Post form: inside the last step, opens in a new tab so typed text is not lost
  const step3 = html.match(/<section id="wz-3"[\s\S]*?<\/section>/)[0];
  assert.match(step3, /class="legal-note"/);
  assert.match(step3, /<a href="\/uslovi\/" target="_blank" rel="noopener" data-legal="terms"/);
  assert.match(step3, /<a href="\/privatnost\/" target="_blank" rel="noopener" data-legal="privacy"/);
  assert.ok(html.indexOf('legal-note') < html.indexOf('id="pf-submit"'));
  // Alerts dialog and message box
  const alerts = read('../js/alerts.js');
  assert.match(alerts, /legalLink\('privacy'\)/);
  assert.ok((alerts.match(/legalNote\(\)/g) ?? []).length >= 2); // main view and spot view
  assert.match(read('../js/messages.js'), /t\('legal\.msg_lead'\), ' ', legalLink\('privacy'\)/);
  // The helper opens a new tab and follows the language
  const i18n = read('../js/i18n.js');
  assert.match(i18n, /a\.target = '_blank';\s*a\.rel = 'noopener';/);
  assert.match(i18n, /a\[data-legal\]/);
});

test('i18n keys for the links exist in all three dictionaries and the static HTML matches sr-Latn', () => {
  const keys = ['legal.privacy', 'legal.terms', 'legal.nav', 'legal.post_accept', 'legal.post_terms_link', 'legal.post_privacy_lead', 'legal.alerts_lead', 'legal.msg_lead'];
  for (const l of LANGS) {
    const d = JSON.parse(read(`../i18n/${l}.json`));
    for (const k of keys) assert.ok(d[k] && d[k].length > 3, `${l} ${k}`);
  }
  const html = read('../index.html');
  const sr = JSON.parse(read('../i18n/sr-Latn.json'));
  for (const k of ['legal.privacy', 'legal.terms', 'legal.post_accept', 'legal.post_terms_link', 'legal.post_privacy_lead']) assert.ok(html.includes(`data-i18n="${k}">${sr[k]}<`), k);
  assert.ok(html.includes(`data-i18n-label="legal.nav"`));
  assert.ok(html.includes(`aria-label="${sr['legal.nav']}"`));
});

test('nothing routes or caches over the pages: no rewrite to index.html, no fetch handler in the service worker', () => {
  const caddy = read('../../deploy/Caddyfile');
  assert.doesNotMatch(caddy, /try_files|rewrite\s/);
  assert.doesNotMatch(read('../sw.js'), /addEventListener\('fetch'/);
  const router = read('../js/router.js');
  assert.match(router, /const POST = \/\^#\\\/p\\\/\(/); // the app routes with the hash only, so real paths are left alone
  assert.doesNotMatch(router, /location\.pathname\s*(===|==|\.startsWith|\.match)/);
});

test('no visible placeholder is left in any language, and the old "rounding is no protection" claims are gone', () => {
  for (const kind of KINDS) for (const lang of LANGS) {
    const t = text(page(kind, lang));
    assert.doesNotMatch(t, /\[(Dopuniti|Допунити|To be completed|TODO)/i, `${kind} ${lang} placeholder`);
    assert.doesNotMatch(page(kind, lang), /lg-todo/, `${kind} ${lang} lg-todo`);
    assert.doesNotMatch(t, /nije zaštita|није заштита|izračuna tačno|not a protection|work out the exact/i, `${kind} ${lang} old claim`);
  }
});

test('backup wording matches the production settings written in deploy/host-setup.md', () => {
  const setup = read('../../deploy/host-setup.md');
  assert.match(setup, /exactly 56 days/);
  assert.match(setup, /noncurrent[^.]*1 day/);
  assert.match(text(page('privacy', 'sr-Latn')), /najkasnije za oko 9 nedelja/);
  assert.match(text(page('privacy', 'en')), /at most about 9 weeks/);
});
