// Story 070: label helper on the small maps, and the Statistika polish.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { attachLabels, attachSmallLabels } from '../js/basemap.js';
import { fmtDate, totalsParts, dateListParts, cityName } from '../admin/stats-logic.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const spec = JSON.parse(read('../assets/style/light.json'));

function fakeMap() {
  const on = new Map();
  const onceH = new Map();
  return {
    on: (n, f) => { on.set(n, [...(on.get(n) || []), f]); },
    off: (n, f) => { on.set(n, (on.get(n) || []).filter((x) => x !== f)); },
    once: (n, f) => { onceH.set(n, f); },
    getLayer: () => null,
    getSource: () => null,
    setLayoutProperty() {},
    on_: on,
    fire: (n) => { onceH.get(n)?.(); },
  };
}

test('small maps get no helper before the main map has one', () => {
  assert.equal(attachSmallLabels(fakeMap(), () => 'sr-Latn'), null);
});

test('small map helper is wired to the map and stops on remove', () => {
  attachLabels(fakeMap(), spec, () => 'sr-Latn'); // the main map registers the spec
  const m = fakeMap();
  const stop = attachSmallLabels(m, () => 'sr-Latn');
  assert.equal(typeof stop, 'function');
  assert.equal(m.on_.get('moveend').length, 1);
  assert.equal(m.on_.get('sourcedata').length, 1);
  m.fire('remove');
  assert.equal(m.on_.get('moveend').length, 0);
  assert.equal(m.on_.get('sourcedata').length, 0);
});

test('the three small maps call the helper', () => {
  for (const f of ['../js/postform.js', '../js/post.js', '../js/alerts.js']) assert.match(read(f), /attachSmallLabels\(/, f);
});

test('no double full stop after a date', () => {
  const text = (ps) => ps.map((x) => (typeof x === 'string' ? x : fmtDate(x.date))).join('');
  assert.ok(!text(totalsParts(5, '2026-12-01', '2026-12-30')).includes('..'));
  assert.ok(text(totalsParts(5, '2026-12-01', '2026-12-30')).endsWith('30.12.2026.'));
  assert.equal(text(dateListParts(['2026-12-01', '2026-12-02'])), '01.12.2026., 02.12.2026.');
});

test('city names come from the city list; unknown ids stay', () => {
  const list = JSON.parse(read('../data/cities.json'));
  assert.equal(cityName('nis', list), 'Niš');
  assert.equal(cityName('nowhere', list), 'nowhere');
  assert.equal(cityName('nis', []), 'nis');
});

test('alert_off is tracked only after alerts were switched off', () => {
  const src = read('../js/alerts.js');
  const body = src.slice(src.indexOf('async function turnOff'));
  assert.ok(body.indexOf("track('alert_off')") > body.indexOf('await releaseBrowserSub()'));
  assert.equal(src.match(/track\('alert_off'\)/g).length, 1);
});
