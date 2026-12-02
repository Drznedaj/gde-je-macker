import { BRAND, MAP, DEBOUNCE_MS } from './config.js';
import { listPosts, getPost, reportPost, listReunited, MOCK } from './api.js';
import { initPostForm, isPicking, manageButton } from './postform.js';
import { attachLabels, buildBasemapStyle, loadStyleSpec } from './basemap.js';
import { contactBlock, messageForm } from './messages.js';
import { initI18n, setLang, getLang, t, apply, formatDate } from './i18n.js';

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

const geojson = () => ({
  type: 'FeatureCollection',
  features: posts.map((p) => ({
    type: 'Feature',
    properties: { id: p.id, kind: p.kind },
    geometry: { type: 'Point', coordinates: [p.last_seen_point.lon, p.last_seen_point.lat] },
  })),
});

async function initMap() {
  const tilesUrl = await probeTiles();
  if (tilesUrl) {
    maplibregl.addProtocol('pmtiles', new pmtiles.Protocol().tile);
    try { styleSpec = await loadStyleSpec(abs(MAP.styleUrl)); } catch { /* falls back to a blank background */ }
  }
  const glyphs = abs(MAP.glyphsUrl.slice(0, MAP.glyphsUrl.indexOf('{'))) + MAP.glyphsUrl.slice(MAP.glyphsUrl.indexOf('{'));
  map = new maplibregl.Map({
    container: 'map',
    style: buildBasemapStyle({ glyphs, tilesUrl, lang: getLang(), spec: styleSpec }),
    center: MAP.center, zoom: MAP.zoom, maxBounds: MAP.maxBounds,
    attributionControl: { customAttribution: MAP.attribution },
  });
  if (tilesUrl && styleSpec) labels = attachLabels(map, styleSpec, getLang);
  if (!tilesUrl) {
    const msg = el('p', { className: 'map-msg', role: 'status' });
    msg.dataset.i18n = 'map.no_tiles';
    msg.textContent = t('map.no_tiles');
    map.getContainer().append(msg);
  }
  map.addControl(new maplibregl.NavigationControl({ showCompass: false }));
  map.on('load', () => {
    map.addSource('posts', { type: 'geojson', data: geojson(), cluster: true, clusterRadius: 50, clusterMaxZoom: 14 });
    map.addLayer({ id: 'clusters', type: 'circle', source: 'posts', filter: ['has', 'point_count'],
      paint: { 'circle-color': '#1f5fa8', 'circle-radius': ['step', ['get', 'point_count'], 16, 10, 22, 50, 28], 'circle-stroke-width': 2, 'circle-stroke-color': '#fff' } });
    map.addLayer({ id: 'cluster-count', type: 'symbol', source: 'posts', filter: ['has', 'point_count'],
      layout: { 'text-field': ['get', 'point_count_abbreviated'], 'text-size': 13, 'text-font': ['Noto Sans Regular'] }, paint: { 'text-color': '#fff' } });
    // Lost = red filled circle; found = green circle with a thick white ring (shape/ring differ, not only colour).
    map.addLayer({ id: 'lost', type: 'circle', source: 'posts', filter: ['all', ['!', ['has', 'point_count']], ['==', ['get', 'kind'], 'lost']],
      paint: { 'circle-color': '#d64545', 'circle-radius': 9, 'circle-stroke-width': 2, 'circle-stroke-color': '#fff' } });
    map.addLayer({ id: 'found', type: 'circle', source: 'posts', filter: ['all', ['!', ['has', 'point_count']], ['==', ['get', 'kind'], 'found']],
      paint: { 'circle-color': '#fff', 'circle-radius': 9, 'circle-stroke-width': 5, 'circle-stroke-color': '#2a8f5b' } });
    for (const l of ['lost', 'found']) {
      map.on('click', l, (e) => openDetail(e.features[0].properties.id));
      map.on('mouseenter', l, () => { map.getCanvas().style.cursor = 'pointer'; });
      map.on('mouseleave', l, () => { map.getCanvas().style.cursor = ''; });
    }
    map.on('click', 'clusters', async (e) => {
      const f = e.features[0];
      const zoom = await map.getSource('posts').getClusterExpansionZoom(f.properties.cluster_id);
      map.easeTo({ center: f.geometry.coordinates, zoom });
    });
    load();
  });
  map.on('moveend', scheduleLoad);
}

function scheduleLoad() {
  clearTimeout(timer);
  timer = setTimeout(load, DEBOUNCE_MS);
}

async function load() {
  controller?.abort();
  controller = new AbortController();
  if (!map) return;
  const b = map.getBounds();
  const q = {
    bbox: [b.getWest(), b.getSouth(), b.getEast(), b.getNorth()].map((n) => +n.toFixed(5)),
    kind: $('f-kind').value || undefined,
    species: $('f-species').value || undefined,
    sinceDays: +$('f-days').value || undefined,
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
}

function render() {
  map?.getSource('posts')?.setData(geojson());
  const list = $('list');
  list.replaceChildren();
  if (posts.length) $('status').textContent = t('count', { n: posts.length });
  else if ($('status').textContent !== t('error')) $('status').textContent = t('empty');
  for (const p of posts) {
    const photo = p.photos?.[0];
    const img = el('img', { src: photo?.url ?? '', alt: photo ? photoAlt(p) : t('no_photo'), loading: 'lazy' });
    const btn = el('button', { className: 'item', type: 'button' }, img,
      el('span', {}, el('b', {}, p.name || t('unnamed')),
        el('small', {}, `${t('kind.' + p.kind)} · ${t('species.' + p.species)} · ${formatDate(p.last_seen_at)} · ${t('chipped')}: ${t('chipped.' + (p.chipped ?? 'unknown'))}`)));
    btn.dataset.kind = p.kind;
    btn.addEventListener('click', () => {
      map.easeTo({ center: [p.last_seen_point.lon, p.last_seen_point.lat], zoom: Math.max(map.getZoom(), 15) });
      openDetail(p.id);
    });
    list.append(el('li', {}, btn));
  }
}

const photoAlt = (p) => t('photo.alt', { kind: t('kind.' + p.kind), species: t('species.' + p.species), date: formatDate(p.last_seen_at) });
const tri = (v) => t(v ?? 'unknown');

// Scroll-snap strip: touch swipe is native scrolling; prev/next buttons and arrow keys for the rest.
function gallery(p) {
  const list = p.photos ?? [];
  const n = list.length;
  const strip = el('div', { className: 'photos', tabIndex: 0 },
    ...list.map((ph, i) => el('img', { src: ph.url, alt: `${photoAlt(p)} (${i + 1}/${n})`, loading: 'lazy' })));
  if (!n) return strip;
  strip.setAttribute('role', 'region');
  strip.setAttribute('aria-label', t('gallery.label'));
  const go = (d) => strip.scrollBy({ left: d * strip.clientWidth * 0.9, behavior: 'smooth' });
  strip.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowRight') { e.preventDefault(); go(1); } else if (e.key === 'ArrowLeft') { e.preventDefault(); go(-1); }
  });
  if (n < 2) return strip;
  const nav = (cls, sym, key, d) => {
    const b = el('button', { type: 'button', className: `gal-btn ${cls}`, textContent: sym });
    b.setAttribute('aria-label', t(key));
    b.addEventListener('click', () => go(d));
    return b;
  };
  return el('div', { className: 'gallery' }, strip, nav('prev', '‹', 'gallery.prev', -1), nav('next', '›', 'gallery.next', 1));
}

document.addEventListener('openpost', (e) => openDetail(e.detail)); // chip-match links from the manage view
async function openDetail(id) {
  if (isPicking()) return;
  const p = posts.find((x) => x.id === id) ?? (await getPost(id));
  if (!p) return;
  const dlg = $('detail');
  const title = el('h2', { id: 'd-title' }, p.name || t('unnamed'), ' ', el('span', { className: `tag ${p.kind}` }, t('kind.' + p.kind)));
  const photos = gallery(p);
  const row = (k, v) => (v ? [el('dt', {}, t(k)), el('dd', {}, v)] : []);
  const pt = p.last_seen_point;
  const dl = el('dl', {},
    ...row('species', t('species.' + p.species)),
    ...row('last_seen', formatDate(p.last_seen_at)),
    ...row('approx_location', `${pt.lat.toFixed(3)}, ${pt.lon.toFixed(3)}`),
    ...row('sex', t('sex.' + (p.sex ?? 'unknown'))),
    ...row('neutered', tri(p.neutered)),
    ...row('goes_outside', tri(p.goes_outside)),
    ...row('chipped', t('chipped.' + (p.chipped ?? 'unknown'))),
    ...row('description', p.description),
    ...(p.contact ? [el('dt', {}, t('contact')), el('dd', {}, contactBlock(p, 'd'))] : []));
  const reason = el('textarea', { rows: 3, maxLength: 500, id: 'r-reason' });
  const msg = el('p', { role: 'status' });
  const form = el('form', { hidden: true }, el('label', { htmlFor: 'r-reason' }, t('report.reason')), reason,
    el('div', { className: 'row' }, el('button', { type: 'submit' }, t('report.send'))), msg);
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!reason.value.trim()) return;
    try { await reportPost(p.id, reason.value.trim()); msg.textContent = t('report.thanks'); }
    catch { msg.textContent = t('report.error'); }
  });
  const reportBtn = el('button', { type: 'button' }, t('report'));
  reportBtn.addEventListener('click', () => { form.hidden = false; reason.focus(); });
  const close = el('button', { type: 'button' }, t('close'));
  close.addEventListener('click', () => dlg.close());
  const manage = manageButton(p.id, () => dlg.close());
  dlg.replaceChildren(title, photos, dl, messageForm(p), el('div', { className: 'row' }, reportBtn, manage, close), form);
  if (!dlg.open) dlg.showModal();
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

// Filters are kept per tab. List defaults: lost, any species, any time. Map: all.
// If the URL carries ?kind=&species=&days=, those values start both tabs instead.
const FILTER_IDS = { kind: 'f-kind', species: 'f-species', days: 'f-days' };
const urlParams = new URLSearchParams(location.search);
const hasUrlFilters = Object.keys(FILTER_IDS).some((k) => urlParams.has(k));
const fromUrl = () => Object.fromEntries(Object.keys(FILTER_IDS).map((k) => [k, urlParams.get(k) ?? '']));
const filters = {
  map: hasUrlFilters ? fromUrl() : { kind: '', species: '', days: '' },
  list: hasUrlFilters ? fromUrl() : { kind: 'lost', species: '', days: '' },
};
let view = 'map';
// >= 800 px list and map are side by side (no tabs): the one filter bar uses the list set.
const wide = matchMedia('(min-width:800px)');
const activeSet = () => (wide.matches ? 'list' : view);
let shownSet = null; // set currently shown in the selects
function saveFilters() {
  if (!shownSet) return;
  for (const [k, id] of Object.entries(FILTER_IDS)) filters[shownSet][k] = $(id).value;
}
function showFilters() {
  shownSet = activeSet();
  for (const [k, id] of Object.entries(FILTER_IDS)) $(id).value = filters[shownSet][k];
}

function applyBrand() {
  const name = BRAND.appName[getLang()] ?? BRAND.appName.en;
  document.title = name;
  $('brand').textContent = name;
}

function init() {
  applyBrand();
  $('mock-badge').hidden = !MOCK;
  $('lang').value = getLang();
  $('lang').addEventListener('change', (e) => setLang(e.target.value));
  document.addEventListener('langchange', () => {
    apply(); applyBrand(); render();
    labels?.update();
    if ($('detail').open) $('detail').close();
  });
  for (const id of ['f-kind', 'f-species', 'f-days']) {
    $(id).addEventListener('change', () => { saveFilters(); load(); });
  }
  const setView = (v) => {
    if (v !== view) {
      saveFilters(); view = v;
      if (activeSet() !== shownSet) { showFilters(); if (map) load(); }
    }
    document.body.dataset.view = v;
    $('tab-map').setAttribute('aria-pressed', v === 'map');
    $('tab-list').setAttribute('aria-pressed', v === 'list');
    if (v === 'map') map?.resize();
  };
  $('tab-map').addEventListener('click', () => setView('map'));
  $('tab-list').addEventListener('click', () => setView('list'));
  showFilters();
  wide.addEventListener('change', () => {
    if (activeSet() === shownSet) return;
    saveFilters(); showFilters(); load();
  });
  setView('map');
  initMap();
  initReunited();
  initPostForm({ getMap: () => map, onChanged: () => load() });
}

await initI18n();
init();
