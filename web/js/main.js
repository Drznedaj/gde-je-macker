import { BRAND, MAP, SERBIA_BOX, DEBOUNCE_MS, DEFAULT_RADIUS_KM } from './config.js';
import { listPosts, getPost, listReunited, MOCK } from './api.js';
import { initPostForm, isPicking, presetKind, openPostForm } from './postform.js';
import { attachLabels, buildBasemapStyle, loadStyleSpec, loadKosovoNames } from './basemap.js';
import { initPostPage } from './post.js';
import { initRouter, openPostRoute, closeRoute, closePosterRoute, parseRoute } from './router.js';
import { initPoster } from './poster.js';
import { initSheet } from './sheet.js';
import { initMarkers, photoNode, relTime, distanceKm, fmtDistance } from './markers.js';
import { initI18n, setLang, getLang, t, tn, apply, formatDate } from './i18n.js';
import { initAlerts, inAppBrowser } from './alerts.js';
import { chipsFromParams, toggleChip, apiKind as apiKindOf, chipSpecies as chipSpeciesOf, listKinds as listKindsOf } from './chips.js';
import { initStats, track } from './stats.js';
import { stripTracking, postFromSearch } from './inapp.js';
import { createRouteFlow } from './routeflow.js';
import { createEmptyList, otherKind } from './emptylist.js';
import { trackDialog } from './history.js';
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

const loadScript = (src) => new Promise((ok, fail) => {
  const s = document.createElement('script');
  s.src = src;
  s.onload = ok;
  s.onerror = () => fail(new Error(`cannot load ${src}`));
  document.head.append(s);
});

async function initMap() {
  // Loaded here, not with blocking tags in index.html: the post is fetched and shown meanwhile (story 091).
  await Promise.all([loadScript('vendor/maplibre-gl.js'), loadScript('vendor/pmtiles.js')]);
  const tilesUrl = await probeTiles();
  if (tilesUrl) {
    maplibregl.addProtocol('pmtiles', new pmtiles.Protocol().tile);
    try { styleSpec = await loadStyleSpec(abs(MAP.styleUrl)); } catch { /* falls back to a blank background */ }
  }
  const glyphs = abs(MAP.glyphsUrl.slice(0, MAP.glyphsUrl.indexOf('{'))) + MAP.glyphsUrl.slice(MAP.glyphsUrl.indexOf('{'));
  // The first view is the chosen place when it is known, else all of Serbia (story 036). Nothing moves the map at 'load' (story 109).
  const o0 = origin();
  const firstView = o0
    ? { center: [o0.lon, o0.lat], zoom: 12 }
    : { bounds: [[SERBIA_BOX.west, SERBIA_BOX.south], [SERBIA_BOX.east, SERBIA_BOX.north]], fitBoundsOptions: { padding: 8 } };
  map = new maplibregl.Map({
    container: 'map',
    style: buildBasemapStyle({ glyphs, tilesUrl, lang: getLang(), spec: styleSpec, bordersUrl: abs(MAP.bordersUrl) }),
    ...firstView,
    maxBounds: MAP.maxBounds,
    attributionControl: { compact: false, customAttribution: MAP.attribution }, // story 110: a line of text, not the "i" button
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
  // The style is there (tiles may still be coming): the form's map can copy it now.
  map.once('style.load', () => { styleReady = true; document.dispatchEvent(new CustomEvent('mapstate')); });
  map.on('load', () => {
    mapLoadedOnce = true;
    setMapState('ready');
    mapLine(null);
    flow.mapLoaded(); // a post opened before the map was ready: move the map to it (only if its page is still open)
    postPage?.mapReady(); // the small map on the post page fills in now, in the box it already has
    markers = initMarkers(map, { onOpen: (id, o) => select(id, o) });
    map.on('idle', paintWhere); // place labels arrive with the tiles, after the first render
    load();
  });
  map.on('moveend', scheduleLoad);
}

// What the list asks for: the map's view, or (no map yet) the chosen place with the default radius, or all of Serbia.
function searchBox() {
  if (map && mapLoadedOnce) {
    const b = map.getBounds();
    return [b.getWest(), b.getSouth(), b.getEast(), b.getNorth()].map((n) => +n.toFixed(5));
  }
  const o = origin();
  if (!o) return [SERBIA_BOX.west, SERBIA_BOX.south, SERBIA_BOX.east, SERBIA_BOX.north];
  const dLat = DEFAULT_RADIUS_KM / 111;
  const dLon = DEFAULT_RADIUS_KM / (111 * Math.cos((o.lat * Math.PI) / 180));
  return [o.lon - dLon, o.lat - dLat, o.lon + dLon, o.lat + dLat].map((n) => +n.toFixed(5));
}

// Story 109: 'loading' until the library and the style are there, then 'ready', or 'failed' (blocked, no WebGL).
let mapState = 'loading';
let listState = 'loading'; // 'loading' | 'error' | 'answered'
function setMapState(s) {
  mapState = s;
  document.dispatchEvent(new CustomEvent('mapstate'));
}
let styleReady = false;
// One line in the free part of the map: "loading" when the map is late for more than a moment, "unavailable" when it is not coming.
function mapLine(key) {
  let msg = $('map').querySelector('.map-msg.map-off');
  if (!key) { msg?.remove(); return; }
  if (!msg) {
    msg = el('p', { className: 'map-msg map-off', role: 'status' });
    $('map').append(msg);
  }
  msg.dataset.i18n = key;
  msg.textContent = t(key);
}
function mapFailed() {
  if (mapState === 'ready') return;
  setMapState('failed');
  mapLine('map.unavailable');
}
setTimeout(() => { if (mapState === 'loading') mapLine('wiz.map_loading'); }, 1200);

function scheduleLoad() {
  clearTimeout(timer);
  timer = setTimeout(load, DEBOUNCE_MS);
}

async function load() {
  // The list stays as it was while a post page is open (back restores it); a cold open of a post link has no list yet, so it loads behind the page.
  if (flow.isOpen() && listState === 'answered') return;
  controller?.abort();
  controller = new AbortController();
  const q = {
    bbox: searchBox(),
    kind: apiKind(),
    species: chipSpecies(),
    sinceDays: chips.days7 ? 7 : undefined,
  };
  listState = 'loading';
  $('status').textContent = t('loading');
  emptyList().cancel(); // what is on screen stays; an open question about nearby pets is dropped (story 114)
  try {
    posts = await listPosts(q, controller.signal);
  } catch (err) {
    if (err.name === 'AbortError') return;
    posts = [];
    focusFirst = false;
    listState = 'error';
    render();
    return;
  }
  listState = 'answered';
  render();
  if (focusFirst) { focusFirst = false; $('list').querySelector('button.item')?.focus(); }
  if (pendingScroll != null) { $('list-panel').scrollTop = pendingScroll; pendingScroll = null; }
}

// Posts after the kind chips: the map and the list both draw exactly this set.
const visiblePosts = () => posts.filter((p) => listKinds().includes(p.kind));

function render() {
  const shown = visiblePosts();
  markers?.setPosts(shown);
  const list = $('list');
  list.replaceChildren();
  // "No posts" only once the server has answered with an empty list (story 109).
  if (listState === 'error') $('status').textContent = t('error');
  else if (listState === 'loading') $('status').textContent = t('loading');
  else $('status').textContent = shown.length ? tn('count', shown.length) : t('empty');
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
      if (mapLoadedOnce) map.easeTo({ center: [p.last_seen_point.lon, p.last_seen_point.lat], zoom: Math.max(map.getZoom(), 15) });
    });
    list.append(el('li', {}, btn));
  }
  paintSelected();
  paintWhere();
  paintEmptyExtras(shown.length);
}

// Story 114: under "No posts in this area" only: a line about the other kind nearby, and an example card. Not while the answer is coming (it stays as it is).
let emptyExtras = null;
const emptyList = () => emptyExtras ??= createEmptyList({
  host: $('empty-extra'), t, tn, el,
  count: async (kind, signal) => (await listPosts({ bbox: searchBox(), kind, species: chipSpecies(), sinceDays: chips.days7 ? 7 : undefined }, signal)).length,
  onShow: (kind) => { focusFirst = true; document.querySelector(`.chip[data-chip="${kind}"]`)?.click(); },
});
let focusFirst = false;
function paintEmptyExtras(shownCount) {
  if (listState === 'loading') return;
  const host = $('empty-extra');
  if (listState === 'answered' && !shownCount) {
    if (host.parentNode.firstElementChild !== host) $('list-panel').prepend(host); // above "Pomogli smo...": the screen order is the document order
    emptyList().show({ other: otherKind(chips), q: { bbox: searchBox(), species: chipSpecies(), days7: chips.days7 }, l: getLang() });
  } else {
    emptyList().hide();
    if (host.previousElementSibling !== $('list')) $('list').after(host);
  }
  sheet?.refresh();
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
let listScroll = 0;
let opener = null;
let prevView = null;
let mapLoadedOnce = false;
let pendingScroll = null;
const openPost = (id) => { if (!isPicking()) { opener = id; openPostRoute(id); } };
document.addEventListener('openpost', (e) => openPost(e.detail)); // chip-match links from the manage view

// Story 091: a cold open of a post link starts with the post skeleton (index.html, decided in boot.js before the first paint).
// The route starts without the map and the post is fetched at once; the home parts stay hidden until the post is shown.
const dropBootSkeleton = () => document.getElementById('boot-skel')?.remove(); // the post page paints the same skeleton itself
const bootDone = () => { dropBootSkeleton(); document.documentElement.classList.remove('boot-post'); };

// The post asked for by the first address, fetched before the app's other code is ready; used once.
let early = null;
function startEarlyFetch() {
  const hash = postFromSearch(location.pathname, location.search, location.hash) ?? location.hash;
  const r = parseRoute(hash.includes('#') ? hash.slice(hash.indexOf('#')) : hash);
  if (!r?.id) return;
  const promise = getPost(r.id);
  promise.catch(() => {}); // the page that asked for it reports the failure
  early = { id: r.id, promise };
}
function findPost(id) {
  const fromList = posts.find((x) => x.id === id);
  if (fromList) return fromList;
  if (early?.id === id) { const e = early; early = null; return e.promise; }
  return getPost(id);
}

const flow = createRouteFlow({
  get postPage() { return postPage; },
  get poster() { return poster; },
  getMap: () => map,
  mapReady: () => mapLoadedOnce,
  onEnter(id) {
    listScroll = $('list-panel').scrollTop;
    prevView = map && mapLoadedOnce ? { center: map.getCenter(), zoom: map.getZoom() } : null;
    document.body.classList.add('post-open');
    document.documentElement.style.setProperty('--chrome-h', `${document.querySelector('.chrome').offsetHeight}px`);
    select(id);
  },
  onOpening: dropBootSkeleton,
  bootDone,
  onShown: () => track('post_opened'),
  onPosterClosed: () => document.querySelector('.pp-poster')?.focus({ preventScroll: true }),
  onLeave() {
    document.body.classList.remove('post-open');
    selectedId = null;
    paintSelected();
    $('list-panel').scrollTop = listScroll;
    pendingScroll = listScroll;
    if (map && mapLoadedOnce && prevView) map.jumpTo(prevView); // moveend reloads the same area, then the scroll is restored again
    scheduleLoad(); // the posts were not loaded while the post page was open (also when the map never moved, or is not there)
    prevView = null;
    document.querySelector(`button.item[data-id="${CSS.escape(opener ?? '')}"]`)?.focus({ preventScroll: true });
  },
});
const onRoute = flow.onRoute;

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
  const show = (again = false) => {
    offset = 0; grid.replaceChildren();
    const close = el('button', { type: 'button' }, t('close'));
    close.addEventListener('click', () => dlg.close());
    more.textContent = t('reunited.more');
    dlg.replaceChildren(el('h2', { id: 'ru-title' }, t('reunited.title')), grid, msg, el('div', { className: 'row' }, more, close));
    const was = dlg.open;
    if (!was) dlg.showModal();
    if (!was && !again) trackDialog(dlg, { reopen: () => show(true) }); // story 098: one history entry per tap
    loadPage();
  };
  open.addEventListener('click', () => show());
  document.addEventListener('langchange', () => { if (dlg.open) show(); });
}

// Filter chips. Kind chips default to lost-only (story 027) for the map and the sheet alike. ?kind=&species=&days= in the URL seeds the chips.
const urlParams = new URLSearchParams(location.search);
// Each chip switches only itself and all may be off; none or both on in a group means no filter (rules in chips.js).
const chips = chipsFromParams(urlParams);
const chipSpecies = () => chipSpeciesOf(chips);
const apiKind = () => apiKindOf(chips);
const listKinds = () => listKindsOf(chips);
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
  if (!mapLoadedOnce) load(); // no map yet (late, or none at all): the list follows the chosen place
}

function applyBrand() {
  const name = BRAND.appName[getLang()] ?? BRAND.appName.en;
  document.title = BRAND.title[getLang()] ?? BRAND.title.en;
  $('brand').textContent = name;
}

function init() {
  initStats();
  // Story 077: the source is read; keep it out of a saved page, but not inside a built-in browser (its "open in browser" link needs it).
  if (!inAppBrowser()) {
    const clean = stripTracking(location.search);
    if (clean !== location.search) history.replaceState(history.state, '', `${location.pathname}${clean}${location.hash}`);
  }
  applyBrand();
  $('mock-badge').hidden = !MOCK;
  paintLangBtn();
  // The tagline slot becomes the location button.
  const area = $('area');
  delete area.dataset.i18n;
  area.replaceChildren(el('button', { type: 'button', id: 'area-btn', className: 'area-btn' }));
  $('area-btn').setAttribute('aria-haspopup', 'dialog');
  $('area-btn').addEventListener('click', () => openPicker({ tap: true }));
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
      Object.assign(chips, toggleChip(chips, key));
      for (const c of document.querySelectorAll('.chip')) c.setAttribute('aria-pressed', String(chips[c.dataset.chip]));
      load();
    });
  }
  // Bottom actions open the post form preset to lost or found.
  for (const [id, kind] of [['act-lost', 'lost'], ['act-found', 'found']]) {
    $(id).addEventListener('click', () => openReport(kind, true));
  }
  // The pin picker "clicks" the old map tab: show the map by collapsing the sheet.
  $('tab-map').addEventListener('click', () => sheet?.set('peek'));
  sheet = initSheet({
    sheet: $('sheet'), grab: $('sheet-grab'), closeBtn: $('sheet-close'),
    actions: document.querySelector('.actions'), chrome: document.querySelector('.chrome'),
    wide: matchMedia('(min-width:768px)'),
    // Story 114: while the example card is shown, the closed list is as high as it takes to show the whole card.
    peekNeed: () => {
      const card = document.querySelector('#empty-extra:not([hidden]) .ex-card');
      if (!card) return 0;
      const panel = $('list-panel');
      return $('sheet').querySelector('.sheet-head').offsetHeight + card.getBoundingClientRect().bottom - panel.getBoundingClientRect().top + panel.scrollTop + 12;
    },
  });
  if (globalThis.ResizeObserver) new ResizeObserver(() => sheet?.refresh()).observe($('empty-extra')); // the line about found pets comes later
  // Story 110: on phones the map credit rides above the list (CSS reads --sheet-h), whatever position the list is in.
  if (globalThis.ResizeObserver) {
    new ResizeObserver(() => document.documentElement.style.setProperty('--sheet-h', `${$('sheet').offsetHeight}px`)).observe($('sheet'));
  }
  postPage = initPostPage({
    getMap: () => (mapLoadedOnce ? map : undefined), // the small map copies the style, so it waits for the big one
    find: async (id) => findPost(id),
    onClose: closeRoute,
  });
  poster = initPoster({
    getMap: () => map,
    find: async (id) => posts.find((x) => x.id === id) ?? (await getPost(id)),
    onClose: (id) => closePosterRoute(id),
  });
  initRouter(onRoute); // does not wait for the map (story 091)
  // Story 109: the map and the location start side by side; the list does not wait for a late map library.
  initMap().catch(mapFailed);
  initLocation(onLocation).then(() => { if (!mapLoadedOnce && !origin()) load(); });
  initReunited();
  initAlerts({ before: $('lang-btn'), getMap: () => map });
  initPostForm({ getMap: () => (styleReady ? map : undefined), mapState: () => mapState, onChanged: () => load() });
  openFromAddress();
}

// Story 075: /?new=lost or /?new=found (from the city pages) opens the report form once; the parameter is then dropped.
function openFromAddress() {
  const kind = urlParams.get('new');
  if (kind !== 'lost' && kind !== 'found') return;
  const q = new URLSearchParams(location.search);
  q.delete('new');
  const rest = q.toString();
  history.replaceState(history.state, '', `${location.pathname}${rest ? `?${rest}` : ''}${location.hash}`);
  openReport(kind, false); // from a link: no history entry
}

// Story 098: `tap` is passed explicitly (a script click is never trusted), true from the two buttons, false from a link.
function openReport(kind, tap) {
  presetKind($('post-form'), kind);
  openPostForm({ tap });
}

startEarlyFetch();
await initI18n();
init();
