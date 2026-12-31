// Story 072 fix round 1: area shape, focus, text, disabled look.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { geohash, cellFeature, drawCellArea } from '../js/location.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const alertsSrc = read('../js/alerts.js');

function fakeMap({ ready }) {
  const m = {
    ready, sources: {}, layers: [], h: {},
    on(ev, fn) { (m.h[ev] ??= []).push(fn); },
    off(ev, fn) { m.h[ev] = (m.h[ev] ?? []).filter((f) => f !== fn); },
    isStyleLoaded: () => false, // 'load' already fired, tiles are loading
    getSource: (id) => m.sources[id],
    removeSource: (id) => { delete m.sources[id]; },
    addSource(id, def) {
      if (!m.ready) throw new Error('Style is not done loading');
      m.sources[id] = { data: def.data, setData(d) { this.data = d; } };
    },
    addLayer(l) { if (!m.ready) throw new Error('Style is not done loading'); m.layers.push(l.id); },
    fire(ev) { for (const f of [...(m.h[ev] ?? [])]) f(); },
  };
  return m;
}

test('area is drawn at once although isStyleLoaded() is false (load already fired)', () => {
  const m = fakeMap({ ready: true });
  drawCellArea(m, geohash(44.8, 20.46));
  assert.deepEqual(m.layers, ['alert-area-fill', 'alert-area-line']);
  const other = geohash(45.26, 19.83);
  drawCellArea(m, other);
  assert.deepEqual(m.sources['alert-area'].data, cellFeature(other));
});

test('area waits for a style that is not ready, and the newest cell wins', () => {
  const m = fakeMap({ ready: false });
  drawCellArea(m, geohash(44.8, 20.46));
  const newer = geohash(45.26, 19.83);
  drawCellArea(m, newer);
  assert.equal(m.layers.length, 0);
  m.ready = true;
  m.fire('styledata');
  assert.deepEqual(m.sources['alert-area'].data, cellFeature(newer));
  assert.equal(m.layers.length, 2);
});

test('drawCellArea gives up on errors that are not style-not-ready', () => {
  const m = fakeMap({ ready: true });
  m.addSource = () => { throw new Error('boom'); };
  drawCellArea(m, geohash(44.8, 20.46));
  assert.equal((m.h.styledata ?? []).length, 0);
  assert.equal((m.h.load ?? []).length, 0);
});

test('confirmSpot failure shows in the spot view without a full repaint; locate ignores a closed dialog', () => {
  const fn = alertsSrc.slice(alertsSrc.indexOf('async function confirmSpot'), alertsSrc.indexOf('async function turnOff'));
  assert.match(fn, /spotMsg = status/);
  assert.doesNotMatch(fn.split('try {')[0], /paint\(\)/);
  assert.match(fn, /if \(view === 'spot'\) paintSpotUi\(\)/);
  assert.match(alertsSrc, /spotUi !== ui \|\| !dlg\.open/);
});

test('alerts.js no longer waits for load, and moves focus on view switches', () => {
  assert.doesNotMatch(alertsSrc, /once\('load'/);
  assert.match(alertsSrc, /function focusTitle\(\)/);
  assert.match(alertsSrc, /paint\(true\)/);
});

test('spot_set text says the circle and what is around it', () => {
  assert.equal(JSON.parse(read('../i18n/sr-Latn.json'))['alerts.spot_set'], 'Pin je postavljen. Krug pokazuje oko {km} km: stižu obaveštenja iz kruga i malo izvan njega.');
  assert.match(JSON.parse(read('../i18n/sr-Cyrl.json'))['alerts.spot_set'], /круга/);
  assert.match(JSON.parse(read('../i18n/en.json'))['alerts.spot_set'], /a little beyond/);
});

test('disabled primary buttons look inactive', () => {
  assert.match(read('../css/style.css'), /\.primary:disabled/);
});
