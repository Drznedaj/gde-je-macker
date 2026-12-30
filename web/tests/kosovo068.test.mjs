// Story 068: Serbian names for Kosovo labels, and the disputed border lines.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { gzipSync } from 'node:zlib';
import { buildBasemapStyle, kosovoLabelExpr, filterToExpr, translit, KOSOVO_GROUPS, XK } from '../js/basemap.js';
import { KOSOVO_AREA } from '../data/kosovo-area.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const namesText = read('../data/kosovo-names.json');
const names = JSON.parse(namesText);
const spec = JSON.parse(read('../assets/style/light.json'));
const borders = JSON.parse(read('../data/disputed-borders.geojson'));
const LANGS = ['sr-Cyrl', 'sr-Latn', 'en'];

// Smallest evaluator for the expression subset kosovoLabelExpr produces: match, get, to-string, to-number, id.
function evaluate(e, f) {
  if (!Array.isArray(e)) return e;
  const [op, ...a] = e;
  if (op === 'get') return f.props[a[0]] ?? null;
  if (op === 'id') return f.id ?? null;
  if (op === 'to-string') { const v = evaluate(a[0], f); return v == null ? '' : String(v); }
  if (op === 'to-number') { const v = evaluate(a[0], f); return v == null ? a[1] : Number(v); }
  if (op === 'match') {
    const input = evaluate(a[0], f);
    const arms = a.slice(1, -1);
    for (let i = 0; i < arms.length; i += 2) {
      const labels = Array.isArray(arms[i]) ? arms[i] : [arms[i]];
      if (labels.includes(input)) return evaluate(arms[i + 1], f);
    }
    return evaluate(a[a.length - 1], f);
  }
  throw new Error(`op ${op}`);
}
const label = (group, lang, props, id) => evaluate(kosovoLabelExpr(group, lang, names), { props, id });

function inPolygon([x, y], ring) {
  let inside = false;
  for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) {
    const [xi, yi] = ring[i], [xj, yj] = ring[j];
    if (yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) inside = !inside;
  }
  return inside;
}

test('places by wikidata: the five named cities in all three languages', () => {
  const cases = [
    [{ name: 'Pejë', wikidata: 'Q112657' }, 'Пећ', 'Peć'],
    [{ name: 'Prishtinë', wikidata: 'Q25270', 'name:en': 'Pristina' }, 'Приштина', 'Priština'],
    [{ name: 'Mitrovicë', wikidata: 'Q178168' }, 'Косовска Митровица', 'Kosovska Mitrovica'],
    [{ name: 'Ferizaj', wikidata: 'Q738901' }, 'Урошевац', 'Uroševac'],
    [{ name: 'Vushtrri', wikidata: 'Q911241' }, 'Вучитрн', 'Vučitrn'],
  ];
  for (const [props, cyr, lat] of cases) {
    assert.equal(label('pl', 'sr-Cyrl', props), cyr);
    assert.equal(label('pl', 'sr-Latn', props), lat);
    assert.equal(label('pl', 'en', props), lat);
  }
});

test('Vučitrn comes from name:sr transliterated, never from the Albanian or the OSM Latin name', () => {
  const lat = label('pl', 'sr-Latn', { name: 'Vushtrri', wikidata: 'Q911241', 'name:en': 'Vushtrri' });
  assert.equal(lat, 'Vučitrn');
  assert.ok(!JSON.stringify(kosovoLabelExpr('pl', 'sr-Latn', names)).includes('Vushtrri'));
});

test('the region label reads Kosovo i Metohija', () => {
  const p = { name: 'Kosovë / Kosovo', wikidata: 'Q1246', 'name:en': 'Kosovo' };
  assert.equal(label('pl', 'sr-Cyrl', p), 'Косово и Метохија');
  assert.equal(label('pl', 'sr-Latn', p), 'Kosovo i Metohija');
  assert.equal(label('pl', 'en', p), 'Kosovo i Metohija');
});

test('a place without wikidata is found by name', () => {
  assert.equal(label('pl', 'sr-Cyrl', { name: 'Lipjan' }), 'Липљан');
  assert.equal(label('pl', 'en', { name: 'Lipjan' }), 'Lipljan');
});

test('wikidata wins over the name', () => {
  assert.equal(label('pl', 'sr-Cyrl', { name: 'Lipjan', wikidata: 'Q112657' }), 'Пећ');
});

test('a place with no known Serbian name is hidden (empty label), in every language', () => {
  for (const lang of LANGS) {
    assert.equal(label('pl', lang, { name: 'Nje Fshat Pa Emer', 'name:en': 'Some Village' }), '');
    assert.equal(label('pl', lang, { name: 'Nje Fshat Pa Emer', wikidata: 'Q999999999' }), '');
    assert.equal(label('pl', lang, {}), '');
  }
});

test('two Kosovo villages with one Albanian name get their own Serbian names by tile id', () => {
  const pairs = Object.entries(names.pl.id).filter(([, v]) => v === 'Добри До' || v === 'Добри Дол');
  assert.equal(pairs.length, 2);
  for (const [id, sr] of pairs) {
    assert.equal(label('pl', 'sr-Cyrl', { name: 'Dobërdol' }, Number(id)), sr);
    assert.equal(label('pl', 'sr-Latn', { name: 'Dobërdol' }, Number(id)), translit(sr));
  }
  // No clash entry for the name itself: without the id the label is hidden rather than guessed.
  assert.equal(label('pl', 'sr-Cyrl', { name: 'Dobërdol' }, 1), '');
});

test('waters and roads: Serbian name by name, hidden when unknown', () => {
  assert.equal(label('wt', 'sr-Cyrl', { name: 'Lumbardhi i Pejës' }), 'Пећка Бистрица');
  assert.equal(label('wt', 'sr-Latn', { name: 'Lumbardhi i Pejës' }), 'Pećka Bistrica');
  assert.equal(label('wt', 'en', { name: 'Lumbardhi i Prizrenit' }), 'Prizrenska Bistrica');
  for (const g of ['wt', 'rd']) for (const lang of LANGS) assert.equal(label(g, lang, { name: 'Emer i Panjohur' }), '');
  const road = Object.entries(names.rd).find(([k, v]) => v !== 0 && k !== v);
  assert.equal(label('rd', 'sr-Cyrl', { name: road[0] }), road[1]);
});

test('a name that is already the Serbian name (value 0) is kept', () => {
  const [k] = Object.entries(names.wt).find(([, v]) => v === 0);
  assert.equal(label('wt', 'sr-Cyrl', { name: k }), k);
  assert.equal(label('wt', 'sr-Latn', { name: k }), translit(k));
});

test('the Kosovo outline separates Kosovo from places outside that share its names', () => {
  const ring = KOSOVO_AREA;
  assert.deepEqual(ring[0], ring[ring.length - 1]);
  const inside = { Priština: [21.166, 42.667], Peć: [20.288, 42.659], Prizren: [20.74, 42.213], 'Kosovska Mitrovica': [20.866, 42.891], Uroševac: [21.15, 42.37], Vučitrn: [20.97, 42.82] };
  const outside = { Tirana: [19.82, 41.33], Skopje: [21.43, 42.0], Preševo: [21.65, 42.31], Bujanovac: [21.77, 42.46], Kukës: [20.42, 42.08], Podgorica: [19.26, 42.44], Niš: [21.9, 43.32], Kuršumlija: [21.27, 43.14], Tetovo: [20.97, 41.99] };
  for (const [n, p] of Object.entries(inside)) assert.ok(inPolygon(p, ring), `${n} should be inside`);
  for (const [n, p] of Object.entries(outside)) assert.ok(!inPolygon(p, ring), `${n} should be outside`);
});

test('every Kosovo label layer is split: original outside, hidden twin inside, other layers untouched', () => {
  const style = buildBasemapStyle({ glyphs: 'g/{fontstack}/{range}.pbf', tilesUrl: 'http://x/t.pmtiles', lang: 'en', spec, bordersUrl: 'http://x/b.geojson' });
  const byId = Object.fromEntries(style.layers.map((l) => [l.id, l]));
  for (const id of Object.keys(KOSOVO_GROUPS)) {
    assert.ok(spec.labelLayers.includes(id), `${id} is a label layer`);
    const main = byId[id], twin = byId[id + XK];
    assert.ok(main && twin, id);
    assert.deepEqual(main.filter[2], ['!', ['within', { type: 'Polygon', coordinates: [KOSOVO_AREA] }]]);
    assert.deepEqual(twin.filter[2], ['within', { type: 'Polygon', coordinates: [KOSOVO_AREA] }]);
    assert.deepEqual(main.filter[1], twin.filter[1]);
    assert.equal(twin.layout.visibility, 'none', 'held back until the names are loaded');
    assert.equal(twin.layout['text-field'], '');
    assert.equal(style.layers.indexOf(twin), style.layers.indexOf(main) + 1);
  }
  for (const id of ['water_label_ocean', 'earth_label_islands']) {
    assert.equal(byId[id + XK], undefined);
    assert.deepEqual(byId[id].filter, spec.layers.find((l) => l.id === id).filter);
  }
});

test('old-form filters become expressions with the same meaning', () => {
  assert.deepEqual(filterToExpr(['==', 'kind', 'region']), ['==', ['get', 'kind'], 'region']);
  assert.deepEqual(filterToExpr(['in', 'kind', 'river', 'stream']), ['match', ['get', 'kind'], ['river', 'stream'], true, false]);
  assert.throws(() => filterToExpr(['has', 'name']));
  for (const id of Object.keys(KOSOVO_GROUPS)) filterToExpr(spec.layers.find((l) => l.id === id).filter);
});

test('borders: tiles stop drawing disputed country lines; the GeoJSON draws them in two classes', () => {
  const style = buildBasemapStyle({ glyphs: 'g', tilesUrl: 'http://x/t.pmtiles', lang: 'en', spec, bordersUrl: 'http://x/b.geojson' });
  const byId = Object.fromEntries(style.layers.map((l) => [l.id, l]));
  const country = spec.layers.find((l) => l.id === 'boundaries_country');
  const admin = spec.layers.find((l) => l.id === 'boundaries');
  assert.deepEqual(byId.boundaries_country.filter, ['all', country.filter, ['!=', 'disputed', true]]);
  assert.deepEqual(byId.boundaries.filter, admin.filter, 'Vojvodina line untouched');
  assert.deepEqual(byId.boundaries_disputed_admin.paint, admin.paint, 'Kosovo admin line = Vojvodina paint');
  assert.deepEqual(byId.boundaries_disputed_country.paint, country.paint);
  assert.equal(byId.boundaries_disputed_admin.source, 'disputed');
  assert.deepEqual(style.sources.disputed, { type: 'geojson', data: 'http://x/b.geojson' });
  const ids = style.layers.map((l) => l.id);
  assert.ok(ids.indexOf('boundaries_disputed_admin') > ids.indexOf('boundaries'));
});

test('without a borders URL the border layers are exactly the tile ones', () => {
  const style = buildBasemapStyle({ glyphs: 'g', tilesUrl: 'http://x/t.pmtiles', lang: 'en', spec });
  assert.deepEqual(style.layers.find((l) => l.id === 'boundaries_country'), spec.layers.find((l) => l.id === 'boundaries_country'));
  assert.equal(style.sources.disputed, undefined);
});

test('disputed-borders.geojson: two classes, lines inside the map area', () => {
  assert.deepEqual(borders.features.map((f) => f.properties.class), ['admin', 'country']);
  for (const f of borders.features) {
    assert.equal(f.geometry.type, 'MultiLineString');
    assert.ok(f.geometry.coordinates.length > 0);
    for (const line of f.geometry.coordinates) for (const [x, y] of line) assert.ok(x > 18 && x < 24 && y > 41 && y < 47);
  }
});

test('data files: names at most 60 KB compressed, sorted and stable', () => {
  assert.ok(gzipSync(namesText).length <= 60 * 1024, `${gzipSync(namesText).length} bytes`);
  for (const group of [names.pl.wd, names.pl.nm, names.wt, names.rd]) {
    const keys = Object.keys(group);
    assert.deepEqual(keys, [...keys].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0)));
  }
});
