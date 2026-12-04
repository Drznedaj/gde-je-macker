// Home location (story 036). The device point lives in memory only: never stored, logged or sent.
// Only a picked city id goes to localStorage. No external geocoding: the city comes from data/cities.json.
import { t, getLang } from './i18n.js';
import { distanceKm } from './markers.js';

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

// Basemap kinds that count as a real neighbourhood; OSM micro-names (locality, hamlet, isolated_dwelling) are dropped.
const HOODS = new Set(['neighbourhood', 'suburb', 'quarter', 'macrohood']);
const HOOD_KM = 1.5;
const CITY_KM = 30;

/**
 * Pure: the area text for a post point. Nearest city from `list` (within 30 km, else '' so the caller falls back),
 * with a real neighbourhood in front ("Vračar, Beograd") when `places` has one within 1.5 km. Never a micro-place label.
 */
export function areaName(pt, list, places = [], lang = 'sr-Latn') {
  const c = nearestCity(pt, list);
  if (!c || distanceKm(pt, c) > CITY_KM) return '';
  const city = cityLabel(c, lang);
  let hood = '';
  let bd = HOOD_KM;
  for (const pl of places) {
    if (!HOODS.has(pl.kind_detail) && !HOODS.has(pl.kind)) continue;
    const d = distanceKm(pt, pl);
    if (d < bd && pl.name && pl.name !== city) { bd = d; hood = pl.name; }
  }
  return hood ? `${hood}, ${city}` : city;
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

function setCity(c) {
  device = null;
  city = c;
  picked = true;
  try { localStorage.setItem(KEY, c.id); } catch { /* ignore */ }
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
    b.addEventListener('click', () => { dlg.close(); setCity(c); });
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

export function openPicker() {
  if (!dlg) buildDialog();
  geoMsg.textContent = '';
  input.value = '';
  paintList();
  if (!dlg.open) dlg.showModal();
  input.focus();
}

// Starts the flow: saved city > denied permission goes to the picker > ask the device once > picker on failure.
export async function initLocation(cb) {
  onChange = cb;
  await loadCities();
  let saved = null;
  try { saved = localStorage.getItem(KEY); } catch { /* ignore */ }
  const c = cities.find((x) => x.id === saved);
  if (c) { setCity(c); return; }
  if (await denied()) { openWhenHome(); return; }
  const pt = await askDevice();
  if (pt) setDevice(pt); else openWhenHome();
}

// The picker opens only over the home (map/list). On a cold deep link (#/p/...) it waits until the user reaches the home.
const atHome = () => /^#?$/.test(location.hash);
function openWhenHome() {
  if (atHome()) { openPicker(); return; }
  const onHash = () => {
    if (city || device) { window.removeEventListener('hashchange', onHash); return; }
    if (atHome()) { window.removeEventListener('hashchange', onHash); openPicker(); }
  };
  window.addEventListener('hashchange', onHash);
}
