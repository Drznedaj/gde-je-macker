// Story 072: the alert spot is a cell the user confirms on a map, separate from browsing.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { geohash, cellBounds, cellCenter, cellFeature, spotCell, isCityCentreCell, inSerbia } from '../js/location.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const cities = JSON.parse(read('../data/cities.json'));
const alertsSrc = read('../js/alerts.js');

test('cell bounds contain the point and the centre re-encodes to the same cell', () => {
  const pt = { lat: 44.8125, lon: 20.4612 };
  const cell = geohash(pt.lat, pt.lon);
  const b = cellBounds(cell);
  assert.ok(pt.lat >= b.south && pt.lat <= b.north && pt.lon >= b.west && pt.lon <= b.east);
  const c = cellCenter(cell);
  assert.equal(geohash(c.lat, c.lon), cell);
  assert.ok(b.north - b.south < 0.01 && b.east - b.west < 0.02); // roughly 1 x 0.6 km
});

test('cell feature is a closed polygon over the bounds', () => {
  const cell = geohash(45.2671, 19.8335);
  const ring = cellFeature(cell).geometry.coordinates[0];
  assert.equal(ring.length, 5);
  assert.deepEqual(ring[0], ring[4]);
});

test('spot cell is only the geohash string, and null outside Serbia', () => {
  const cell = spotCell({ lat: 44.8125, lon: 20.4612 });
  assert.match(cell, /^[0-9b-hjkmnp-z]{6}$/);
  assert.equal(spotCell({ lat: 48.2, lon: 16.37 }), null); // Vienna
  assert.equal(spotCell({ lat: 42.0, lon: 21.0 }), null);
  assert.equal(spotCell(null), null);
  assert.equal(inSerbia({ lat: 44.8, lon: 20.4 }), true);
});

test('city-centre cells are detected, ordinary cells are not', () => {
  const c = cities.find((x) => x.id) ?? cities[0];
  assert.equal(isCityCentreCell(geohash(c.lat, c.lon), cities), true);
  assert.equal(isCityCentreCell(geohash(c.lat + 0.05, c.lon + 0.05), cities), false);
  assert.equal(isCityCentreCell(null, cities), false);
});

test('every city has a centre cell inside Serbia', () => {
  for (const c of cities) assert.ok(spotCell(c), c.name);
});

test('browsing never registers: alerts.js no longer listens to home or city changes', () => {
  assert.doesNotMatch(alertsSrc, /onHomeChange|homeCell|openPicker|setCity|setDevice/);
});

test('registration happens only in confirmSpot, once, with the cell only', () => {
  // Three callers: confirmSpot (new or changed place), removePlace, and refresh() (re-sends the stored places, never a new one).
  assert.equal((alertsSrc.match(/await register\(/g) ?? []).length, 3);
  assert.match(alertsSrc, /await register\(s, sub\)/);
  assert.match(alertsSrc, /await register\(\{ \.\.\.s, places \}, sub\)/);
  const fn = alertsSrc.slice(alertsSrc.indexOf('async function confirmSpot'));
  assert.match(fn.slice(0, fn.indexOf('\n}\n')), /await register\(\{ places, species/);
});

test('what is sent and mirrored carries no pin: the request uses toAreas, the mirror uses toMirror', () => {
  assert.match(alertsSrc, /store\.put\(toMirror\(s, pushKey\(\)\), 'alerts'\)/);
  const body = alertsSrc.slice(alertsSrc.indexOf('async function register('), alertsSrc.indexOf('/** Silent refresh'));
  assert.match(body, /areas: toAreas\(s\.places\)/);
  assert.doesNotMatch(body, /lat|lon|spotPt/);
  for (const m of alertsSrc.matchAll(/localStorage\.(?:setItem|getItem)\(([^,)]+)/g)) assert.doesNotMatch(m[1], /spotPt|lat|lon/);
});

test('the three dictionaries share the new alert keys and drop the city text', () => {
  const d = ['en', 'sr-Latn', 'sr-Cyrl'].map((l) => JSON.parse(read(`../i18n/${l}.json`)));
  for (const k of ['spot_title', 'locate', 'change', 'spot_confirm', 'privacy', 'area_text', 'legacy', 'map_label', 'pin_label']) {
    for (const dict of d) assert.ok(dict[`alerts.${k}`], k);
  }
  for (const dict of d) assert.equal(dict['alerts.area'], undefined);
  assert.equal(d[1]['alerts.spot_title'], 'Označite mesto');
  assert.equal(d[1]['alerts.locate'], 'Moja lokacija');
  assert.equal(d[1]['alerts.change'], 'Promeni');
});
