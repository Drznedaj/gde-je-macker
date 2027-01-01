// Home location (story 036). The device point lives in memory only: never stored, logged or sent.
// Only a picked city id goes to localStorage. No external geocoding: the city comes from data/cities.json.
import { t, getLang } from './i18n.js';
import { track } from './stats.js';
import { trackDialog } from './history.js';
import { distanceKm } from './markers.js';
import { SERBIA_BOX } from './config.js';

const KEY = 'gjm.city';

let cities = [];
let device = null; // { lat, lon } this session only
let city = null; // city object (nearest to the device, or picked)
let picked = false; // true when the city was chosen by the user
let onChange = () => {};
let dlg;
let input;
let listEl;
let statusEl;
let geoMsg;

export const cityLabel = (c, lang = getLang()) => (lang === 'sr-Cyrl' ? c.name_cyrl : c.name);

// Point used for distances and map centring: the device if known, else the picked city centre.
export const origin = () => device ?? (city ? { lat: city.lat, lon: city.lon } : null);
export const currentCity = () => city;
export const isPicked = () => picked;

// Geohash of the home point, encoded here on the device. Only this cell may leave it (alerts, story 042), never coordinates.
const B32 = '0123456789bcdefghjkmnpqrstuvwxyz';
export function geohash(lat, lon, len = 6) {
  let latR = [-90, 90];
  let lonR = [-180, 180];
  let out = '';
  let bits = 0;
  let ch = 0;
  let even = true;
  while (out.length < len) {
    const r = even ? lonR : latR;
    const v = even ? lon : lat;
    const mid = (r[0] + r[1]) / 2;
    ch <<= 1;
    if (v >= mid) { ch |= 1; r[0] = mid; } else r[1] = mid;
    even = !even;
    if (++bits === 5) { out += B32[ch]; bits = 0; ch = 0; }
  }
  return out;
}
export function homeCell(len = 6) {
  const o = origin();
  return o ? geohash(o.lat, o.lon, len) : null;
}

/** The device point of this session (memory only), or null. Never the picked city's centre. */
export const devicePoint = () => (device ? { ...device } : null);

/** Pure: true when the point lies inside the Serbia box used for posts. */
export const inSerbia = ({ lat, lon }) =>
  lat >= SERBIA_BOX.south && lat <= SERBIA_BOX.north && lon >= SERBIA_BOX.west && lon <= SERBIA_BOX.east;

/** Pure: the rectangle {south, north, west, east} of a geohash cell. */
export function cellBounds(cell) {
  let latR = [-90, 90];
  let lonR = [-180, 180];
  let even = true;
  for (const c of cell) {
    const v = B32.indexOf(c);
    for (let b = 4; b >= 0; b--) {
      const r = even ? lonR : latR;
      const mid = (r[0] + r[1]) / 2;
      if ((v >> b) & 1) r[0] = mid; else r[1] = mid;
      even = !even;
    }
  }
  return { south: latR[0], north: latR[1], west: lonR[0], east: lonR[1] };
}
/** Pure: the middle of a cell as {lat, lon}. */
export function cellCenter(cell) {
  const b = cellBounds(cell);
  return { lat: (b.south + b.north) / 2, lon: (b.west + b.east) / 2 };
}
/** Pure: a GeoJSON Feature (polygon) of the cell, for drawing the alert area. */
export function cellFeature(cell) {
  const b = cellBounds(cell);
  const ring = [[b.west, b.south], [b.east, b.south], [b.east, b.north], [b.west, b.north], [b.west, b.south]];
  return { type: 'Feature', properties: {}, geometry: { type: 'Polygon', coordinates: [ring] } };
}
/**
 * Draws a cell as a filled shape on `map` as soon as its style accepts sources, whatever the tile state
 * (isStyleLoaded() is also false while tiles load, and 'load' fires only once). `isCurrent()` guards a map that was replaced.
 */
const areaAsk = new WeakMap();
export const drawCellArea = (map, cell, isCurrent) => drawAreaData(map, cell ? cellFeature(cell) : null, isCurrent);

// Story 094: a true geodesic circle (R = mean earth radius) around a point, as a GeoJSON polygon of `steps` corners.
const EARTH_M = 6371008.8;
export const RADII = [2000, 5000, 10000];
export function circleFeature(lat, lon, radiusM, steps = 72) {
  const la = (lat * Math.PI) / 180;
  const lo = (lon * Math.PI) / 180;
  const d = radiusM / EARTH_M;
  const ring = [];
  for (let i = 0; i < steps; i++) {
    const br = (2 * Math.PI * i) / steps;
    const la2 = Math.asin(Math.sin(la) * Math.cos(d) + Math.cos(la) * Math.sin(d) * Math.cos(br));
    const lo2 = lo + Math.atan2(Math.sin(br) * Math.sin(d) * Math.cos(la), Math.cos(d) - Math.sin(la) * Math.sin(la2));
    ring.push([(lo2 * 180) / Math.PI, (la2 * 180) / Math.PI]);
  }
  ring.push(ring[0]);
  return { type: 'Feature', properties: {}, geometry: { type: 'Polygon', coordinates: [ring] } };
}
/** Pure: [[west, south], [east, north]] around circles [{lat, lon, radius_m}]. */
export function circlesBounds(list) {
  let w = Infinity; let s = Infinity; let e = -Infinity; let n = -Infinity;
  for (const c of list) {
    const dLat = (c.radius_m / EARTH_M) * (180 / Math.PI);
    const dLon = dLat / Math.cos((c.lat * Math.PI) / 180);
    w = Math.min(w, c.lon - dLon); e = Math.max(e, c.lon + dLon);
    s = Math.min(s, c.lat - dLat); n = Math.max(n, c.lat + dLat);
  }
  return [[w, s], [e, n]];
}
export function drawAreaData(map, feature, isCurrent = () => true) {
  const ask = {};
  areaAsk.set(map, ask); // a newer call supersedes a pending retry
  const apply = () => {
    if (!isCurrent() || areaAsk.get(map) !== ask) return true;
    const data = feature ?? { type: 'FeatureCollection', features: [] };
    const src = map.getSource('alert-area');
    if (src) { src.setData(data); return true; }
    try {
      map.addSource('alert-area', { type: 'geojson', data });
      map.addLayer({ id: 'alert-area-fill', type: 'fill', source: 'alert-area', paint: { 'fill-color': '#4F46E5', 'fill-opacity': 0.22 } });
      map.addLayer({ id: 'alert-area-line', type: 'line', source: 'alert-area', paint: { 'line-color': '#4F46E5', 'line-width': 2 } });
      return true;
    } catch (e) {
      if (map.getSource('alert-area')) map.removeSource?.('alert-area');
      return !/style/i.test(String(e?.message)); // retry only while the style is not ready; give up otherwise
    }
  };
  if (apply()) return;
  const retry = () => { if (apply()) { map.off?.('styledata', retry); map.off?.('load', retry); } };
  map.on('styledata', retry);
  map.on('load', retry);
}
/** Pure: the cell to register for a chosen point, or null when the point is outside Serbia. Coordinates stop here. */
export const spotCell = (pt, len = 6) => (pt && inSerbia(pt) ? geohash(pt.lat, pt.lon, len) : null);
/** Pure: true when `cell` is the centre cell of any city in `list` (the old "pick a city" registration). */
export const isCityCentreCell = (cell, list, len = 6) => !!cell && list.some((c) => geohash(c.lat, c.lon, len) === cell);
const homeListeners = [];
export const onHomeChange = (fn) => { homeListeners.push(fn); };
const homeChanged = () => { for (const fn of homeListeners) { try { fn(); } catch { /* ignore */ } } };

/** Pure: the city of `list` nearest to `pt` ({lat, lon}), or null for an empty list. */
export function nearestCity(pt, list) {
  let best = null;
  let bd = Infinity;
  for (const c of list) {
    const d = distanceKm(pt, c);
    if (d < bd) { bd = d; best = c; }
  }
  return best;
}
const nearest = (pt) => nearestCity(pt, cities);

const CITY_KM = 30;

/** Pure: the area text for a post point. Only the nearest city from `list`; '' beyond 30 km so the caller falls back. */
export function areaName(pt, list, lang = 'sr-Latn') {
  const c = nearestCity(pt, list);
  return c && distanceKm(pt, c) <= CITY_KM ? cityLabel(c, lang) : '';
}

export const cityList = () => cities;
let loading = null;
/** Loads data/cities.json once (shared by the picker and the area text); resolves to [] on failure. */
export function loadCities() {
  loading ??= fetch(new URL('../data/cities.json', import.meta.url)).then((r) => r.json()).catch(() => []);
  return loading.then((l) => { if (!cities.length) cities = l; return cities; });
}

// quiet: the caller already moved the map (the map's own locate button).
export function setDevice(pt, quiet = false) {
  device = { lat: pt.lat, lon: pt.lon };
  city = nearest(device);
  picked = false;
  try { localStorage.removeItem(KEY); } catch { /* ignore */ }
  onChange({ source: 'device', quiet });
  homeChanged();
}

// remember=false: the city is used for this visit only (a city page link), the saved city stays as it was.
function setCity(c, remember = true) {
  device = null;
  city = c;
  picked = true;
  if (remember) { try { localStorage.setItem(KEY, c.id); } catch { /* ignore */ } }
  onChange({ source: 'city' });
  homeChanged();
}

export function askDevice() {
  return new Promise((resolve) => {
    if (!navigator.geolocation) { resolve(null); return; }
    navigator.geolocation.getCurrentPosition(
      (p) => resolve({ lat: p.coords.latitude, lon: p.coords.longitude }),
      () => resolve(null),
      { timeout: 10000, maximumAge: 600000, enableHighAccuracy: false });
  });
}

async function denied() {
  try {
    const s = await navigator.permissions?.query({ name: 'geolocation' });
    return s?.state === 'denied';
  } catch { return false; }
}

const norm = (s) => s.normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/đ/gi, 'dj').toLowerCase();

function paintList() {
  const q = norm(input.value.trim());
  const lang = getLang();
  const rows = cities
    .filter((c) => !q || norm(c.name).includes(q) || c.name_cyrl.toLowerCase().includes(input.value.trim().toLowerCase()))
    .sort((a, b) => cityLabel(a, lang).localeCompare(cityLabel(b, lang), lang === 'sr-Cyrl' ? 'sr-Cyrl' : 'sr-Latn'));
  listEl.replaceChildren(...rows.map((c) => {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'city-row';
    b.textContent = cityLabel(c);
    if (picked && city?.id === c.id) b.setAttribute('aria-current', 'true');
    b.addEventListener('click', () => { dlg.close(); track('city_picked', c.id); setCity(c); });
    const li = document.createElement('li');
    li.append(b);
    return li;
  }));
  statusEl.textContent = rows.length ? t('city.count', { n: rows.length }) : t('city.none');
}

function buildDialog() {
  dlg = document.createElement('dialog');
  dlg.id = 'city-dlg';
  dlg.className = 'city-dlg';
  dlg.setAttribute('aria-labelledby', 'city-title');
  const h = Object.assign(document.createElement('h2'), { id: 'city-title' });
  input = Object.assign(document.createElement('input'), { type: 'search', id: 'city-q', autocomplete: 'off', spellcheck: false });
  const lab = Object.assign(document.createElement('label'), { htmlFor: 'city-q' });
  const useBtn = Object.assign(document.createElement('button'), { type: 'button', className: 'primary city-use' });
  geoMsg = Object.assign(document.createElement('p'), { className: 'err city-err' });
  geoMsg.setAttribute('role', 'alert');
  statusEl = Object.assign(document.createElement('p'), { className: 'city-status' });
  statusEl.setAttribute('role', 'status');
  listEl = Object.assign(document.createElement('ul'), { className: 'city-list' });
  const close = Object.assign(document.createElement('button'), { type: 'button' });
  const row = Object.assign(document.createElement('div'), { className: 'row' });
  row.append(close);
  dlg.append(h, useBtn, geoMsg, lab, input, statusEl, listEl, row);
  document.body.append(dlg);

  const text = () => {
    h.textContent = t('city.title');
    lab.textContent = t('city.search');
    useBtn.textContent = t('city.use_device');
    close.textContent = t('close');
  };
  dlg._text = text;
  text();

  input.addEventListener('input', paintList);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); listEl.querySelector('button')?.focus(); }
  });
  listEl.addEventListener('keydown', (e) => {
    const bs = [...listEl.querySelectorAll('button')];
    const i = bs.indexOf(document.activeElement);
    if (e.key === 'ArrowDown') { e.preventDefault(); bs[Math.min(i + 1, bs.length - 1)]?.focus(); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); if (i <= 0) input.focus(); else bs[i - 1].focus(); }
  });
  close.addEventListener('click', () => dlg.close());
  useBtn.addEventListener('click', async () => {
    geoMsg.textContent = '';
    useBtn.disabled = true;
    const pt = await askDevice();
    useBtn.disabled = false;
    if (pt) { dlg.close(); setDevice(pt); } else geoMsg.textContent = t('city.device_failed');
  });
  document.addEventListener('langchange', () => { text(); paintList(); });
}

function showPicker() {
  geoMsg.textContent = '';
  input.value = '';
  paintList();
  if (!dlg.open) dlg.showModal();
  input.focus();
}

// Story 098: a tap on the area line adds one history entry; the picker that opens by itself (first visit) adds none.
export function openPicker({ tap = false } = {}) {
  if (!dlg) buildDialog();
  const was = dlg.open;
  showPicker();
  if (!was) trackDialog(dlg, { entry: tap === true, reopen: showPicker });
}

// Starts the flow: saved city > denied permission goes to the picker > ask the device once > picker on failure.
// Story 091: the question (device or picker) comes only when the visitor is on the home (map/list), never over a post opened
// from a link. A saved city is applied at once either way.
export async function initLocation(cb) {
  onChange = cb;
  await loadCities();
  let saved = null;
  try { saved = localStorage.getItem(KEY); } catch { /* ignore */ }
  // Story 075: the city pages link to /?city=beograd. A known id from the address is used for this visit only (the saved
  // city is not overwritten) and is then dropped from the address, like `new`.
  const q = new URLSearchParams(location.search);
  const asked = q.get('city');
  if (asked !== null) {
    q.delete('city');
    const rest = q.toString();
    history.replaceState(history.state, '', `${location.pathname}${rest ? `?${rest}` : ''}${location.hash}`);
  }
  const visit = cities.find((x) => x.id === asked);
  if (visit) { setCity(visit, false); return; }
  const c = cities.find((x) => x.id === saved);
  if (c) { setCity(c); return; }
  whenHome(async () => {
    if (await denied()) { openPicker(); return; }
    const pt = await askDevice();
    if (pt) setDevice(pt); else openPicker();
  });
}

// On a cold deep link (#/p/...) nothing is asked until the user reaches the home. The router fires 'gjm:route' also for
// a history entry replaced without a hashchange (the "Nazad" of a deep link).
const atHome = () => /^#?$/.test(location.hash);
function whenHome(run) {
  if (atHome()) { run(); return; }
  const onRoute = () => {
    if (city || device) { stop(); return; }
    if (atHome()) { stop(); run(); }
  };
  const stop = () => { window.removeEventListener('hashchange', onRoute); window.removeEventListener('gjm:route', onRoute); };
  window.addEventListener('hashchange', onRoute);
  window.addEventListener('gjm:route', onRoute);
}
