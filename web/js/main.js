import { BRAND, MAP, SERBIA_BOX, DEBOUNCE_MS, DEFAULT_RADIUS_KM } from './config.js';
import { listPosts, getPost, listReunited, MOCK } from './api.js';
import { initPostForm, isPicking, presetKind } from './postform.js';
import { attachLabels, buildBasemapStyle, loadStyleSpec, loadKosovoNames } from './basemap.js';
import { initPostPage } from './post.js';
import { initRouter, openPostRoute, closeRoute, closePosterRoute } from './router.js';
import { initPoster } from './poster.js';
import { initSheet } from './sheet.js';
import { initMarkers, photoNode, relTime, distanceKm, fmtDistance } from './markers.js';
import { initI18n, setLang, getLang, t, apply, formatDate } from './i18n.js';
import { initAlerts } from './alerts.js';
import { initStats, track } from './stats.js';
import { initLocation, setDevice, openPicker, origin, currentCity, cityLabel, areaName, cityList, loadCities } from './location.js';

const $ = (id) => document.getElementById(id);
const el = (tag, props = {}, ...kids) => {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids.filter((k) => k != null));
  return e;
};

let map;
let styleSpec = null;
let labels = null;
let posts = [];
let markers = null;
let selectedId = null;
let timer;
let controller;

const abs = (rel) => new URL(rel, document.baseURI).href;

// Returns the absolute tiles URL, or '' when the file is missing (dev: tiles not built yet).
async function probeTiles() {
  if (!MAP.pmtilesUrl) return '';
  const url = abs(MAP.pmtilesUrl);
  try {
    const r = await fetch(url, { method: 'HEAD' });
    return r.ok ? url : '';
  } catch { return ''; }
}

async function initMap() {
  const tilesUrl = await probeTiles();
  if (tilesUrl) {
    maplibregl.addProtocol('pmtiles', new pmtiles.Protocol().tile);
    try { styleSpec = await loadStyleSpec(abs(MAP.styleUrl)); } catch { /* falls back to a blank background */ }
  }
  const glyphs = abs(MAP.glyphsUrl.slice(0, MAP.glyphsUrl.indexOf('{'))) + MAP.glyphsUrl.slice(MAP.glyphsUrl.indexOf('{'));
  map = new maplibregl.Map({
    container: 'map',
    style: buildBasemapStyle({ glyphs, tilesUrl, lang: getLang(), spec: styleSpec, bordersUrl: abs(MAP.bordersUrl) }),
    // All of Serbia until a location is known (story 036).
    bounds: [[SERBIA_BOX.west, SERBIA_BOX.south], [SERBIA_BOX.east, SERBIA_BOX.north]], fitBoundsOptions: { padding: 8 },
    maxBounds: MAP.maxBounds,
    attributionControl: { customAttribution: MAP.attribution },
    locale: { 'GeolocateControl.FindMyLocation': t('locate'), 'GeolocateControl.LocationNotAvailable': t('locate.unavailable') },
  });
  if (tilesUrl && styleSpec) {
    labels = attachLabels(map, styleSpec, getLang);
    // Not awaited: the map renders at once; Kosovo labels stay hidden until the names are here (story 068).
    loadKosovoNames(abs(MAP.kosovoNamesUrl)).then((names) => { if (names) labels.setKosovo(names); });
  }
  if (!tilesUrl) {
    const msg = el('p', { className: 'map-msg', role: 'status' });
    msg.dataset.i18n = 'map.no_tiles';
    msg.textContent = t('map.no_tiles');
    map.getContainer().append(msg);
  }
  map.addControl(new maplibregl.NavigationControl({ showCompass: false }), 'top-right');
  const geo = new maplibregl.GeolocateControl({ fitBoundsOptions: { maxZoom: 14 } });
  geo.on('geolocate', (e) => setDevice({ lat: e.coords.latitude, lon: e.coords.longitude }, true));
  map.addControl(geo, 'top-right');
  map.on('load', () => {
    mapLoadedOnce = true;
    markers = initMarkers(map, { onOpen: (id, o) => select(id, o) });
    map.on('idle', paintWhere); // place labels arrive with the tiles, after the first render
    load();
  });
  map.on('moveend', scheduleLoad);
}

function scheduleLoad() {
  clearTimeout(timer);
  timer = setTimeout(load, DEBOUNCE_MS);
}

async function load() {
  if (postOpen) return; // the list stays as it was while a post page is open (back restores it)
  controller?.abort();
  controller = new AbortController();
  if (!map) return;
  const b = map.getBounds();
  const q = {
    bbox: [b.getWest(), b.getSouth(), b.getEast(), b.getNorth()].map((n) => +n.toFixed(5)),
    kind: apiKind(),
    species: chipSpecies(),
    sinceDays: chips.days7 ? 7 : undefined,
  };
  $('status').textContent = t('loading');
  try {
    posts = await listPosts(q, controller.signal);
  } catch (err) {
    if (err.name === 'AbortError') return;
    posts = [];
    $('status').textContent = t('error');
    render();
    return;
  }
  render();
  if (pendingScroll != null) { $('list-panel').scrollTop = pendingScroll; pendingScroll = null; }
}

// Posts after the kind chips: the map and the list both draw exactly this set.
const visiblePosts = () => posts.filter((p) => listKinds().includes(p.kind));

function render() {
  const shown = visiblePosts();
  markers?.setPosts(shown);
  const list = $('list');
  list.replaceChildren();
  if (shown.length) $('status').textContent = t('count', { n: shown.length });
  else if ($('status').textContent !== t('error')) $('status').textContent = t('empty');
  for (const p of shown) {
    const photo = p.photos?.[0];
    const thumb = photoNode(p, 'thumb');
    thumb.setAttribute('role', 'img');
    thumb.setAttribute('aria-label', photo ? photoAlt(p) : t('no_photo'));
    const desc = (p.description ?? '').replace(/\s+/g, ' ').trim();
    const what = [t('species.' + p.species), p.breed, desc.length > 30 ? `${desc.slice(0, 30).trimEnd()}…` : desc].filter(Boolean).join(' · ');
    const where = el('small', { className: 'where' });
    where.dataset.lon = p.last_seen_point.lon;
    where.dataset.lat = p.last_seen_point.lat;
    const btn = el('button', { className: 'item', type: 'button' }, thumb,
      el('span', { className: 'body' },
        el('span', { className: 'head' }, el('b', {}, p.name || t('unnamed')), el('span', { className: `tag ${p.kind}` }, t('kind.' + p.kind))),
        el('small', { className: 'what' }, what),
        el('small', { className: 'chipped' }, `${t('chipped')}: ${t('chipped.' + (p.chipped ?? 'unknown'))}`), where));
    btn.dataset.kind = p.kind;
    btn.dataset.id = p.id;
    btn.addEventListener('click', () => {
      sheet?.set('peek');
      openPost(p.id); // saves list scroll and map view first
      map.easeTo({ center: [p.last_seen_point.lon, p.last_seen_point.lat], zoom: Math.max(map.getZoom(), 15) });
    });
    list.append(el('li', {}, btn));
  }
  paintSelected();
  paintWhere();
}

// "Beograd · pre 2 sata · 1,2 km": area is the nearest city from cities.json,
// distance only once a location is known (device this session, or a picked city). Stored nowhere.
function paintWhere() {
  if (!cityList().length) loadCities().then((l) => { if (l.length) paintWhere(); });
  for (const w of $('list').querySelectorAll('.where')) {
    const pt = { lat: +w.dataset.lat, lon: +w.dataset.lon };
    const p = posts.find((x) => x.id === w.closest('button').dataset.id);
    const parts = [areaName(pt, cityList(), getLang()), p ? relTime(p.last_seen_at, getLang()) : ''];
    const from = origin();
    if (from) parts.push(fmtDistance(distanceKm(from, pt), getLang()));
    w.textContent = parts.filter(Boolean).join(' · ');
  }
}

function select(id, { fromMap = false } = {}) {
  selectedId = id;
  paintSelected();
  if (fromMap) {
    $('list').querySelector(`button.item[data-id="${CSS.escape(id)}"]`)?.scrollIntoView({ block: 'nearest', behavior: matchMedia('(prefers-reduced-motion:reduce)').matches ? 'auto' : 'smooth' });
    openPost(id);
  }
}
function paintSelected() {
  markers?.select(selectedId);
  for (const b of $('list').querySelectorAll('button.item')) b.setAttribute('aria-current', String(b.dataset.id === selectedId));
}

const photoAlt = (p) => t('photo.alt', { kind: t('kind.' + p.kind), species: t('species.' + p.species), date: formatDate(p.last_seen_at) });
// ---- Post page (story 031): #/p/{id} replaces the old modal ----
let postPage = null;
let poster = null;
let postShownId = null; // id of the post page currently painted (the poster sits on top of it)
let postOpen = false;
let listScroll = 0;
let opener = null;
let prevView = null;
let routeSeq = 0; // bumped on every route change; async work from an older route must not show the page
let mapLoadedOnce = false;
let pendingScroll = null;
const openPost = (id) => { if (!isPicking()) { opener = id; openPostRoute(id); } };
document.addEventListener('openpost', (e) => openPost(e.detail)); // chip-match links from the manage view

async function onRoute(r) {
  const mine = ++routeSeq;
  if (!r) {
    if (!postOpen) return;
    postOpen = false;
    poster.hide();
    postShownId = null;
    postPage.hide();
    document.body.classList.remove('post-open');
    selectedId = null;
    paintSelected();
    $('list-panel').scrollTop = listScroll;
    pendingScroll = listScroll;
    if (map && prevView) map.jumpTo(prevView); // moveend reloads the same area, then the scroll is restored again
    prevView = null;
    document.querySelector(`button.item[data-id="${CSS.escape(opener ?? '')}"]`)?.focus({ preventScroll: true });
    return;
  }
  if (!postOpen) {
    listScroll = $('list-panel').scrollTop;
    prevView = map ? { center: map.getCenter(), zoom: map.getZoom() } : null;
  }
  postOpen = true;
  document.body.classList.add('post-open');
  document.documentElement.style.setProperty('--chrome-h', `${document.querySelector('.chrome').offsetHeight}px`);
  select(r.id);
  // Only a deep link before the first map load waits (a later 'load' never fires, so waiting then would stall 3 s and reopen a closed page).
  if (map && !mapLoadedOnce) await Promise.race([new Promise((ok) => map.once('load', ok)), new Promise((ok) => setTimeout(ok, 3000))]);
  if (mine !== routeSeq || !postOpen) return;
  if (postShownId === r.id) { // poster <-> post page of the same post: keep the page, just toggle the poster
    if (r.poster) await poster.open(r.id);
    else { poster.hide(); document.querySelector('.pp-poster')?.focus({ preventScroll: true }); }
    return;
  }
  poster.hide();
  const p = await postPage.open(r.id);
  if (mine !== routeSeq || !postOpen) return;
  postShownId = p ? r.id : null;
  if (p) track('post_opened');
  if (r.poster && p) await poster.open(r.id);
  // Deep link to a post outside the current view: bring the map to it.
  if (p && map && !map.getBounds().contains([p.last_seen_point.lon, p.last_seen_point.lat])) map.jumpTo({ center: [p.last_seen_point.lon, p.last_seen_point.lat], zoom: 15 });
}

// "We helped them get found": photo + name only, opened from a button above the list. Not on the map.
const KEPT_PAGE = 24;
function initReunited() {
  const dlg = el('dialog', { id: 'reunited-dlg' });
  dlg.setAttribute('aria-labelledby', 'ru-title');
  document.body.append(dlg);
  const open = el('button', { type: 'button', id: 'open-reunited', className: 'reunited-open' });
  open.dataset.i18n = 'reunited.open';
  open.textContent = t('reunited.open');
  $('list-panel').prepend(open);
  let offset = 0;
  const grid = el('ul', { className: 'kept' });
  const msg = el('p', { role: 'status' });
  const more = el('button', { type: 'button', hidden: true }, t('reunited.more'));
  const loadPage = async () => {
    try {
      const page = await listReunited({ limit: KEPT_PAGE, offset });
      offset += page.length;
      for (const k of page) {
        grid.append(el('li', {}, el('img', { src: k.photo, alt: k.name, loading: 'lazy' }), el('b', {}, k.name)));
      }
      more.hidden = page.length < KEPT_PAGE;
      msg.textContent = grid.children.length ? '' : t('reunited.empty');
    } catch { msg.textContent = t('reunited.err'); }
  };
  more.addEventListener('click', loadPage);
  const show = () => {
    offset = 0; grid.replaceChildren();
    const close = el('button', { type: 'button' }, t('close'));
    close.addEventListener('click', () => dlg.close());
    more.textContent = t('reunited.more');
    dlg.replaceChildren(el('h2', { id: 'ru-title' }, t('reunited.title')), grid, msg, el('div', { className: 'row' }, more, close));
    if (!dlg.open) dlg.showModal();
    loadPage();
  };
  open.addEventListener('click', show);
  document.addEventListener('langchange', () => { if (dlg.open) show(); });
}

// Filter chips. Kind chips default to lost-only (story 027) for the map and the sheet alike. ?kind=&species=&days= in the URL seeds the chips.
const urlParams = new URLSearchParams(location.search);
const chips = { lost: true, found: false, dog: false, cat: false, days7: false };
if (urlParams.has('kind')) { chips.lost = urlParams.get('kind') !== 'found'; chips.found = urlParams.get('kind') !== 'lost'; }
if (urlParams.has('species')) { chips.dog = urlParams.get('species') === 'dog'; chips.cat = urlParams.get('species') === 'cat'; }
if (urlParams.get('days') === '7') chips.days7 = true;
// None or both pressed means "all" within a group.
const pick = (a, b) => (chips[a] === chips[b] ? undefined : chips[a] ? a : b);
const chipSpecies = () => pick('dog', 'cat');
const apiKind = () => pick('lost', 'found');
// Kind chips always match the map: at least one is on, both on means both kinds.
const listKinds = () => ['lost', 'found'].filter((k) => chips[k]);
let sheet = null;

const LANG_BTN = { 'sr-Latn': ['SR', 'Srpski (lat)'], 'sr-Cyrl': ['СР', 'Српски (ћир)'], en: ['EN', 'English'] };
const LANG_ORDER = ['sr-Latn', 'sr-Cyrl', 'en'];
function paintLangBtn() {
  const [short, name] = LANG_BTN[getLang()];
  $('lang-btn').textContent = short;
  $('lang-btn').setAttribute('aria-label', t('lang.current', { name }));
}

// MapLibre sets the locate button's text once at creation, so refresh it when the language changes.
function paintLocate() {
  const b = document.querySelector('.maplibregl-ctrl-geolocate');
  if (!b) return;
  b.title = t('locate');
  b.setAttribute('aria-label', t('locate'));
}

// Search bar line: "<City> · 5 km oko vas", or "Izaberite grad" until a location is known. Tapping it opens the city picker.
function paintArea() {
  const c = currentCity();
  const btn = $('area-btn');
  btn.textContent = c ? t('area.line', { city: cityLabel(c), n: DEFAULT_RADIUS_KM }) : t('area.pick');
  btn.setAttribute('aria-label', `${btn.textContent}. ${t('area.change')}`);
}

function onLocation({ quiet }) {
  const o = origin();
  if (o && !quiet && map) map.jumpTo({ center: [o.lon, o.lat], zoom: 12 });
  paintArea();
  render();
}

function applyBrand() {
  const name = BRAND.appName[getLang()] ?? BRAND.appName.en;
  document.title = BRAND.title[getLang()] ?? BRAND.title.en;
  $('brand').textContent = name;
}

function init() {
  initStats();
  applyBrand();
  $('mock-badge').hidden = !MOCK;
  paintLangBtn();
  // The tagline slot becomes the location button.
  const area = $('area');
  delete area.dataset.i18n;
  area.replaceChildren(el('button', { type: 'button', id: 'area-btn', className: 'area-btn' }));
  $('area-btn').setAttribute('aria-haspopup', 'dialog');
  $('area-btn').addEventListener('click', openPicker);
  paintArea();
  $('lang-btn').addEventListener('click', () => setLang(LANG_ORDER[(LANG_ORDER.indexOf(getLang()) + 1) % LANG_ORDER.length]));
  document.addEventListener('langchange', () => {
    apply(); applyBrand(); paintLangBtn(); paintArea(); render(); paintLocate();
    labels?.update();
  });
  for (const b of document.querySelectorAll('.chip')) {
    const key = b.dataset.chip;
    b.setAttribute('aria-pressed', String(chips[key]));
    b.addEventListener('click', () => {
      track('filter_used');
      chips[key] = !chips[key];
      if (!chips.lost && !chips.found) chips.lost = chips.found = true; // turning the last kind off means "both"
      for (const c of document.querySelectorAll('.chip')) c.setAttribute('aria-pressed', String(chips[c.dataset.chip]));
      load();
    });
  }
  // Bottom actions open the post form preset to lost or found.
  for (const [id, kind] of [['act-lost', 'lost'], ['act-found', 'found']]) {
    $(id).addEventListener('click', () => {
      presetKind($('post-form'), kind);
      $('new-post').click();
    });
  }
  // The pin picker "clicks" the old map tab: show the map by collapsing the sheet.
  $('tab-map').addEventListener('click', () => sheet?.set('peek'));
  sheet = initSheet({
    sheet: $('sheet'), grab: $('sheet-grab'), closeBtn: $('sheet-close'),
    actions: document.querySelector('.actions'), chrome: document.querySelector('.chrome'),
    wide: matchMedia('(min-width:768px)'),
  });
  postPage = initPostPage({
    getMap: () => map,
    find: async (id) => posts.find((x) => x.id === id) ?? (await getPost(id)),
    onClose: closeRoute,
  });
  poster = initPoster({
    getMap: () => map,
    find: async (id) => posts.find((x) => x.id === id) ?? (await getPost(id)),
    onClose: (id) => closePosterRoute(id),
  });
  initMap().then(() => { initLocation(onLocation); initRouter(onRoute); });
  initReunited();
  initAlerts({ before: $('lang-btn'), getMap: () => map });
  initPostForm({ getMap: () => map, onChanged: () => load() });
}

await initI18n();
init();
