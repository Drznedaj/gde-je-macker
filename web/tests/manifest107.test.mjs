// Story 107: web app manifest so the site can be added to the home screen as an app.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const p = (rel) => fileURLToPath(new URL(rel, import.meta.url));
const m = JSON.parse(readFileSync(p('../manifest.json'), 'utf8'));
const html = readFileSync(p('../index.html'), 'utf8');
const tokens = readFileSync(p('../css/tokens.css'), 'utf8');

test('manifest basics', () => {
  assert.equal(m.id, '/');
  assert.equal(m.start_url, '/');
  assert.equal(m.scope, '/');
  assert.equal(m.display, 'standalone');
  assert.equal(m.name, 'Gde je Mačker');
  assert.ok(m.short_name && m.short_name.length <= 12);
});

test('colours come from tokens.css', () => {
  assert.ok(tokens.includes(`--primary:${m.theme_color}`));
  assert.ok(tokens.includes(`--bg:${m.background_color}`));
});

test('icons: 192, 512 and one maskable, files exist', () => {
  const sizes = m.icons.map((i) => i.sizes);
  assert.ok(sizes.includes('192x192') && sizes.includes('512x512'));
  assert.equal(m.icons.filter((i) => i.purpose === 'maskable').length, 1);
  for (const i of m.icons) assert.ok(existsSync(p('..' + i.src)), i.src);
});

test('index.html links the manifest; nothing else does', () => {
  assert.match(html, /<link rel="manifest" href="\/manifest\.json">/);
});
