// Map markers (story 030): round photo pins, "+N" cluster squares, and the small helpers the list rows share.
// Uses the global maplibregl (vendor script). Nothing here is stored: the user position lives in memory only.
import { translit } from './basemap.js';
import { t } from './i18n.js';

// HTML vs layers threshold. Each HTML marker is a real DOM node with a photo, which looks best and is
// keyboard reachable, but a few hundred of them make panning janky. So: up to HTML_MAX points in the
// current view (after the chip filters) are drawn as HTML markers; above that the same GeoJSON source is
// drawn by GPU circle layers plus cluster circles ("+N"), which stay smooth with thousands of points.
// 60 is a judgement call (about one screenful of pins that still do not overlap much); tune it if needed.
export const HTML_MAX = 60;

// Fixed colours: the basemap is light in both colour schemes, so pins do not follow the dark theme.
// Ratios are listed in the story report (all >= 3:1 against the white halo).
export const PIN = { lost: '#4F46E5', found: '#0284C7', cluster: '#0F172A' };

const SVG = 'http://www.w3.org/2000/svg';
const svg = (inner, cls = 'glyph') => {
  const s = document.createElementNS(SVG, 'svg');
  s.setAttribute('viewBox', '0 0 24 24');
  s.setAttribute('class', cls);
  s.setAttribute('aria-hidden', 'true');
  s.setAttribute('fill', 'none');
  s.setAttribute('stroke', 'currentColor');
  s.setAttribute('stroke-width', '2');
  s.setAttribute('stroke-linecap', 'round');
  s.setAttribute('stroke-linejoin', 'round');
  s.innerHTML = inner;
  return s;
};
const GLYPHS = {
  cat: '<path d="M12 5c.67 0 1.35.09 2 .26 1.78-2 5.03-2.84 6.42-2.26 1.4.58-.42 7-.42 7 .57 1.07 1 2.24 1 3.44C21 17.9 16.97 21 12 21s-9-3-9-7.56c0-1.25.5-2.4 1-3.44 0 0-1.89-6.42-.5-7 1.39-.58 4.72.23 6.5 2.23A9.04 9.04 0 0 1 12 5Z"/><path d="M8 14v.5"/><path d="M16 14v.5"/><path d="M11.25 16.25h1.5L12 17l-.75-.75Z"/>',
  dog: '<path d="M10 5.2C8.2 4.4 5.6 4.4 4.2 6.4c-.9 1.4-.9 3.6-.2 5.6"/><path d="M14 5.2c1.8-.8 4.4-.8 5.8 1.2.9 1.4.9 3.6.2 5.6"/><path d="M6 12.5C6 17 8.6 20 12 20s6-3 6-7.5C18 8.5 15.5 6 12 6S6 8.5 6 12.5Z"/><path d="M9.5 12v.5"/><path d="M14.5 12v.5"/><path d="M10.5 15.5h3L12 17Z"/>',
};
export const glyph = (species) => svg(GLYPHS[species] ?? GLYPHS.dog);

// Round photo (or species glyph when there is no photo or it fails to load).
export function photoNode(p, cls) {
  const box = document.createElement('span');
  box.className = cls;
  const url = p.photos?.[0]?.url;
  const fallback = () => box.replaceChildren(glyph(p.species));
  if (!url) { fallback(); return box; }
  const img = document.createElement('img');
  img.alt = '';
  img.draggable = false;
  img.loading = 'lazy';
  img.addEventListener('error', fallback, { once: true });
  img.src = url;
  box.append(img);
  return box;
}

export const pinLabel = (p) => `${t('kind.' + p.kind)}: ${p.name || t('unnamed')}, ${t('species.' + p.species)}`;

function pinEl(p, onOpen) {
  // The outer node is positioned by MapLibre (it owns its transform); the button inside scales when selected.
  const wrap = document.createElement('div');
  wrap.className = 'pin-wrap';
  const b = document.createElement('button');
  b.type = 'button';
  b.className = `pin ${p.kind}`;
  b.dataset.id = p.id;
  b.setAttribute('aria-label', pinLabel(p));
  b.append(photoNode(p, 'pin-photo'));
  if (p.kind === 'found') {
    const badge = document.createElement('span');
    badge.className = 'pin-check';
    badge.append(svg('<path d="M20 6 9 17l-5-5"/>', 'check'));
    b.append(badge);
  }
  b.addEventListener('click', (e) => { e.stopPropagation(); onOpen(p.id, { fromMap: true }); });
  wrap.append(b);
  return wrap;
}

function clusterEl(n, label, onClick) {
  const wrap = document.createElement('div');
  wrap.className = 'pin-wrap';
  const b = document.createElement('button');
  b.type = 'button';
  b.className = 'cluster';
  b.textContent = `+${n}`;
  b.setAttribute('aria-label', label);
  b.addEventListener('click', (e) => { e.stopPropagation(); onClick(); });
  wrap.append(b);
  return wrap;
}

// controller: { setPosts(list), select(id), destroy() }. Adds the 'posts' source and its layers.
export function initMarkers(map, { onOpen }) {
  const byId = new Map();
  const live = new Map(); // key -> maplibregl.Marker (HTML mode)
  let mode = 'html';
  let selected = null;

  map.addSource('posts', { type: 'geojson', data: { type: 'FeatureCollection', features: [] }, cluster: true, clusterRadius: 50, clusterMaxZoom: 14 });
  const notCluster = ['!', ['has', 'point_count']];
  map.addLayer({ id: 'clusters', type: 'circle', source: 'posts', filter: ['has', 'point_count'],
    paint: { 'circle-color': PIN.cluster, 'circle-radius': ['step', ['get', 'point_count'], 16, 10, 20, 50, 24], 'circle-stroke-width': 2, 'circle-stroke-color': '#fff' } });
  map.addLayer({ id: 'cluster-count', type: 'symbol', source: 'posts', filter: ['has', 'point_count'],
    layout: { 'text-field': ['concat', '+', ['get', 'point_count_abbreviated']], 'text-size': 13, 'text-font': ['Noto Sans Regular'], 'text-allow-overlap': true },
    paint: { 'text-color': '#fff' } });
  // Lost = indigo disc; found = white disc with a thick blue ring (shape differs, not only colour).
  const isFound = ['==', ['get', 'kind'], 'found'];
  map.addLayer({ id: 'pins', type: 'circle', source: 'posts', filter: notCluster,
    paint: {
      'circle-color': ['case', isFound, '#fff', PIN.lost],
      'circle-radius': 9,
      'circle-stroke-width': ['case', isFound, 4, 2],
      'circle-stroke-color': ['case', isFound, PIN.found, '#fff'],
    } });

  // In HTML mode the layers stay "visible" but fully transparent: a source whose layers are all hidden is
  // never loaded or tiled, so querySourceFeatures('posts') (used by sync) would return nothing.
  const OPACITY = { clusters: ['circle-opacity', 'circle-stroke-opacity'], 'cluster-count': ['text-opacity'], pins: ['circle-opacity', 'circle-stroke-opacity'] };
  const setLayerOpacity = (v) => { for (const [l, props] of Object.entries(OPACITY)) for (const pr of props) map.setPaintProperty(l, pr, v); };
  setLayerOpacity(0);
  const expand = async (clusterId, center) => {
    const zoom = await map.getSource('posts').getClusterExpansionZoom(clusterId);
    map.easeTo({ center, zoom });
  };
  map.on('click', 'pins', (e) => mode === 'layers' && onOpen(e.features[0].properties.id, { fromMap: true }));
  map.on('click', 'clusters', (e) => mode === 'layers' && expand(e.features[0].properties.cluster_id, e.features[0].geometry.coordinates));
  for (const l of ['pins', 'clusters']) {
    map.on('mouseenter', l, () => { map.getCanvas().style.cursor = 'pointer'; });
    map.on('mouseleave', l, () => { map.getCanvas().style.cursor = ''; });
  }

  const clearHtml = () => { for (const m of live.values()) m.remove(); live.clear(); };

  function sync() {
    if (mode !== 'html') { clearHtml(); return; }
    const want = new Map();
    for (const f of map.querySourceFeatures('posts')) {
      const pr = f.properties;
      // Pins are keyed by id plus what they show, so an edited post gets a fresh pin.
      const p = pr.cluster ? null : byId.get(pr.id);
      if (!pr.cluster && !p) continue;
      const key = pr.cluster ? `c${pr.cluster_id}:${pr.point_count}` : `p${pr.id}:${p.kind}:${p.species}:${p.name ?? ''}:${p.photos?.[0]?.id ?? ''}`;
      if (!want.has(key)) want.set(key, f);
    }
    for (const [key, m] of live) if (!want.has(key)) { m.remove(); live.delete(key); }
    for (const [key, f] of want) {
      if (live.has(key)) continue;
      const pr = f.properties;
      let el;
      if (pr.cluster) {
        const c = f.geometry.coordinates.slice();
        el = clusterEl(pr.point_count, t('cluster', { n: pr.point_count }), () => expand(pr.cluster_id, c));
      } else {
        const p = byId.get(pr.id);
        if (!p) continue;
        el = pinEl(p, onOpen);
        if (pr.id === selected) el.firstChild.classList.add('sel');
      }
      live.set(key, new maplibregl.Marker({ element: el, anchor: 'center' }).setLngLat(f.geometry.coordinates).addTo(map));
    }
  }
  map.on('sourcedata', (e) => { if (e.sourceId === 'posts' && e.isSourceLoaded) sync(); });
  map.on('moveend', sync);

  function paintSelected() {
    for (const m of live.values()) {
      const b = m.getElement().firstChild;
      b.classList.toggle('sel', b.dataset.id === selected);
      m.getElement().style.zIndex = b.dataset.id === selected ? '2' : '';
    }
    if (map.getLayer('pins')) map.setPaintProperty('pins', 'circle-radius', ['case', ['==', ['get', 'id'], selected ?? ''], 13, 9]);
  }

  return {
    // posts: already filtered by the chips, so the map and the list always show the same set.
    setPosts(list) {
      byId.clear();
      for (const p of list) byId.set(p.id, p);
      mode = list.length <= HTML_MAX ? 'html' : 'layers';
      setLayerOpacity(mode === 'html' ? 0 : 1);
      map.getSource('posts').setData({
        type: 'FeatureCollection',
        features: list.map((p) => ({
          type: 'Feature', properties: { id: p.id, kind: p.kind },
          geometry: { type: 'Point', coordinates: [p.last_seen_point.lon, p.last_seen_point.lat] },
        })),
      });
      if (mode !== 'html') clearHtml(); // HTML mode: sync runs on the source's sourcedata event after setData
    },
    select(id) { selected = id; paintSelected(); },
    mode: () => mode,
  };
}

// ---- List row helpers -------------------------------------------------------------------------------

const LOCALE = { en: 'en-GB', 'sr-Cyrl': 'sr-Cyrl-RS', 'sr-Latn': 'sr-Latn-RS' };

export function relTime(iso, lang, now = Date.now()) {
  const s = Math.round((new Date(iso).getTime() - now) / 1000);
  const rtf = new Intl.RelativeTimeFormat(LOCALE[lang] ?? 'en-GB', { numeric: 'auto' });
  for (const [unit, sec] of [['day', 86400], ['hour', 3600], ['minute', 60]]) {
    if (Math.abs(s) >= sec) return rtf.format(Math.trunc(s / sec), unit);
  }
  return rtf.format(0, 'minute');
}

export function distanceKm(a, b) {
  const rad = Math.PI / 180;
  const dLat = (b.lat - a.lat) * rad;
  const dLon = (b.lon - a.lon) * rad;
  const h = Math.sin(dLat / 2) ** 2 + Math.cos(a.lat * rad) * Math.cos(b.lat * rad) * Math.sin(dLon / 2) ** 2;
  return 12742 * Math.asin(Math.sqrt(h));
}

export function fmtDistance(km, lang) {
  const m = Math.round(km * 100) * 10; // metres, to the nearest 10
  if (m < 1000) return `${m} ${t('unit.m')}`;
  const k = Math.round(km * 10) / 10;
  return `${k.toLocaleString(LOCALE[lang] ?? 'en-GB', { maximumFractionDigits: 1, minimumFractionDigits: k < 10 ? 1 : 0 })} ${t('unit.km')}`;
}

// Nearest place label already loaded in the basemap tiles (no network, nothing stored).
// Returns '' when there is none within 6 km (or the tiles are missing); the caller falls back to the rounded point.
export function placeIndex(map, lang) {
  if (!map.getSource('protomaps')) return [];
  const seen = new Set();
  const out = [];
  for (const f of map.querySourceFeatures('protomaps', { sourceLayer: 'places' })) {
    const pr = f.properties ?? {};
    const raw = pr['name:sr'] ?? pr.name;
    if (!raw || f.geometry?.type !== 'Point') continue;
    const name = lang === 'sr-Cyrl' ? raw : lang === 'en' ? (pr['name:en'] ?? pr.name) : (pr['name:sr-Latn'] ?? translit(raw));
    const [lon, lat] = f.geometry.coordinates;
    const key = `${name}|${lon.toFixed(4)}|${lat.toFixed(4)}`;
    if (!seen.has(key)) { seen.add(key); out.push({ name, lon, lat, kind: pr.kind, kind_detail: pr.kind_detail }); }
  }
  return out;
}

export function nearestPlace(index, pt) {
  let best = '';
  let bestD = 6;
  for (const pl of index) {
    const d = distanceKm(pt, pl);
    if (d < bestD) { bestD = d; best = pl.name; }
  }
  return best;
}

export const roundedPoint = (pt) => `${pt.lat.toFixed(2)}, ${pt.lon.toFixed(2)}`;
