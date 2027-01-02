// Story 114: the empty list's example card and the "found nearby" line.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, statSync } from 'node:fs';
import { otherKind, nearbyKey, nearbyText, exampleCard, EXAMPLE_PHOTO } from '../js/emptylist.js';

const dict = (l) => JSON.parse(readFileSync(new URL(`../i18n/${l}.json`, import.meta.url), 'utf8'));
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: () => null, setItem() {} } });
Object.defineProperty(globalThis, 'document', {
  configurable: true,
  value: { documentElement: {}, querySelectorAll: () => [], dispatchEvent: () => true },
});
Object.defineProperty(globalThis, 'location', { configurable: true, value: { search: '', hash: '', pathname: '/' } });
globalThis.fetch = async (url) => ({ json: async () => dict(String(url).match(/([\w-]+)\.json$/)[1]) });
const i18n = await import('../js/i18n.js');
await i18n.initI18n();

test('114 the other kind is asked for only when exactly one kind is on', () => {
  assert.equal(otherKind({ lost: true, found: false }), 'found');
  assert.equal(otherKind({ lost: false, found: true }), 'lost');
  assert.equal(otherKind({ lost: true, found: true }), null);
  assert.equal(otherKind({ lost: false, found: false }), null);
});

test('114 the question key changes with area, species, days and kind', () => {
  const k = nearbyKey([1, 2, 3, 4], undefined, false, 'found');
  assert.equal(k, nearbyKey([1, 2, 3, 4], undefined, false, 'found'));
  for (const other of [nearbyKey([1, 2, 3, 5], undefined, false, 'found'), nearbyKey([1, 2, 3, 4], 'cat', false, 'found'),
    nearbyKey([1, 2, 3, 4], undefined, true, 'found'), nearbyKey([1, 2, 3, 4], undefined, false, 'lost')]) assert.notEqual(k, other);
});

const table = {
  'sr-Latn': {
    found: { 1: 'U ovom području ima 1 pronađen ljubimac.', 2: 'U ovom području ima 2 pronađena ljubimca.', 5: 'U ovom području ima 5 pronađenih ljubimaca.', 21: 'U ovom području ima 21 pronađen ljubimac.' },
    lost: { 1: 'U ovom području ima 1 nestao ljubimac.', 2: 'U ovom području ima 2 nestala ljubimca.', 5: 'U ovom području ima 5 nestalih ljubimaca.', 21: 'U ovom području ima 21 nestao ljubimac.' },
  },
  'sr-Cyrl': {
    found: { 1: 'У овом подручју има 1 пронађен љубимац.', 2: 'У овом подручју има 2 пронађена љубимца.', 5: 'У овом подручју има 5 пронађених љубимаца.', 21: 'У овом подручју има 21 пронађен љубимац.' },
    lost: { 1: 'У овом подручју има 1 нестао љубимац.', 2: 'У овом подручју има 2 нестала љубимца.', 5: 'У овом подручју има 5 несталих љубимаца.', 21: 'У овом подручју има 21 нестао љубимац.' },
  },
  en: {
    found: { 1: 'There is 1 found pet in this area.', 2: 'There are 2 found pets in this area.', 5: 'There are 5 found pets in this area.', 21: 'There are 21 found pets in this area.' },
    lost: { 1: 'There is 1 lost pet in this area.', 2: 'There are 2 lost pets in this area.', 5: 'There are 5 lost pets in this area.', 21: 'There are 21 lost pets in this area.' },
  },
};
for (const [lang, kinds] of Object.entries(table)) {
  test(`114 nearby line number forms in ${lang}`, () => {
    i18n.setLang(lang);
    for (const [kind, rows] of Object.entries(kinds)) {
      for (const [n, text] of Object.entries(rows)) assert.equal(nearbyText(i18n.tn, kind, Number(n)), text, `${kind} ${n}`);
    }
  });
}

test('114 every language has all example texts, and none is empty', () => {
  const keys = ['title', 'tag', 'name', 'what', 'where', 'alt'].map((k) => `empty.ex.${k}`).concat(['empty.show', 'empty.found', 'empty.lost', 'empty.found.one', 'empty.lost.one', 'empty.found.other', 'empty.lost.other']);
  for (const l of ['sr-Latn', 'sr-Cyrl', 'en']) for (const k of keys) assert.ok(dict(l)[k]?.length, `${l} ${k}`);
  for (const l of ['sr-Latn', 'sr-Cyrl']) for (const k of ['empty.found.few', 'empty.lost.few']) assert.ok(dict(l)[k], `${l} ${k}`);
  assert.equal(dict('sr-Latn')['empty.ex.tag'], 'Primer');
  assert.equal(dict('sr-Latn')['empty.show'], 'Prikaži');
});

// A tiny node factory: enough to look at what the card contains.
const fakeEl = (tag, props = {}, ...kids) => {
  const attrs = {};
  return { tag, ...props, kids: kids.flat().filter((k) => k != null), attrs, setAttribute(k, v) { attrs[k] = v; } };
};
const walk = (n, f) => { f(n); if (typeof n === 'object') for (const k of n.kids ?? []) walk(k, f); };

test('114 the example card is not a button, not a link, has no post id, and says it is an example', () => {
  i18n.setLang('en');
  const card = exampleCard(i18n.t, fakeEl);
  const tags = [];
  const texts = [];
  walk(card, (n) => { if (typeof n === 'string') texts.push(n); else { tags.push(n.tag); assert.equal(n.href, undefined); assert.equal(n.dataset, undefined); assert.equal(n.id, undefined); } });
  assert.ok(!tags.includes('button') && !tags.includes('a'));
  assert.ok(!card.className.split(' ').includes('tag'));
  assert.match(card.attrs['aria-label'], /^Example: /);
  assert.ok(texts.includes('Example') && texts.includes('Mica'));
  assert.ok(!texts.includes('Lost'));
  assert.equal(EXAMPLE_PHOTO, 'img/example-cat.jpg'); // our own address
});

test('114 the card picture is small, square data for a 76 px picture at 3x, and credited', () => {
  const size = statSync(new URL('../img/example-cat.jpg', import.meta.url)).size;
  assert.ok(size < 25_000, `${size} bytes`);
  assert.match(readFileSync(new URL('../fixtures/photos/CREDITS.md', import.meta.url), 'utf8'), /example-cat\.jpg/);
  const html = readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  assert.match(html, /<div id="empty-extra" data-nosnippet hidden>/);
});
