// Unit tests for the pure web helpers. Run: node web/tools/run-tests.mjs (or make test-web).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// The browser modules read these globals at import time; minimal stand-ins are enough for the pure helpers.
const stub = (k, v) => Object.defineProperty(globalThis, k, { value: v, configurable: true, writable: true });
stub('location', { search: '', hash: '', origin: 'http://localhost', pathname: '/' });
stub('localStorage', { getItem: () => null, setItem() {}, removeItem() {} });

const read = (p) => JSON.parse(readFileSync(new URL(p, import.meta.url), 'utf8'));
const { geohash, nearestCity, areaName } =await import('../js/location.js');
const { inSerbia } = await import('../js/postform.js');
const cities = read('../data/cities.json');

// Reference vectors, precision 6. Sources:
// - Wikipedia "Geohash": (57.64911, 10.40744) -> u4pruydqqvj; (42.6, -5.6) -> ezs42 (geohash.org: ezs42e44yx96).
// - node-geohash README: (37.8324, 112.5584) -> ww8p1r4t8.
// - Edge cells follow from the spec (corners of the world grid, and the equator/prime meridian origin).
// - Beograd, Novi Sad and Nis (centres from web/data/cities.json) were cross-checked with the independent
//   pygeohash 3.x library (PyPI), whose output matches all the published vectors above.
const VECTORS = [
  ['Beograd', 44.8, 20.47, 'srywcg'],
  ['Novi Sad', 45.25, 19.84, 'u2n17m'],
  ['Nis', 43.32, 21.9, 'srxw6q'],
  ['Wikipedia Denmark', 57.64911, 10.40744, 'u4pruy'],
  ['Wikipedia Spain', 42.6, -5.6, 'ezs42e'],
  ['node-geohash China', 37.8324, 112.5584, 'ww8p1r'],
  ['edge south-west corner', -90, -180, '000000'],
  ['edge north-east corner', 90, 180, 'zzzzzz'],
  ['edge origin', 0, 0, 's00000'],
  ['edge antimeridian', 0, -180, '800000'],
];
for (const [name, lat, lon, want] of VECTORS) {
  test(`geohash p6 ${name}`, () => assert.equal(geohash(lat, lon, 6), want));
}
test('geohash defaults to precision 6', () => assert.equal(geohash(44.8, 20.47).length, 6));

test('Serbia bounds check', () => {
  for (const c of cities) assert.ok(inSerbia(c), `${c.id} must be inside`);
  assert.ok(!inSerbia({ lat: 47.5, lon: 19.04 }), 'Budapest');
  assert.ok(!inSerbia({ lat: 41.9, lon: 12.5 }), 'Rome');
  assert.ok(!inSerbia({ lat: 44.8, lon: 17.0 }), 'west of the box');
  assert.ok(!inSerbia({ lat: 0, lon: 0 }), 'null island');
});

test('nearest city from cities.json', () => {
  assert.ok(cities.length >= 3);
  assert.equal(nearestCity({ lat: 44.82, lon: 20.46 }, cities).id, 'beograd');
  assert.equal(nearestCity({ lat: 45.26, lon: 19.83 }, cities).id, 'novi-sad');
  assert.equal(nearestCity({ lat: 43.3, lon: 21.89 }, cities).id, 'nis');
  for (const c of cities) assert.equal(nearestCity(c, cities).id, c.id);
  assert.equal(nearestCity({ lat: 44, lon: 20 }, []), null);
});

test('i18n files have the same keys', () => {
  const langs = ['sr-Latn', 'sr-Cyrl', 'en'];
  const keys = Object.fromEntries(langs.map((l) => [l, Object.keys(read(`../i18n/${l}.json`)).sort()]));
  for (const l of langs.slice(1)) {
    const a = new Set(keys['sr-Latn']);
    const b = new Set(keys[l]);
    assert.deepEqual([...a].filter((k) => !b.has(k)), [], `missing in ${l}`);
    assert.deepEqual([...b].filter((k) => !a.has(k)), [], `extra in ${l}`);
  }
});

test('areaName: always a known city, neighbourhood only when real and close', () => {
  const kmil = { lat: 44.8125, lon: 20.4612 }; // Kralja Milana / Kneza Milosa
  const london = { name: 'London', lat: 44.8126, lon: 20.4613, kind: 'locality', kind_detail: 'locality' };
  const vracar = { name: 'Vračar', lat: 44.805, lon: 20.466, kind: 'neighbourhood', kind_detail: 'suburb' };
  assert.equal(areaName(kmil, cities, [london], 'sr-Latn'), 'Beograd');
  assert.equal(areaName(kmil, cities, [], 'sr-Latn'), 'Beograd');
  assert.equal(areaName(kmil, cities, [london, vracar], 'sr-Latn'), 'Vračar, Beograd');
  assert.equal(areaName(kmil, cities, [{ ...vracar, lat: 44.9 }], 'en'), 'Beograd');
  assert.equal(areaName(kmil, cities, [], 'sr-Cyrl'), 'Београд');
  assert.equal(areaName({ lat: 45.2551, lon: 19.8452 }, cities, [], 'en'), 'Novi Sad');
  assert.equal(areaName({ lat: 43.3209, lon: 21.8958 }, cities, [], 'en'), 'Niš');
  assert.equal(areaName({ lat: 44.0, lon: 22.9 }, [cities[0]], [], 'en'), '');
});
