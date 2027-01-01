// Story 073: search and link preview basics (title, description, Open Graph, icons, robots, sitemap, headers).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const p = (rel) => fileURLToPath(new URL(rel, import.meta.url));
const read = (rel) => readFileSync(p(rel), 'utf8');
const html = read('../index.html');
const caddy = read('../../deploy/Caddyfile');
const dict = (l) => JSON.parse(read(`../i18n/${l}.json`));
const meta = (attr, name) => html.match(new RegExp(`<meta ${attr}="${name}" content="([^"]*)"`))?.[1];
const decode = (s) => s.replace(/&amp;/g, '&').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"');
const TITLE = 'Nestali i pronađeni psi i mačke u Srbiji | Gde je Mačker';

test('title and description', () => {
  assert.equal(html.match(/<title>([^<]*)<\/title>/)[1], TITLE);
  const d = meta('name', 'description');
  assert.ok(d && d.length <= 155, `description length ${d?.length}`);
  assert.match(d, /[Bb]esplatn/);
  assert.match(d, /bez naloga/);
});

test('config.js Latin title equals the HTML title', () => {
  assert.ok(read('../js/config.js').includes(`'sr-Latn': '${TITLE}'`));
  assert.match(read('../js/main.js'), /document\.title = BRAND\.title\[/);
});

test('canonical and html lang', () => {
  assert.match(html, /<link rel="canonical" href="https:\/\/gdejemacker\.rs\/">/);
  assert.match(html, /<html lang="sr-Latn">/);
  assert.match(read('../js/i18n.js'), /documentElement\.lang = lang === 'en' \? 'en' : lang === 'sr-Cyrl' \? 'sr-Cyrl' : 'sr-Latn'/);
});

test('Open Graph and Twitter tags use absolute https URLs', () => {
  assert.equal(meta('property', 'og:locale'), 'sr_RS');
  assert.equal(meta('property', 'og:type'), 'website');
  assert.ok(meta('property', 'og:site_name'));
  assert.equal(meta('property', 'og:image:width'), '1200');
  assert.equal(meta('property', 'og:image:height'), '630');
  assert.ok(meta('property', 'og:image:alt'));
  assert.equal(meta('name', 'twitter:card'), 'summary_large_image');
  for (const [a, n] of [['property', 'og:url'], ['property', 'og:image'], ['name', 'twitter:image']]) {
    assert.match(meta(a, n), /^https:\/\/gdejemacker\.rs\//, n);
  }
  assert.equal(meta('property', 'og:title'), TITLE);
  assert.equal(meta('name', 'twitter:title'), TITLE);
  assert.equal(meta('property', 'og:description'), meta('name', 'description'));
});

test('preview image is a 1200x630 PNG and the icons exist', () => {
  const file = p('../img/og-image.png');
  const b = readFileSync(file);
  assert.equal(b.subarray(1, 4).toString(), 'PNG');
  assert.equal(b.readUInt32BE(16), 1200);
  assert.equal(b.readUInt32BE(20), 630);
  assert.ok(existsSync(p('../img/og-image.svg')));
  const apple = readFileSync(p('../img/apple-touch-icon.png'));
  assert.equal(apple.readUInt32BE(16), 180);
  assert.equal(apple.readUInt32BE(20), 180);
  for (const m of html.matchAll(/<link rel="(?:icon|apple-touch-icon)" href="([^"]+)"/g)) {
    assert.ok(!m[1].startsWith('data:'));
    assert.ok(existsSync(p(`..${m[1].startsWith('/') ? '' : '/'}${m[1]}`)), m[1]);
  }
  assert.match(html, /<link rel="icon" href="\/favicon\.ico" sizes="32x32">/);
  assert.match(html, /<link rel="icon" href="\/favicon\.svg" type="image\/svg\+xml">/);
  assert.match(html, /<link rel="apple-touch-icon" href="img\/apple-touch-icon\.png">/);
});

test('og image URL points at a file we ship', () => {
  const path = new URL(meta('property', 'og:image')).pathname;
  assert.ok(existsSync(p(`..${path}`)));
});

test('robots.txt', () => {
  const r = read('../robots.txt');
  const lines = r.split('\n').filter((l) => !l.startsWith('#'));
  const body = lines.join('\n');
  assert.match(body, /^User-agent: \*$/m);
  assert.match(body, /^Allow: \/$/m);
  assert.match(body, /^Disallow: \/admin\/$/m);
  assert.match(body, /^Sitemap: https:\/\/gdejemacker\.rs\/sitemap\.xml$/m);
  assert.doesNotMatch(body, /Disallow:\s*\/api/);
  assert.doesNotMatch(body, /GPTBot|ClaudeBot|CCBot|Google-Extended|PerplexityBot|anthropic|ChatGPT/i);
  assert.equal((body.match(/User-agent:/g) ?? []).length, 1);
});

test('sitemap.xml has the home page, the six privacy and terms pages (story 084), the two Belgrade pages (story 075) and the two guide pages (story 076)',() => {
  const s = read('../sitemap.xml');
  assert.match(s, /^<\?xml version="1\.0" encoding="UTF-8"\?>/);
  assert.match(s, /<urlset xmlns="http:\/\/www\.sitemaps\.org\/schemas\/sitemap\/0\.9">/);
  const locs = [...s.matchAll(/<loc>([^<]*)<\/loc>/g)].map((m) => m[1]);
  assert.equal(locs[0], 'https://gdejemacker.rs/');
  assert.equal(locs.length, 11);
  assert.equal((s.match(/<url>/g) ?? []).length, 11);
  assert.equal((s.match(/<\/url>/g) ?? []).length, 11);
  assert.ok(s.trimEnd().endsWith('</urlset>'));
});

test('Caddy: X-Robots-Tag noindex on /api and /admin, CSP not weakened', () => {
  for (const head of ['handle /api/v1/photos {', 'handle /api/* {']) {
    const i = caddy.indexOf(head);
    assert.ok(i > 0, head);
    const block = caddy.slice(i, caddy.indexOf('\n\t}', i));
    assert.match(block, /header X-Robots-Tag "noindex"/, head);
  }
  const lock = caddy.slice(caddy.indexOf('(admin_lock) {'), caddy.indexOf('{$SITE_DOMAIN} {'));
  assert.match(lock, /X-Robots-Tag "noindex, nofollow"/);
  assert.match(caddy, /@adminpage path \/admin \/admin\/\*\n\thandle @adminpage \{\n\t\timport admin_lock/);
  const csp = caddy.match(/^\s*Content-Security-Policy "([^"]*)"/m)[1];
  assert.ok(!csp.includes("unsafe-inline"));
  assert.ok(!/https?:/.test(csp));
  assert.match(csp, /script-src 'self';/);
});

test('JSON-LD is a data block with the site name only', () => {
  const m = html.match(/<script type="application\/ld\+json">([^<]*)<\/script>/);
  const j = JSON.parse(m[1]);
  assert.equal(j['@type'], 'WebSite');
  assert.equal(j.url, 'https://gdejemacker.rs/');
  assert.equal(j.inLanguage, 'sr-Latn');
});

test('no-JS content: every data-i18n element has its Serbian Latin text', () => {
  const sr = dict('sr-Latn');
  let n = 0;
  for (const m of html.matchAll(/<([a-z0-9]+)\b[^>]*\bdata-i18n="([^"]+)"[^>]*>([^<]*)<\/\1>/g)) {
    n++;
    assert.ok(m[3].trim(), `empty: ${m[2]}`);
    assert.equal(decode(m[3]), sr[m[2]], m[2]);
  }
  assert.ok(n > 30);
  // The opening tags are all closed with text (nothing left empty by the regex above)
  assert.doesNotMatch(html, /data-i18n="[^"]+"[^>]*><\/[a-z0-9]+>/);
});

test('h1, intro paragraph and buttons are in the HTML', () => {
  assert.match(html, /<h1 id="brand">Gde je Mačker<\/h1>/);
  assert.match(html, /<p class="sr-only" data-i18n="intro">[^<]+<\/p>/);
  assert.match(html, /id="lang-btn" type="button" class="langbtn">SR<\/button>/);
  assert.match(read('../css/style.css'), /\.sr-only\{position:absolute/);
});

test('intro key exists in all dictionaries, key sets match', () => {
  const [a, b, c] = ['sr-Latn', 'sr-Cyrl', 'en'].map(dict);
  for (const d of [a, b, c]) assert.ok(d.intro.length > 60);
  assert.match(a.intro, /besplatn/);
  assert.match(a.intro, /bez naloga/);
  assert.match(b.intro, /бесплатн/);
  assert.deepEqual(Object.keys(b).sort(), Object.keys(a).sort());
  assert.deepEqual(Object.keys(c).sort(), Object.keys(a).sort());
});

test('service worker does not touch static SEO files', () => {
  const sw = read('../sw.js');
  assert.doesNotMatch(sw, /robots\.txt|sitemap\.xml|addEventListener\('fetch'/);
});
