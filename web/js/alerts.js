// Alerts opt-in (story 042) and the Web Push helpers shared with owner messages (story 017).
// Story 094 (ADR 0014): the device registers 1 to 5 places, each a precision-6 geohash cell plus a radius of 2, 5 or
// 10 km that the person chooses. The places are separate from browsing: city or device-location changes never touch them.
// localStorage keeps the places {id, cell, radius_m, lat, lon, label} on this device only (the circle is drawn around the
// pin); only {cell, radius_m} is sent and mirrored for the service worker, never the pin or the label.
// The VAPID key comes from GET /push/vapid-key.
import { ALERTS, MAP } from './config.js';
import { attachSmallLabels } from './basemap.js';
import { track } from './stats.js';
import { MOCK, ApiError, getPushConfig, putAlertSub, deleteAlertSub } from './api.js';
import { t, getLang, legalLink } from './i18n.js';
import { postHref } from './router.js';
import { appHistory, trackDialog } from './history.js';
import { detectInApp, externalPageUrl, androidIntentUrl } from './inapp.js';
import { devicePoint, currentCity, askDevice, loadCities, cityList, inSerbia, spotCell, cellCenter, drawAreaData, isCityCentreCell, circleFeature, circlesBounds, RADII } from './location.js';
import { MAX_PLACES, DEFAULT_RADIUS, LABELS, normalizeState, needsPinCheck, circlesCollection, circlesOf, toAreas, toMirror, withPlace, withoutPlace } from './alertplaces.js';

const KEY = 'gjm.alerts';
const ASKED_KEY = 'gjm.alerts.spot'; // "we already asked you to mark your own spot" (legacy city-centre registrations)
const PIN_STEP = { lat: 0.0009, lon: 0.0013 }; // about 100 m per arrow key press
export const OWNER_PUSH_KEY = 'gjm.push'; // post ids with owner notifications on (messages.js)
const params = new URLSearchParams(location.search);
/** Mock only: `&push=1` pretends push works. `&perm=denied` makes the permission prompt answer "denied". */
export const mockPush = MOCK && params.get('push') === '1';
let mockGranted = false;

const el = (tag, props = {}, ...kids) => {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids.filter((k) => k != null));
  return e;
};

// ---- push config (VAPID key + flag) ----
let cfg = null;
let cfgP = null;
/** Resolves to {public_key, alerts_opt_in} or null (404 / error). Cached after the first answer. */
export function loadPushConfig() {
  cfgP ??= getPushConfig().then((c) => { cfg = c; return c; }, () => { cfgP = null; return null; });
  return cfgP;
}
const pushKey = () => cfg?.public_key ?? '';

// ---- platform ----
const isIOS = () => /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
const standalone = () => navigator.standalone === true || matchMedia('(display-mode: standalone)').matches;
/** Built-in browser of Instagram, Facebook, TikTok... ({app, os}) or null. Mock: `?mock=1&inapp=ios|android`. */
export const inAppBrowser = () => {
  const m = MOCK ? params.get('inapp') : null;
  if (m === 'ios' || m === 'android') return { app: 'mock', os: m };
  return detectInApp(navigator.userAgent, standalone());
};
/** iOS Safari in a tab has no PushManager: push only works once the site is on the Home Screen. */
export const needsHomeScreen = () => isIOS() && !standalone() && (mockPush || !('PushManager' in window));
export const pushSupported = () => mockPush || (!!pushKey() && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window);
export const permission = () => (mockPush ? (params.get('perm') === 'denied' ? 'denied' : mockGranted ? 'granted' : 'default') : (globalThis.Notification?.permission ?? 'default'));
async function askPermission() {
  if (mockPush) { mockGranted = params.get('perm') !== 'denied'; return mockGranted ? 'granted' : 'denied'; }
  return Notification.requestPermission();
}

// ---- the one browser push subscription, shared by owner messages and alerts ----
const b64ToBytes = (s) => {
  const raw = atob(s.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(s.length / 4) * 4, '='));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
};
const bytesToB64 = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
const MOCK_SUB = { transport: 'webpush', endpoint: 'https://push.example/mock', p256dh: 'mock', auth: 'mock' };

async function registration() {
  const reg = await navigator.serviceWorker.register(`sw.js?lang=${encodeURIComponent(getLang())}`);
  await navigator.serviceWorker.ready;
  return reg;
}
const toBody = (sub) => ({ transport: 'webpush', endpoint: sub.endpoint, p256dh: bytesToB64(sub.getKey('p256dh')), auth: bytesToB64(sub.getKey('auth')) });

/** Existing browser subscription as a request body, or null. Never prompts. */
async function existingSub() {
  if (mockPush) return mockGranted ? MOCK_SUB : null;
  if (!pushSupported()) return null;
  const sub = await (await registration()).pushManager.getSubscription();
  return sub && toBody(sub);
}

/** Asks for permission (call only from a tap), then returns the shared subscription, creating it if needed. Throws 'denied'. */
export async function browserSubscribe() {
  if (await askPermission() !== 'granted') throw new Error('denied');
  if (mockPush) return MOCK_SUB;
  const reg = await registration();
  const sub = (await reg.pushManager.getSubscription())
    ?? await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64ToBytes(pushKey()) });
  return toBody(sub);
}

const ownerPushUsed = () => { try { return (JSON.parse(localStorage.getItem(OWNER_PUSH_KEY)) ?? []).length > 0; } catch { return false; } };
/** Drops the browser subscription only when neither owner messages nor alerts still use it. */
export async function releaseBrowserSub() {
  if (mockPush || ownerPushUsed() || loadState()) return;
  const reg = await navigator.serviceWorker?.getRegistration();
  await (await reg?.pushManager.getSubscription())?.unsubscribe();
}

// ---- stored state: places, species, lang, last registration time. Areas are mirrored to IndexedDB for sw.js. ----
const loadState = () => { try { return normalizeState(JSON.parse(localStorage.getItem(KEY))); } catch { return null; } };
function saveState(s) {
  try { if (s) localStorage.setItem(KEY, JSON.stringify(s)); else localStorage.removeItem(KEY); } catch { /* ignore */ }
  mirror(s);
}
async function mirror(s) {
  try {
    const db = await new Promise((ok, bad) => {
      const r = indexedDB.open('gjm', 1);
      r.onupgradeneeded = () => r.result.createObjectStore('kv');
      r.onsuccess = () => ok(r.result);
      r.onerror = () => bad(r.error);
    });
    const store = db.transaction('kv', 'readwrite').objectStore('kv');
    if (s) store.put(toMirror(s, pushKey()), 'alerts'); else store.delete('alerts');
  } catch { /* the service worker then simply cannot re-post */ }
}

async function register(s, sub) {
  const body = { ...sub, areas: toAreas(s.places), lang: s.lang };
  if (s.species !== 'both') body.species_filter = [s.species];
  await putAlertSub(body);
  saveState({ ...s, at: Date.now() });
}

/** Silent refresh of the registration (new cell, species, language, or daily keep-alive). No prompt. */
async function refresh(s) {
  if (permission() !== 'granted') return;
  try {
    const sub = await existingSub() ?? await browserSubscribe();
    await register(s, sub);
  } catch (err) {
    if (err instanceof ApiError && err.status === 400) { // server refused the cell (outside Serbia): back to off, no stuck "on"
      saveState(null);
      status = t('alerts.err');
      await releaseBrowserSub().catch(() => {});
      paint();
    } // otherwise retried on the next open
  }
}

const speciesOf = () => loadState()?.species ?? 'both';

// ---- UI ----
let dlg;
let body;
let status = '';
let busy = false;
let bell;
let getMainMap = () => null;
let view = 'main'; // 'main' | 'spot' (the "mark your neighbourhood" step)
let spotPt = null; // the pin of the place being added or changed; kept in the place only once confirmed
let spotRadius = DEFAULT_RADIUS; // radius chosen in the spot step
let spotLabel = null; // 'home' | 'work' | 'other' | null
let spotId = null; // id of the place being changed, null when adding
let removeId = null; // id of the place the person is asked to remove (the last one turns alerts off)
let spotMsg = '';
let spotUi = null; // live nodes of the spot step, so a pin move never repaints (and so never rebuilds) the map
let amap = null; // the dialog's map (spot step, or the read-only map of all circles)
let amarker = null;
let areaData = null; // the circles drawn on amap (GeoJSON), kept so a new map gets them
let askedNow = false; // the one-time "mark your own spot" note is shown in this dialog opening

const askedBefore = () => { try { return localStorage.getItem(ASKED_KEY) === '1'; } catch { return true; } };
const markAsked = () => { try { localStorage.setItem(ASKED_KEY, '1'); } catch { /* ignore */ } };
/** A registration made before story 094 that still points at a city centre (no pin of its own). */
const isLegacyPlace = (p) => needsPinCheck(p) && isCityCentreCell(p.cell, cityList());
const isLegacy = (s) => !!s && s.places.some(isLegacyPlace);
const placeName = (p, i) => (p.label ? t(`alerts.label_${p.label}`) : t('alerts.place_n', { n: i + 1 }));
const radiusKm = (m) => m / 1000;

function dropMap() {
  try { amap?.remove(); } catch { /* ignore */ }
  amap = null;
  amarker = null;
}

/** Draws circles (a GeoJSON feature or collection) as filled shapes (idempotent; waits for the style to load). */
function drawArea(data) {
  areaData = data;
  const m = amap;
  if (!m) return;
  drawAreaData(m, data, () => m === amap);
}

/** Zooms the dialog map so every given circle {lat, lon, radius_m} is in view. */
function fitCircles(list) {
  if (!amap || !list.length) return;
  try { amap.fitBounds(circlesBounds(list), { padding: 24, animate: false, maxZoom: 16 }); } catch { /* map not ready: keeps its view */ }
}

function makeMap(container, { center, zoom, interactive }) {
  dropMap();
  if (typeof maplibregl === 'undefined') return;
  let style;
  try { style = getMainMap()?.getStyle(); } catch { style = null; }
  style ??= { version: 8, sources: {}, layers: [] };
  amap = new maplibregl.Map({ container, style, center, zoom, interactive, attributionControl: { compact: false, customAttribution: MAP.attributionShort } }); // story 110: the credit is on both maps
  attachSmallLabels(amap, getLang);
  if (interactive) amap.addControl(new maplibregl.NavigationControl({ showCompass: false }), 'top-right');
  if (areaData) drawArea(areaData);
}

const SERBIA_CENTER = [20.8, 44.0];

function bellIcon() {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('width', '20');
  svg.setAttribute('height', '20');
  svg.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(ns, 'path');
  p.setAttribute('d', 'M12 3a6 6 0 0 0-6 6v4l-2 3h16l-2-3V9a6 6 0 0 0-6-6zm-2 15a2 2 0 0 0 4 0');
  p.setAttribute('fill', 'none');
  p.setAttribute('stroke', 'currentColor');
  p.setAttribute('stroke-width', '2');
  p.setAttribute('stroke-linejoin', 'round');
  svg.append(p);
  return svg;
}

/** Opens the "mark your neighbourhood" step. Nothing is registered until the user confirms the pin. */
// Story 098: the pin step is one history layer above the dialog. Back (or Forward) only changes which view is shown:
// it never saves, removes or toggles anything and never asks for a permission (that happens only in confirmSpot, from a tap).
let spotLayer = null;
function closeSpotLayer() {
  if (!spotLayer) return;
  const l = spotLayer;
  spotLayer = null;
  appHistory.close(l);
}

function startSpot(id = null, { again = false } = {}) {
  if (!again && !spotLayer) {
    const l = appHistory.open({
      onPop: ({ direct }) => {
        if (spotLayer === l) spotLayer = null;
        if (direct) return;
        view = 'main'; spotPt = null; paint(true);
      },
      onForward: () => { spotLayer = l; startSpot(id, { again: true }); return true; },
    });
    spotLayer = l;
  }
  const s = loadState();
  const place = id ? s?.places.find((p) => p.id === id) : null;
  spotMsg = '';
  spotPt = null;
  areaData = null;
  removeId = null;
  spotId = place ? place.id : null;
  spotRadius = place?.radius_m ?? DEFAULT_RADIUS;
  spotLabel = place?.label ?? null;
  const dev = devicePoint();
  if (place) spotPt = needsPinCheck(place) ? cellCenter(place.cell) : { lat: place.lat, lon: place.lon }; // changing: start at its pin
  else if (dev && inSerbia(dev)) spotPt = { lat: +dev.lat.toFixed(5), lon: +dev.lon.toFixed(5) };
  view = 'spot';
  paint(true);
}

/** Registers the confirmed place: subscribes (prompting only here, from the tap), then sends cells and radii only. */
async function confirmSpot() {
  const cell = spotCell(spotPt);
  if (!cell) { spotMsg = t('err.pin_outside'); paintSpotUi(); return; }
  const prev = loadState();
  const place = { cell, radius_m: spotRadius, lat: spotPt.lat, lon: spotPt.lon };
  if (spotLabel) place.label = spotLabel;
  const places = withPlace(prev?.places ?? [], place, spotId);
  if (!places) { spotMsg = t('alerts.max_places'); paintSpotUi(); return; }
  busy = true; status = ''; spotMsg = ''; paintSpotUi();
  try {
    const sub = (prev && await existingSub()) || await browserSubscribe();
    await register({ places, species: speciesOf(), lang: getLang() }, sub);
    if (!prev) track('alert_on'); // another or a changed place is not a new registration
    view = 'main';
    spotPt = null;
    focusHead = true;
    closeSpotLayer();
  } catch (err) {
    if (err?.message === 'denied') track('alert_blocked');
    if (!prev) { saveState(null); await releaseBrowserSub().catch(() => {}); }
    status = err instanceof ApiError && err.status === 429 ? t('alerts.err_429')
      : err instanceof ApiError && err.status === 400 ? t('err.pin_outside')
        : err?.message === 'denied' ? '' : t('alerts.err');
    spotMsg = status; // the spot view does not render `status`
  }
  busy = false;
  if (view === 'spot') paintSpotUi(); else paint();
}

/** Removes one place. Alerts stay on for the others; removing the last one asks first, then turns alerts off. */
async function removePlace(id) {
  const s = loadState();
  if (!s) return;
  const places = withoutPlace(s.places, id);
  if (!places.length) { removeId = null; await turnOff(); return; }
  removeId = null;
  busy = true; status = ''; paint();
  try {
    const sub = await existingSub() ?? await browserSubscribe();
    await register({ ...s, places }, sub);
  } catch (err) {
    status = err instanceof ApiError && err.status === 429 ? t('alerts.err_429') : t('alerts.err');
  }
  busy = false; paint();
}

async function turnOff() {
  busy = true; status = ''; paint();
  try {
    const sub = await existingSub();
    saveState(null);
    if (sub) await deleteAlertSub(sub.endpoint).catch(() => {}); // the 60-day sweep removes it if this fails
    await releaseBrowserSub();
    track('alert_off'); // only after alerts were really switched off
  } catch { saveState(null); }
  busy = false; paint();
}

// ---- spot step: a pin on a small map, the chosen cell drawn as a shape ----
function paintSpotUi() {
  if (!spotUi) return;
  spotUi.err.textContent = spotMsg;
  spotUi.status.textContent = spotPt ? t('alerts.spot_set', { km: radiusKm(spotRadius) }) : t('alerts.spot_none');
  spotUi.confirm.disabled = busy || !spotPt;
}

/** Story 110: when the pin is (nearly) out of the visible map, the map follows it. */
function keepInView(map, p) {
  if (!map || !p) return;
  const c = map.getCanvas();
  const s = map.project([p.lon, p.lat]);
  if (s.x < 30 || s.y < 60 || s.x > c.clientWidth - 30 || s.y > c.clientHeight - 30) map.jumpTo({ center: [p.lon, p.lat] });
}

function placePin() {
  if (!amap || !spotPt || typeof maplibregl === 'undefined') return;
  if (!amarker) {
    amarker = new maplibregl.Marker({ color: '#4F46E5', draggable: true });
    amarker.on('dragend', () => { const ll = amarker.getLngLat(); setSpot({ lat: +ll.lat.toFixed(5), lon: +ll.lng.toFixed(5) }); });
    const n = amarker.getElement();
    n.tabIndex = 0;
    n.setAttribute('role', 'button');
    n.setAttribute('aria-label', t('alerts.pin_label'));
    n.addEventListener('keydown', (e) => {
      const d = { ArrowUp: [1, 0], ArrowDown: [-1, 0], ArrowLeft: [0, -1], ArrowRight: [0, 1] }[e.key];
      if (!d || !spotPt) return;
      e.preventDefault();
      e.stopPropagation();
      setSpot({ lat: +(spotPt.lat + d[0] * PIN_STEP.lat).toFixed(5), lon: +(spotPt.lon + d[1] * PIN_STEP.lon).toFixed(5) });
      keepInView(amap, spotPt);
      amarker.getElement().focus();
    });
  }
  amarker.setLngLat([spotPt.lon, spotPt.lat]).addTo(amap);
  amarker.getElement().setAttribute('aria-label', t('alerts.pin_label')); // MapLibre writes "Map marker" when the marker is added
}

function setSpot(p) {
  if (!inSerbia(p)) { // refused: the pin snaps back to the last valid point
    spotMsg = t('err.pin_outside');
    placePin();
    paintSpotUi();
    return;
  }
  spotMsg = '';
  spotPt = p;
  placePin();
  drawSpotCircle();
  paintSpotUi();
}

/** The circle of the place being set: centred on the pin, with the chosen radius. */
function drawSpotCircle() {
  drawArea(spotPt ? circleFeature(spotPt.lat, spotPt.lon, spotRadius) : null);
}
const fitSpot = () => { if (spotPt) fitCircles([{ ...spotPt, radius_m: spotRadius }]); };

function setRadius(r) {
  spotRadius = r;
  drawSpotCircle();
  fitSpot();
  paintSpotUi();
}

function locateSpot(btn) {
  btn.disabled = true;
  spotMsg = '';
  paintSpotUi();
  const ui = spotUi;
  askDevice().then((pt) => {
    if (!ui || spotUi !== ui || !dlg.open) return; // dialog closed or rebuilt meanwhile
    btn.disabled = false;
    if (!pt) { spotMsg = t('alerts.locate_failed'); paintSpotUi(); return; }
    const p = { lat: +pt.lat.toFixed(5), lon: +pt.lon.toFixed(5) };
    setSpot(p);
    if (inSerbia(p)) { amap?.jumpTo({ center: [p.lon, p.lat], zoom: 13 }); fitSpot(); }
  });
}

function spotKids() {
  const loc = el('button', { type: 'button', className: 'chip' }, t('alerts.locate'));
  loc.addEventListener('click', () => locateSpot(loc));
  const map = el('div', { className: 'wz-map alerts-map', role: 'application' });
  map.setAttribute('aria-label', t('alerts.map_label'));
  const err = el('p', { className: 'err', role: 'alert' });
  const st = el('p', { className: 'alerts-area', role: 'status' });
  const confirm = el('button', { type: 'button', className: 'primary' }, t('alerts.spot_confirm'));
  confirm.addEventListener('click', confirmSpot);
  const back = el('button', { type: 'button' }, t('alerts.spot_back'));
  back.addEventListener('click', () => { view = 'main'; spotPt = null; closeSpotLayer(); paint(true); });
  // Radius: three large radio buttons (native radios: arrows move between them, screen readers say "1 of 3").
  const seg = el('div', { className: 'seg' });
  for (const r of RADII) {
    const inp = el('input', { type: 'radio', name: 'alerts-radius', value: String(r), checked: r === spotRadius });
    inp.addEventListener('change', () => { if (inp.checked) setRadius(r); });
    seg.append(el('label', {}, inp, el('span', {}, t('alerts.radius_km', { km: radiusKm(r) }))));
  }
  const radius = el('fieldset', { className: 'seg-set' }, el('legend', {}, t('alerts.radius')), seg);
  // Optional name of the place: stays on this device, never sent.
  const sel = el('select', { id: 'alerts-label' }, el('option', { value: '' }, t('alerts.label_none')),
    ...LABELS.map((l) => el('option', { value: l, selected: l === spotLabel }, t(`alerts.label_${l}`))));
  sel.addEventListener('change', () => { spotLabel = sel.value || null; });
  const lab = el('label', { htmlFor: 'alerts-label', className: 'alerts-label' }, t('alerts.label'), sel);
  spotUi = { err, status: st, confirm, map };
  return [el('h2', { id: 'alerts-title' }, t(spotId ? 'alerts.spot_title_change' : 'alerts.spot_title')), el('p', {}, t('alerts.spot_help')), loc, err, map, st,
    radius, lab, el('small', {}, t('alerts.privacy')), legalNote(), el('div', { className: 'row' }, confirm, back)];
}

// Story 084: where the privacy page says what we keep for alerts (opens in a new tab).
const legalNote = () => el('small', {}, t('legal.alerts_lead'), ' ', legalLink('privacy'));

/** After the dialog children are in the page: builds the spot map, or the read-only area map when alerts are on. */
function mountMaps(s) {
  if (!dlg.open) return;
  if (view === 'spot' && spotUi) {
    const city = currentCity();
    const first = s?.places.find((p) => !isLegacyPlace(p));
    const fc = first && cellCenter(first.cell);
    const c = spotPt ? { center: [spotPt.lon, spotPt.lat], zoom: 13 }
      : fc ? { center: [fc.lon, fc.lat], zoom: 12 }
        : city ? { center: [city.lon, city.lat], zoom: 12 } : { center: SERBIA_CENTER, zoom: 6 };
    makeMap(spotUi.map, { ...c, interactive: true });
    amap?.on('click', (e) => setSpot({ lat: +e.lngLat.lat.toFixed(5), lon: +e.lngLat.lng.toFixed(5) }));
    // Keyboard: the focused map pans with the arrows; Enter drops the pin in the middle of the view.
    spotUi.map.addEventListener('keydown', (e) => {
      const onMap = e.target === spotUi?.map || e.target === spotUi?.map.querySelector('canvas');
      if (e.key !== 'Enter' || !onMap) return;
      const m = amap?.getCenter();
      if (m) setSpot({ lat: +m.lat.toFixed(5), lon: +m.lng.toFixed(5) });
    });
    if (spotPt) { placePin(); drawSpotCircle(); fitSpot(); }
    paintSpotUi();
  } else if (view === 'main' && s && body.querySelector('.alerts-map')) {
    const circles = circlesOf(s.places);
    areaData = circlesCollection(s.places);
    makeMap(body.querySelector('.alerts-map'), { center: [circles[0].lon, circles[0].lat], zoom: 11, interactive: false });
    fitCircles(circles);
  }
}

/** The list of places: name, "about N km", change and remove; an old registration also gets the "check the pin" line. */
function placesList(s) {
  const ul = el('ul', { className: 'alerts-places' });
  s.places.forEach((p, i) => {
    const name = placeName(p, i);
    const li = el('li', {});
    const head = el('div', { className: 'alerts-place-head' }, el('strong', {}, name), ' ', el('span', {}, t('alerts.about_km', { km: radiusKm(p.radius_m) })));
    li.append(head);
    if (needsPinCheck(p)) li.append(el('small', { className: 'err' }, t('alerts.check_pin')));
    if (removeId === p.id) {
      const last = s.places.length === 1;
      const yes = el('button', { type: 'button', className: 'primary', disabled: busy }, t(last ? 'alerts.remove_last_yes' : 'alerts.remove_yes'));
      yes.addEventListener('click', () => removePlace(p.id));
      const no = el('button', { type: 'button', disabled: busy }, t('alerts.remove_no'));
      no.addEventListener('click', () => { removeId = null; paint(); });
      li.append(el('p', { role: 'alert' }, t(last ? 'alerts.remove_last_q' : 'alerts.remove_q', { name })), el('div', { className: 'row' }, yes, no));
    } else {
      const change = el('button', { type: 'button', className: 'chip', disabled: busy }, t('alerts.change'));
      change.setAttribute('aria-label', `${t('alerts.change')}: ${name}`);
      change.addEventListener('click', () => startSpot(p.id));
      const rm = el('button', { type: 'button', className: 'chip', disabled: busy }, t('alerts.remove'));
      rm.setAttribute('aria-label', `${t('alerts.remove')}: ${name}`);
      rm.addEventListener('click', () => { removeId = p.id; paint(); });
      li.append(el('div', { className: 'row' }, change, rm));
    }
    ul.append(li);
  });
  return ul;
}

let focusHead = false; // the next paint follows a view switch: move focus to the heading
function focusTitle() {
  const h = body.querySelector('#alerts-title');
  if (!h) return;
  h.tabIndex = -1;
  h.focus();
}

function paint(focusHeading = false) {
  if (!dlg) return;
  focusHeading ||= focusHead;
  focusHead = false;
  dropMap();
  spotUi = null;
  const s = loadState();
  if (view === 'spot') {
    body.replaceChildren(...spotKids());
    if (bell) bell.setAttribute('aria-label', t('alerts.open'));
    mountMaps(s);
    if (focusHeading) focusTitle();
    return;
  }
  const kids = [el('h2', { id: 'alerts-title' }, t('alerts.title'))];
  const ia = inAppBrowser();
  if (ia) {
    const url = externalPageUrl(location.origin, location.pathname, location.search, location.hash, getLang());
    const copied = el('p', { role: 'status' });
    const field = el('input', { readOnly: true, value: url, hidden: true });
    field.setAttribute('aria-label', t('alerts.inapp_link'));
    const copy = el('button', { type: 'button' }, t('token.copy'));
    copy.addEventListener('click', async () => {
      try { await navigator.clipboard.writeText(url); copied.textContent = t('token.copied'); field.hidden = true; }
      catch { field.hidden = false; field.select(); copied.textContent = t('token.copy_manual'); }
    });
    kids.push(el('p', {}, t('alerts.inapp')));
    if (ia.os === 'android') {
      const open = el('a', { className: 'primary', href: androidIntentUrl(url), role: 'button' }, t('alerts.inapp_open'));
      kids.push(open, el('p', {}, t('alerts.inapp_android')));
    } else {
      kids.push(el('p', {}, t('alerts.inapp_ios')), el('p', {}, t('alerts.ios')),
        el('ol', {}, el('li', {}, t('alerts.ios1')), el('li', {}, t('alerts.ios2')), el('li', {}, t('alerts.ios3'))));
    }
    kids.push(el('div', { className: 'row' }, copy), field, copied);
  } else if (needsHomeScreen()) {
    kids.push(el('p', {}, t('alerts.ios')), el('ol', {}, el('li', {}, t('alerts.ios1')), el('li', {}, t('alerts.ios2')), el('li', {}, t('alerts.ios3'))));
  } else if (!pushSupported()) {
    kids.push(el('p', {}, t('alerts.unsupported')));
  } else if (permission() === 'denied' && !s) {
    kids.push(el('p', { className: 'err', role: 'alert' }, t('alerts.denied')));
  } else {
    const tog = el('button', { type: 'button', className: 'chip alerts-toggle', disabled: busy }, t('alerts.toggle'));
    tog.setAttribute('aria-pressed', String(!!s));
    tog.addEventListener('click', () => (loadState() ? turnOff() : startSpot()));
    kids.push(tog);
    if (s) {
      if (askedNow && isLegacy(s)) kids.push(el('p', { className: 'err', role: 'status' }, t('alerts.legacy')));
      const map = el('div', { className: 'wz-map alerts-map', role: 'img' });
      map.setAttribute('aria-label', t('alerts.area_map'));
      kids.push(el('p', { className: 'alerts-area' }, t('alerts.area_text')), placesList(s), map);
      if (s.places.length < MAX_PLACES) {
        const add = el('button', { type: 'button', className: 'chip', disabled: busy }, t('alerts.add_place'));
        add.addEventListener('click', () => startSpot());
        kids.push(add);
      } else {
        kids.push(el('small', {}, t('alerts.max_places')));
      }
    }
    if (s) {
      const seg = el('div', { className: 'seg' });
      for (const v of ['dog', 'cat', 'both']) {
        const r = el('input', { type: 'radio', name: 'alerts-species', value: v, checked: s.species === v });
        r.addEventListener('change', () => { const cur = loadState(); if (cur) { cur.species = v; saveState(cur); refresh(cur); } });
        seg.append(el('label', {}, r, el('span', {}, t(`alerts.sp_${v}`))));
      }
      kids.push(el('fieldset', { className: 'seg-set' }, el('legend', {}, t('alerts.species')), seg));
    }
    kids.push(el('small', {}, t(s ? 'alerts.on' : 'alerts.off')), el('small', {}, t('alerts.privacy')), legalNote());
  }
  kids.push(el('p', { className: 'err', role: 'status' }, status));
  const close = el('button', { type: 'button' }, t('close'));
  close.addEventListener('click', () => dlg.close());
  kids.push(el('div', { className: 'row' }, close));
  body.replaceChildren(...kids);
  if (bell) bell.setAttribute('aria-label', t('alerts.open'));
  mountMaps(s);
  if (focusHeading) focusTitle();
}

async function openDialog({ tap = false, again = false } = {}) {
  status = '';
  view = 'main';
  spotPt = null;
  removeId = null;
  const wasOpen = dlg.open;
  if (!wasOpen && !again) trackDialog(dlg, { entry: tap, reopen: () => { openDialog({ again: true }); } }); // story 098
  if (!dlg.open) {
    track('alert_dialog_opened');
    if (inAppBrowser() || needsHomeScreen() || !pushSupported()) track('alert_unsupported');
  }
  await loadCities(); // the one-time note below needs the city list
  const s = loadState();
  askedNow = isLegacy(s) && !askedBefore();
  if (askedNow) markAsked();
  if (!dlg.open) dlg.showModal(); // open first: the map needs a laid-out container
  paint();
}

let langTimer;
function langChanged() {
  if (dlg?.open) paint();
  if (bell) bell.setAttribute('aria-label', t('alerts.open'));
  const s = loadState();
  if (!s) return;
  clearTimeout(langTimer);
  langTimer = setTimeout(() => refresh({ ...s, lang: getLang() }), 2000);
}

/**
 * Mock only (story 056): pretends the server pushed an alert for `postId`. Headless browsers show no OS
 * notification, so the notification sw.js would show is drawn in the page; clicking it opens the post like the real one.
 * Returns the element, or null when alerts are not on for this device. Also reachable as `window.mockAlertPush(id)`,
 * or load with `?mock=1&push=1&alert_push=<post id>` to fire once after the page starts.
 */
export function mockAlertPush(postId) {
  if (!mockPush || !loadState()) return null;
  document.getElementById('mock-notification')?.remove();
  const n = el('button', { type: 'button', id: 'mock-notification' }, el('strong', {}, t('alerts.mock_title')), el('br'), t('alerts.notif_body'));
  n.setAttribute('role', 'status');
  Object.assign(n.style, { position: 'fixed', top: '8px', right: '8px', zIndex: '9999', maxWidth: '320px', padding: '10px 14px',
    textAlign: 'left', background: '#fff', color: '#111', border: '1px solid #888', borderRadius: '8px', boxShadow: '0 2px 8px #0004' });
  n.addEventListener('click', () => { n.remove(); location.hash = postHref(postId); });
  document.body.append(n);
  return n;
}

/** Adds the bell before `before` (a header button) when the server offers alerts. Safe to call on every page load. */
export async function initAlerts({ before, getMap = () => null }) {
  getMainMap = getMap;
  const c = await loadPushConfig();
  if (!c?.alerts_opt_in) return;
  bell = el('button', { type: 'button', id: 'alerts-btn', className: 'langbtn' }, bellIcon());
  bell.setAttribute('aria-haspopup', 'dialog');
  bell.setAttribute('aria-label', t('alerts.open'));
  before.before(bell);
  dlg = el('dialog', { id: 'alerts-dlg', className: 'alerts-dlg' });
  dlg.setAttribute('aria-labelledby', 'alerts-title');
  body = el('div', { className: 'alerts-body' });
  dlg.append(body);
  document.body.append(dlg);
  bell.addEventListener('click', () => openDialog({ tap: true }));
  dlg.addEventListener('close', () => { spotLayer = null; view = 'main'; spotPt = null; areaData = null; removeId = null; spotUi = null; dropMap(); });
  if (mockPush && loadState()) mockGranted = params.get('perm') !== 'denied';
  document.addEventListener('langchange', langChanged);
  if (mockPush) {
    window.mockAlertPush = mockAlertPush;
    const id = params.get('alert_push');
    if (id && loadState()) setTimeout(() => mockAlertPush(id), 500);
  }
  // Keep-alive: refresh last_seen at most once per day.
  const s = loadState();
  if (s) {
    mirror(s);
    if (Date.now() - (s.at ?? 0) > ALERTS.refreshDays * 864e5) refresh(s); // the registered spot never follows browsing
  }
}
