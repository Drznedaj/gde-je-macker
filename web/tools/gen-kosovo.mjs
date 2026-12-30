// Builds the static Kosovo data files from OpenStreetMap (story 068). Dev-time only: the app never calls
// OSM or any other third party at runtime; the three outputs are committed.
//
//   web/data/kosovo-names.json         Serbian (Cyrillic) names of Kosovo places, waters and major roads
//   web/data/kosovo-area.js            simplified outline of Kosovo (the style splits its labels on it)
//   web/data/disputed-borders.geojson  all country lines of the map area, in two classes
//                                      ("country" and "admin": Kosovo with the rest of Serbia)
//
// Usage (from the repo root):  make kosovo-data        (= node web/tools/gen-kosovo.mjs)
//   --save-raw <file>   also write the raw Overpass reply (for inspection)
//   --from-raw <file>   read a saved reply instead of calling Overpass (offline rerun, tests)
// The script makes ONE Overpass request, with a generic User-Agent and nothing about the user.
// Output is sorted and numbers are rounded, so a rerun gives a small diff.
import { readFileSync, writeFileSync } from 'node:fs';
import { gzipSync } from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { join, dirname } from 'node:path';

const OVERPASS = 'https://overpass-api.de/api/interpreter';
const USER_AGENT = 'gde-je-macker-names-generator/1.0';
// Map area (a little wider than the tiles) used for the disputed lines.
export const BBOX = { south: 41.95, west: 18.4, north: 46.4, east: 23.2 };
const CYR = /[Ѐ-ӿ]/;
const MAJOR = new Set(['motorway', 'trunk', 'primary', 'secondary', 'tertiary']);
const AREA_TOL = 0.0007; // degrees (about 70 m): outline used for the label split
const LINE_TOL = 0.00005; // degrees (about 5 m): border lines
const AREA_DIGITS = 4;
const LINE_DIGITS = 5;

export function buildQuery() {
  const bb = `(${BBOX.south},${BBOX.west},${BBOX.north},${BBOX.east})`;
  return `[out:json][timeout:300];
rel["boundary"="administrative"]["admin_level"="2"]["ISO3166-1"="XK"]->.xk;
rel["boundary"="administrative"]["admin_level"="2"]["ISO3166-1"="RS"]->.rs;
.xk map_to_area->.a;
way(r.xk)->.xw;
way(r.rs)->.rw;
way["boundary"="disputed"]["admin_level"="2"]${bb}->.dw;
rel["boundary"="administrative"]["admin_level"="2"]${bb}->.cr;
way(r.cr)${bb}["maritime"!="yes"]->.cw;
nwr(area.a)["place"]["name"];
out tags center;
(
  way(area.a)["waterway"~"^(river|stream|canal)$"]["name"];
  nwr(area.a)["natural"="water"]["name"];
  way(area.a)["highway"~"^(motorway|trunk|primary|secondary|tertiary)$"]["name"];
  way(area.a)["highway"]["name:sr"];
  way(area.a)["highway"]["name"~"[а-яА-Я]"];
);
out tags;
out count;
.rw out ids;
out count;
.xw out ids;
out count;
.xw out geom;
.dw out geom;
.cw out geom;
`;
}

export async function fetchOverpass(query) {
  const r = await fetch(OVERPASS, {
    method: 'POST',
    headers: { 'User-Agent': USER_AGENT, 'Content-Type': 'application/x-www-form-urlencoded' },
    body: 'data=' + encodeURIComponent(query),
  });
  const text = await r.text();
  if (!r.ok) throw new Error(`Overpass answered ${r.status}: ${text.slice(0, 200)}`);
  return text;
}

export function parseReply(text) {
  const d = JSON.parse(text);
  if (d.remark && /error|timed out|out of memory/i.test(d.remark)) throw new Error(`Overpass remark: ${d.remark}`);
  if (!Array.isArray(d.elements)) throw new Error('Overpass reply has no elements');
  return d.elements;
}

// Sorts the elements of the one reply into the groups the outputs need.
export function classify(elements) {
  const out = { places: [], water: [], roads: [], borderWays: new Map(), serbia: new Set(), kosovo: new Set() };
  let phase = 0; // the reply has markers ("count" elements): names, then the ids of Serbia's ways, of Kosovo's ways, then the lines
  const seen = new Set();
  for (const e of elements) {
    const key = `${e.type}/${e.id}`;
    const t = e.tags;
    if (e.type === 'count') { phase++; continue; }
    if (e.type === 'way' && !t && !e.geometry) { (phase === 1 ? out.serbia : out.kosovo).add(e.id); continue; }
    if (e.type === 'way' && e.geometry && !t?.place) {
      out.borderWays.set(e.id, { ...e, tags: t || {} }); // way tags vary: some border ways have none at all
      continue;
    }
    if (!t || seen.has(key)) continue;
    seen.add(key);
    if (t.place) out.places.push(e);
    else if (t.highway) out.roads.push(e);
    else if (t.waterway || t.natural === 'water') out.water.push(e);
  }
  return out;
}

const byKey = (a, b) => (a < b ? -1 : a > b ? 1 : 0);
const sortedObject = (o) => Object.fromEntries(Object.entries(o).sort(([a], [b]) => byKey(a, b)));

// The Serbian name of one OSM element: name:sr, else the name itself when it is already Cyrillic. null: unknown.
export function serbianName(tags) {
  const sr = (tags['name:sr'] || '').trim();
  if (sr) return sr;
  const n = (tags.name || '').trim();
  return CYR.test(n) ? n : null;
}

// Name -> Serbian name for features that cannot be told apart by anything but the name (waters, roads).
function nameMap(elements) {
  const bySrc = new Map();
  let hidden = 0;
  for (const e of elements) {
    const name = (e.tags.name || '').trim();
    if (!name) continue;
    const sr = serbianName(e.tags);
    if (!sr) { hidden++; continue; }
    if (!bySrc.has(name)) bySrc.set(name, new Map());
    bySrc.get(name).set(sr, (bySrc.get(name).get(sr) || 0) + 1);
  }
  const map = {};
  const ambiguous = [];
  for (const [name, counts] of bySrc) {
    // Several Serbian names for one name (the same river in several OSM ways): the most common one wins,
    // a tie hides the label.
    const ranked = [...counts].sort((a, b) => b[1] - a[1] || byKey(a[0], b[0]));
    if (ranked.length > 1 && ranked[0][1] === ranked[1][1]) { ambiguous.push(name); continue; }
    const sr = ranked[0][0];
    map[name] = sr === name ? 0 : sr; // 0: the OSM name already is the Serbian name
  }
  return { map: sortedObject(map), ambiguous: ambiguous.sort(byKey), hidden };
}

export function buildNames(parsed) {
  const wd = {};
  const wdSeen = new Map(); // wikidata id -> [{id, type, sr}]
  const noWd = new Map(); // name -> [{sr, lon, lat, id, type}]
  const hiddenByKind = {};
  let places = 0;
  for (const e of [...parsed.places].sort((a, b) => a.id - b.id)) {
    const t = e.tags;
    const name = (t.name || '').trim();
    if (!name) continue;
    places++;
    const sr = serbianName(t);
    if (!sr) { hiddenByKind[t.place] = (hiddenByKind[t.place] || 0) + 1; continue; }
    const q = /^Q\d+$/.test(t.wikidata || '') ? t.wikidata : null;
    const who = { id: e.id, type: e.type, sr };
    if (q) {
      if (!wdSeen.has(q)) wdSeen.set(q, []);
      wdSeen.get(q).push(who);
    } else {
      if (!noWd.has(name)) noWd.set(name, []);
      noWd.get(name).push({ ...who, lon: e.lon ?? e.center?.lon, lat: e.lat ?? e.center?.lat });
    }
  }
  // Exact keys for the few places the name or the wikidata id cannot tell apart: the tile feature id of an OSM
  // node is 2^44 + the node id (Planetiler), so these nodes get their own entry.
  const ids = {};
  const idKey = (x) => String(2 ** 44 + x.id);
  const wdClash = [];
  for (const [q, list] of wdSeen) {
    wd[q] = list[0].sr;
    if (new Set(list.map((x) => x.sr)).size > 1) {
      wdClash.push(q);
      for (const x of list) if (x.type === 'node') ids[idKey(x)] = x.sr;
    }
  }
  const nm = {};
  const ambiguous = [];
  for (const [name, list] of noWd) {
    const srs = new Set(list.map((x) => x.sr));
    if (srs.size > 1) {
      ambiguous.push({ name, sr: [...srs].sort(byKey), at: list.map((x) => [round(x.lon, 3), round(x.lat, 3)]), exact: list.every((x) => x.type === 'node') });
      for (const x of list) if (x.type === 'node') ids[idKey(x)] = x.sr;
      continue;
    }
    const [sr] = srs;
    nm[name] = sr === name ? 0 : sr;
  }
  const water = nameMap(parsed.water);
  const roads = nameMap(parsed.roads.filter((r) => MAJOR.has(r.tags.highway) || r.tags['name:sr'] || CYR.test(r.tags.name || '')));
  const names = {
    v: 1,
    source: 'OpenStreetMap contributors (ODbL), name:sr',
    pl: { id: sortedObject(ids), wd: sortedObject(wd), nm: sortedObject(nm) },
    wt: water.map,
    rd: roads.map,
  };
  const report = {
    places,
    wikidataEntries: Object.keys(wd).length,
    nameEntries: Object.keys(nm).length,
    hiddenByKind: sortedObject(hiddenByKind),
    hiddenTotal: Object.values(hiddenByKind).reduce((a, b) => a + b, 0),
    wdClash,
    ambiguousPlaces: ambiguous.sort((a, b) => byKey(a.name, b.name)),
    waterEntries: Object.keys(water.map).length,
    waterHidden: water.hidden,
    waterAmbiguous: water.ambiguous,
    roadEntries: Object.keys(roads.map).length,
    roadHidden: roads.hidden,
    roadAmbiguous: roads.ambiguous,
  };
  return { names, report };
}

export const round = (n, d) => Math.round(n * 10 ** d) / 10 ** d;

// Douglas-Peucker on [lon, lat] pairs, iterative (some ways have tens of thousands of points).
export function simplify(pts, tol) {
  if (pts.length < 3) return pts.slice();
  const k = Math.cos((pts[0][1] * Math.PI) / 180);
  const keep = new Uint8Array(pts.length);
  keep[0] = keep[pts.length - 1] = 1;
  const stack = [[0, pts.length - 1]];
  while (stack.length) {
    const [a, b] = stack.pop();
    const [ax, ay] = [pts[a][0] * k, pts[a][1]];
    const [bx, by] = [pts[b][0] * k, pts[b][1]];
    const vx = bx - ax, vy = by - ay;
    const len2 = vx * vx + vy * vy;
    let dmax = -1, imax = -1;
    for (let i = a + 1; i < b; i++) {
      const px = pts[i][0] * k - ax, py = pts[i][1] - ay;
      const t = len2 === 0 ? 0 : Math.max(0, Math.min(1, (px * vx + py * vy) / len2));
      const d = Math.hypot(px - t * vx, py - t * vy);
      if (d > dmax) { dmax = d; imax = i; }
    }
    if (dmax > tol) { keep[imax] = 1; stack.push([a, imax], [imax, b]); }
  }
  return pts.filter((_, i) => keep[i]);
}

const same = (p, q) => p[0] === q[0] && p[1] === q[1];

// Joins lines that share an end point into longer lines (so dashes run on and the file is smaller).
export function chainLines(lines) {
  const pool = lines.filter((l) => l.length > 1).map((l) => l.slice());
  const out = [];
  const ends = new Map(); // "lon,lat" -> Set of line indexes that start or end there
  const key = (p) => `${p[0]},${p[1]}`;
  const add = (i) => { for (const p of [pool[i][0], pool[i][pool[i].length - 1]]) { const k = key(p); if (!ends.has(k)) ends.set(k, new Set()); ends.get(k).add(i); } };
  const drop = (i) => { for (const p of [pool[i][0], pool[i][pool[i].length - 1]]) ends.get(key(p))?.delete(i); };
  pool.forEach((_, i) => add(i));
  const used = new Set();
  for (let i = 0; i < pool.length; i++) {
    if (used.has(i)) continue;
    used.add(i);
    drop(i);
    let line = pool[i];
    for (let grew = true; grew;) {
      grew = false;
      for (const end of ['tail', 'head']) {
        const p = end === 'tail' ? line[line.length - 1] : line[0];
        const cand = [...(ends.get(key(p)) || [])].find((j) => !used.has(j));
        if (cand === undefined) continue;
        used.add(cand);
        drop(cand);
        let next = pool[cand];
        if (end === 'tail') { if (!same(next[0], p)) next = next.slice().reverse(); line = line.concat(next.slice(1)); }
        else { if (!same(next[next.length - 1], p)) next = next.slice().reverse(); line = next.concat(line.slice(1)); }
        grew = true;
      }
    }
    out.push(line);
  }
  return out;
}

const wayPoints = (w) => w.geometry.map((g) => [g.lon, g.lat]);
const inMap = (pts) => pts.some(([x, y]) => x >= BBOX.west && x <= BBOX.east && y >= BBOX.south && y <= BBOX.north);
const roundPts = (pts, d) => {
  const r = pts.map(([x, y]) => [round(x, d), round(y, d)]);
  return r.filter((p, i) => i === 0 || !same(p, r[i - 1]));
};

// The two points where the line between Kosovo and the rest of Serbia meets Montenegro and North Macedonia.
export const ADMIN_ENDS = [[20.35293, 42.83338], [21.58695, 42.26284]];
const END_TOL = 0.002; // degrees (about 200 m)
const KOSOVO_SERBIA = 'Serbia - Kosovo';

// A way of the line between Kosovo and the rest of Serbia: it is one of Serbia's own ways, and it is shared with
// Kosovo's relation or named for that line. The tags of these ways differ (boundary=administrative, disputed,
// claimed_administrative, none at all), so the tag decides nothing. Ways only Kosovo's relation has (its own claim
// where the two lines differ) are not drawn at all.
export function isAdminWay(parsed, w) {
  return parsed.serbia.has(w.id) && (parsed.kosovo.has(w.id) || w.tags.int_name === KOSOVO_SERBIA);
}

// Throws unless `lines` (the admin class) is one unbroken line from the Montenegro to the North Macedonia point.
export function checkAdminLine(lines, tol = END_TOL) {
  if (lines.length !== 1) throw new Error(`the Kosovo - Serbia line is in ${lines.length} pieces, expected 1 (ends: ${lines.map((l) => JSON.stringify([l[0], l[l.length - 1]])).join(' ')})`);
  const [l] = lines;
  const near = (p, q) => Math.abs(p[0] - q[0]) <= tol && Math.abs(p[1] - q[1]) <= tol;
  const [a, b] = [l[0], l[l.length - 1]];
  const ok = (near(a, ADMIN_ENDS[0]) && near(b, ADMIN_ENDS[1])) || (near(a, ADMIN_ENDS[1]) && near(b, ADMIN_ENDS[0]));
  if (!ok) throw new Error(`the Kosovo - Serbia line runs from ${JSON.stringify(a)} to ${JSON.stringify(b)}, expected ${JSON.stringify(ADMIN_ENDS)}`);
}

// Cuts a line into the runs inside the map area (plus one point outside at each cut, so the line leaves the edge);
// border data beyond the map is not shipped.
export function clipLine(pts, bb = BBOX) {
  const inside = ([x, y]) => x >= bb.west && x <= bb.east && y >= bb.south && y <= bb.north;
  const runs = [];
  let run = [];
  pts.forEach((p, i) => {
    if (inside(p)) {
      if (!run.length && i > 0) run.push(pts[i - 1]);
      run.push(p);
    } else if (run.length) {
      run.push(p);
      runs.push(run);
      run = [];
    }
  });
  if (run.length) runs.push(run);
  return runs.filter((r) => r.length > 1);
}

// Every country line of the map area, in two classes: "admin" (Kosovo with the rest of Serbia, drawn like Vojvodina's
// line) and "country" (all other country borders). The tiles' own country line is not drawn any more: a tile feature
// is merged per tile, so it cannot be told from the admin line where the two meet.
export function buildBorders(parsed) {
  const adminWays = [], countryWays = [];
  for (const w of parsed.borderWays.values()) {
    if (isAdminWay(parsed, w)) adminWays.push(wayPoints(w));
    else if (w.tags.int_name !== KOSOVO_SERBIA && w.tags.maritime !== 'yes') countryWays.push(...clipLine(wayPoints(w)));
  }
  const admin = chainLines(adminWays);
  checkAdminLine(admin);
  const lines = (chains) => chains
    .map((l) => roundPts(simplify(l, LINE_TOL), LINE_DIGITS))
    .filter((l) => l.length > 1)
    .sort((a, b) => a[0][0] - b[0][0] || a[0][1] - b[0][1]);
  const out = { admin: lines(admin), country: lines(chainLines(countryWays)) };
  checkAdminLine(out.admin);
  return {
    type: 'FeatureCollection',
    features: [
      { type: 'Feature', properties: { class: 'admin' }, geometry: { type: 'MultiLineString', coordinates: out.admin } },
      { type: 'Feature', properties: { class: 'country' }, geometry: { type: 'MultiLineString', coordinates: out.country } },
    ],
  };
}

// The OSM relation of Kosovo has a gap or two (at the Gazivode lake). Chains that do not meet are joined
// nearest end to nearest end, and the ring is closed. Fine for an outline used only to split labels.
export function closeRing(chains) {
  const left = chains.filter((c) => c.length > 1).sort((a, b) => b.length - a.length);
  if (!left.length) throw new Error('no outline ways');
  let ring = left.shift().slice();
  const dist = (p, q) => Math.hypot(p[0] - q[0], p[1] - q[1]);
  while (left.length) {
    const tail = ring[ring.length - 1];
    let best = null;
    left.forEach((c, i) => {
      for (const rev of [false, true]) {
        const d = dist(tail, rev ? c[c.length - 1] : c[0]);
        if (!best || d < best.d) best = { d, i, rev };
      }
    });
    const [c] = left.splice(best.i, 1);
    ring = ring.concat(best.rev ? c.slice().reverse() : c);
  }
  if (!same(ring[0], ring[ring.length - 1])) ring.push(ring[0]);
  return ring;
}

// Outline of Kosovo: the ways of its relation joined into one ring (the longest if there are several).
export function buildArea(parsed, kosovoWayIds) {
  const ways = [...parsed.borderWays.values()].filter((w) => kosovoWayIds.has(w.id));
  const ring = closeRing(chainLines(ways.map(wayPoints)));
  const s = roundPts(simplify(ring, AREA_TOL), AREA_DIGITS);
  if (!same(s[0], s[s.length - 1])) s.push(s[0]);
  return s;
}

const lineJson = (o, indent = '') => JSON.stringify(o, null, 0).replace(/^/, indent);
// One entry per line, so a rerun shows up as a small diff.
function mapLines(o) {
  const e = Object.entries(o);
  return e.length ? '{\n' + e.map(([k, v]) => `  ${JSON.stringify(k)}:${JSON.stringify(v)}`).join(',\n') + '\n}' : '{}';
}
export function namesToJson(n) {
  const pl = n.pl;
  const sub = (o) => mapLines(o).replace(/\n/g, '\n  ');
  return `{\n"v":${n.v},\n"source":${JSON.stringify(n.source)},\n"pl":{\n"id":${sub(pl.id)},\n"wd":${sub(pl.wd)},\n"nm":${sub(pl.nm)}\n},\n"wt":${mapLines(n.wt)},\n"rd":${mapLines(n.rd)}\n}\n`;
}
export function areaToJs(ring) {
  return `// Generated by web/tools/gen-kosovo.mjs from OpenStreetMap (ODbL). Do not edit.\n// Simplified outline of Kosovo [lon, lat]; the basemap uses it to tell Kosovo labels from the rest.\nexport const KOSOVO_AREA = [\n${ring.map((p) => '  ' + JSON.stringify(p)).join(',\n')}\n];\n`;
}
export function bordersToJson(fc) {
  const feat = fc.features.map((f) => `{"type":"Feature","properties":${JSON.stringify(f.properties)},"geometry":{"type":"MultiLineString","coordinates":[\n${f.geometry.coordinates.map((l) => lineJson(l)).join(',\n')}\n]}}`);
  return `{"type":"FeatureCollection","features":[\n${feat.join(',\n')}\n]}\n`;
}

function arg(name) {
  const i = process.argv.indexOf(name);
  return i > 0 ? process.argv[i + 1] : '';
}

async function main() {
  const rawIn = arg('--from-raw');
  const text = rawIn ? readFileSync(rawIn, 'utf8') : await fetchOverpass(buildQuery());
  if (arg('--save-raw')) writeFileSync(arg('--save-raw'), text);
  const parsed = classify(parseReply(text));
  const kosovoIds = parsed.kosovo;
  const { names, report } = buildNames(parsed);
  const area = buildArea(parsed, kosovoIds);
  const borders = buildBorders(parsed);

  const dir = join(dirname(fileURLToPath(import.meta.url)), '..', 'data');
  const files = {
    'kosovo-names.json': namesToJson(names),
    'kosovo-area.js': areaToJs(area),
    'disputed-borders.geojson': bordersToJson(borders),
  };
  for (const [f, body] of Object.entries(files)) {
    writeFileSync(join(dir, f), body);
    console.log(`${f}: ${body.length} bytes, ${gzipSync(body).length} bytes gzip`);
  }
  console.log(`places in Kosovo: ${report.places}; wikidata entries ${report.wikidataEntries}; name entries ${report.nameEntries}`);
  console.log(`places without a Serbian name (their labels are hidden): ${report.hiddenTotal}`, JSON.stringify(report.hiddenByKind));
  console.log(`places with one name but different Serbian names, no wikidata: ${report.ambiguousPlaces.length} (each node gets its own id entry; ways cannot be told apart and are hidden)`);
  for (const a of report.ambiguousPlaces) console.log('  ', a.exact ? 'by id' : 'HIDDEN', a.name, a.sr.join(' | '), JSON.stringify(a.at));
  if (report.wdClash.length) console.log('wikidata ids with clashing names:', report.wdClash.join(' '));
  console.log(`water: ${report.waterEntries} names, ${report.waterHidden} without Serbian name, ambiguous: ${report.waterAmbiguous.join(', ')}`);
  console.log(`roads: ${report.roadEntries} names, ${report.roadHidden} without Serbian name, ambiguous: ${report.roadAmbiguous.length}`);
  console.log(`outline: ${area.length} points; border lines: admin ${borders.features[0].geometry.coordinates.length}, country ${borders.features[1].geometry.coordinates.length}`);
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  main().catch((e) => { console.error(e.message); process.exit(1); });
}
