// Story 094 (ADR 0014): alert places with a chosen radius. Pure helpers, the mock API rule and the privacy of the pin.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { circleFeature, circlesBounds, RADII, geohash, cellCenter } from '../js/location.js';
import {
  normalizeState, needsPinCheck, placeCenter, toAreas, toMirror, withPlace, withoutPlace, circlesCollection, MAX_PLACES,
} from '../js/alertplaces.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const alertsSrc = read('../js/alerts.js');
const R = 6371008.8;
const hav = (a, b) => {
  const rad = (x) => (x * Math.PI) / 180;
  const h = Math.sin(rad(b.lat - a.lat) / 2) ** 2 + Math.cos(rad(a.lat)) * Math.cos(rad(b.lat)) * Math.sin(rad(b.lon - a.lon) / 2) ** 2;
  return 2 * R * Math.asin(Math.sqrt(h));
};

test('circle: centred on the pin, every corner at the radius in metres (Serbia latitudes)', () => {
  for (const [lat, lon] of [[44.8125, 20.4612], [46.1, 19.66], [42.3, 22.0]]) {
    for (const r of RADII) {
      const ring = circleFeature(lat, lon, r).geometry.coordinates[0];
      assert.deepEqual(ring[0], ring.at(-1));
      let sLat = 0; let sLon = 0;
      for (const [x, y] of ring.slice(0, -1)) {
        assert.ok(Math.abs(hav({ lat, lon }, { lat: y, lon: x }) - r) < r * 0.001, `${lat} ${r}`);
        sLat += y; sLon += x;
      }
      const n = ring.length - 1;
      assert.ok(Math.abs(sLat / n - lat) < 1e-4 && Math.abs(sLon / n - lon) < 1e-4); // the middle of the corners is the pin
    }
  }
});

test('circlesBounds contains every circle', () => {
  const list = [{ lat: 44.8, lon: 20.4, radius_m: 2000 }, { lat: 45.2, lon: 19.8, radius_m: 10000 }];
  const [[w, s], [e, n]] = circlesBounds(list);
  for (const c of list) for (const [x, y] of circleFeature(c.lat, c.lon, c.radius_m).geometry.coordinates[0]) {
    assert.ok(x >= w - 1e-6 && x <= e + 1e-6 && y >= s - 1e-6 && y <= n + 1e-6);
  }
});

test('old state {cell} becomes one 2 km place without a pin, centred on the old cell', () => {
  const cell = geohash(44.8, 20.46);
  const s = normalizeState({ cell, species: 'cat', lang: 'en', at: 5 });
  assert.equal(s.places.length, 1);
  assert.equal(s.places[0].radius_m, 2000);
  assert.equal(needsPinCheck(s.places[0]), true);
  assert.deepEqual(placeCenter(s.places[0]), cellCenter(cell));
  assert.equal(s.species, 'cat');
  assert.equal(normalizeState(null), null);
  assert.equal(normalizeState({ places: [{ cell: 'bad' }] }), null);
});

test('bad radius falls back to 2 km, more than five places are cut, a pin removes the pin check', () => {
  const cell = geohash(44.8, 20.46);
  const s = normalizeState({ places: Array.from({ length: 7 }, () => ({ cell, radius_m: 777, lat: 44.8, lon: 20.46 })) });
  assert.equal(s.places.length, MAX_PLACES);
  assert.ok(s.places.every((p) => p.radius_m === 2000 && !needsPinCheck(p)));
});

test('only cell and radius are sent or mirrored: no pin, no label', () => {
  const cell = geohash(44.8, 20.46);
  const s = normalizeState({ places: [{ id: 'a', cell, radius_m: 5000, lat: 44.80012, lon: 20.46012, label: 'home' }], species: 'dog', lang: 'sr-Latn' });
  assert.deepEqual(toAreas(s.places), [{ cell, radius_m: 5000 }]);
  const m = toMirror(s, 'KEY');
  assert.deepEqual(m, { areas: [{ cell, radius_m: 5000 }], species: 'dog', lang: 'sr-Latn', key: 'KEY' });
  assert.doesNotMatch(JSON.stringify([toAreas(s.places), m]), /lat|lon|label|home|44\.8/);
});

test('add, change and remove places; the sixth is refused; a chosen label is kept', () => {
  const cell = geohash(44.8, 20.46);
  let ps = [];
  const names = ['home', 'work', 'other'];
  for (let i = 0; i < MAX_PLACES; i++) ps = withPlace(ps, { cell, radius_m: 2000, label: names[i] });
  assert.deepEqual(ps.slice(0, 3).map((p) => p.label), ['home', 'work', 'other']);
  assert.equal(withPlace(ps, { cell, radius_m: 2000 }), null);
  const changed = withPlace(ps, { cell, radius_m: 10000 }, ps[1].id);
  assert.equal(changed[1].radius_m, 10000);
  assert.equal(changed[1].id, ps[1].id);
  assert.equal(withoutPlace(ps, ps[0].id).length, MAX_PLACES - 1);
  assert.equal(circlesCollection(ps).features.length, MAX_PLACES);
});

test('097 a new place starts without a name; changing a place keeps its name', () => {
  assert.doesNotMatch(alertsSrc, /nextLabel/);
  assert.match(alertsSrc, /spotLabel = place \? place\.label \?\? null : null;/);
});

test('the pin is stored only inside the places on this device: the request body is built from toAreas', () => {
  assert.match(alertsSrc, /areas: toAreas\(s\.places\)/);
  assert.doesNotMatch(alertsSrc, /cells: \[/);
  assert.doesNotMatch(alertsSrc, /console\./);
});

test('service worker re-registers with all areas and still reads an old single-cell mirror', () => {
  const sw = read('../sw.js');
  assert.match(sw, /areas, lang: s\.lang/);
  assert.match(sw, /radius_m: 2000/);
  assert.doesNotMatch(sw, /cells:/);
});

test('mock API: areas replace the places; an old cells body never overwrites several places', async () => {
  globalThis.location = { search: '?mock=1&push=1', hostname: 'localhost', hash: '', pathname: '/', origin: 'http://localhost' };
  globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
  const api = await import('../js/api.js');
  const a = geohash(44.8, 20.46);
  const b = geohash(45.26, 19.83);
  const ep = 'https://push.example/one';
  const logs = [];
  const orig = console.log;
  console.log = (...x) => logs.push(x.join(' '));
  try {
    await api.putAlertSub({ transport: 'webpush', endpoint: ep, areas: [{ cell: a, radius_m: 5000 }, { cell: b, radius_m: 10000 }] });
    await api.putAlertSub({ transport: 'webpush', endpoint: ep, cells: [a] }); // old page: changes no place
    await assert.rejects(api.putAlertSub({ transport: 'webpush', endpoint: ep, areas: [{ cell: a, radius_m: 3000 }] }));
    await assert.rejects(api.putAlertSub({ transport: 'webpush', endpoint: ep, areas: [] }));
    await assert.rejects(api.putAlertSub({ transport: 'webpush', endpoint: ep, areas: [{ cell: a, radius_m: 2000 }], cells: [a] }));
    await assert.rejects(api.putAlertSub({ transport: 'webpush', endpoint: ep, areas: Array(6).fill({ cell: a, radius_m: 2000 }) }));
  } finally { console.log = orig; }
  assert.equal(logs.length, 2);
  assert.match(logs[1], /"radius_m":10000/); // the old body kept both places
  assert.doesNotMatch(logs.join(' '), /lat|lon/);
});

test('alerts.js loads as a module (no syntax or import error)', async () => {
  globalThis.location = { search: '?mock=1&push=1', hostname: 'localhost', hash: '', pathname: '/', origin: 'http://localhost' };
  globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
  const m = await import('../js/alerts.js');
  assert.equal(typeof m.initAlerts, 'function');
});

test('dictionaries: every new key exists in all three languages and the privacy line is the agreed text', () => {
  const keys = ['spot_title_change', 'radius', 'radius_km', 'about_km', 'label', 'label_none', 'label_home', 'label_work', 'label_other', 'place_n',
    'check_pin', 'add_place', 'max_places', 'remove', 'remove_q', 'remove_yes', 'remove_last_q', 'remove_last_yes', 'remove_no'];
  const d = Object.fromEntries(['sr-Latn', 'sr-Cyrl', 'en'].map((l) => [l, JSON.parse(read(`../i18n/${l}.json`))]));
  for (const l of Object.keys(d)) for (const k of keys) assert.ok(d[l][`alerts.${k}`], `${l} ${k}`);
  assert.equal(d['sr-Latn']['alerts.privacy'], 'Pin ostaje samo na ovom uređaju. Nama se šalje samo oblast manja od kilometra i poluprečnik koji ste izabrali.');
  assert.equal(d['sr-Latn']['alerts.check_pin'], 'Proverite da li je pin na pravom mestu');
  assert.match(d['sr-Latn']['alerts.about_km'], /^oko \{km\} km$/);
});

test('privacy page: all three languages name up to five areas, the radius and the pin staying on the device', () => {
  for (const f of ['../privatnost/index.html', '../privatnost/cirilica/index.html', '../privacy/index.html']) {
    const h = read(f);
    assert.match(h, /10/, f);
    assert.doesNotMatch(h, /one area \(cell\)|jednu oblast \(ćeliju\)|једну област \(ћелију\)/, f);
  }
  assert.match(read('../privatnost/index.html'), /do pet oblasti/);
  assert.match(read('../privatnost/cirilica/index.html'), /до пет области/);
  assert.match(read('../privacy/index.html'), /up to five areas/);
});
