// Create-post wizard (3 steps), photo downscale, and manage-token flows (edit, renew, reunite).
// Privacy: the manage token lives only in localStorage on this device and in the link shown once.
// It is never logged, never sent anywhere except the X-Manage-Token header of the API call.
import { SERBIA_BOX, MAP } from './config.js';

const PIN_STEP = { lat: 0.0009, lon: 0.0013 }; // about 100 m per arrow key press (as in the alerts window)
import { attachSmallLabels } from './basemap.js';
import { track } from './stats.js';
import { createPost, uploadPhoto, updatePost, renewPost, reunitePost, deletePost, getPost, checkManage, ApiError, MOCK } from './api.js';
import { acceptLinkToken, manageLinkUrl, removeSavedToken } from './safe.js';
import { ownerInbox } from './messages.js';
import { inAppBrowser } from './alerts.js';
import { shareBlock } from './sharepost.js';
import { isForeignManageLink, manageFailKey, rejectedLinkKey } from './sharelink.js';
import { t, formatDate, getLang } from './i18n.js';
import { appHistory, trackDialog, closeDialog } from './history.js';

const $ = (id) => document.getElementById(id);
const el = (tag, props = {}, ...kids) => {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids.filter((k) => k != null));
  return e;
};

export const LIMITS = { name: 80, description: 2000, contactMin: 3, contact: 200, photos: 10 };
const MAX_SIDE = 1280;
const TOKENS_KEY = 'gjm.manage';

// ---- token storage (device only) ----
const readTokens = () => { try { return JSON.parse(localStorage.getItem(TOKENS_KEY)) ?? {}; } catch { return {}; } };
const writeTokens = (o) => localStorage.setItem(TOKENS_KEY, JSON.stringify(o));
export const getToken = (id) => readTokens()[id];
const saveToken = (id, token) => writeTokens({ ...readTokens(), [id]: token });
const forgetToken = (id) => removeSavedToken(localStorage, TOKENS_KEY, id);
const manageLink = (id, token) => manageLinkUrl(location.origin, location.pathname, id, token, MOCK);

// ---- pure helpers (also used by tests) ----
// Presets the (hidden) kind radio of the post form; the bottom action buttons are the only way to choose the kind.
export const presetKind = (form, kind) => {
  const r = form.querySelector(`input[name=kind][value=${kind}]`);
  if (r) r.checked = true;
  return !!r;
};
// Wizard title: step 1 names the kind being posted, since the kind question is no longer asked.
export const wizardTitle = (step, kind, tr) => (step === 1 ? `${tr(`kind.${kind}`)}: ${tr('wiz.step1')}` : tr(`wiz.step${step}`));
export const inSerbia = ({ lat, lon }) =>
  lat >= SERBIA_BOX.south && lat <= SERBIA_BOX.north && lon >= SERBIA_BOX.west && lon <= SERBIA_BOX.east;

/** @returns {Record<string,string>} field -> message key (with vars) */
export function validate(v, now = Date.now()) {
  const errs = {};
  if (v.name.length > LIMITS.name) errs.name = ['err.max', { n: LIMITS.name }];
  if (v.description.length > LIMITS.description) errs.description = ['err.max', { n: LIMITS.description }];
  const c = v.contact.trim();
  if (c && (c.length < LIMITS.contactMin || c.length > LIMITS.contact)) errs.contact = ['err.contact_len', { min: LIMITS.contactMin, max: LIMITS.contact }];
  if (!v.point) errs.pin = ['err.pin_required', {}];
  else if (!inSerbia(v.point)) errs.pin = ['err.pin_outside', {}];
  if (!v.lastSeen || Number.isNaN(Date.parse(v.lastSeen))) errs.when = ['err.when_required', {}];
  else if (Date.parse(v.lastSeen) > now + 60e3) errs.when = ['err.when_future', {}];
  if (v.chipped === 'yes' && v.chipNumber && !chipValid(v.chipNumber)) errs.chip = ['chip.err_digits', {}];
  return errs;
}

// Chip number: ISO 11784/11785, 15 digits; spaces are ignored. Never shown back, never stored on the device.
export const chipDigits = (s) => String(s ?? '').replace(/\s+/g, '');
export const chipValid = (s) => /^\d{15}$/.test(chipDigits(s));

/** "Microchipped" select + chip number input (shown only when yes). Used by the create form and the manage view. */
function chipFields(uid, { chipped = 'unknown', found = false } = {}) {
  const tr = (node, key) => { node.dataset.i18n = key; node.textContent = t(key); return node; };
  const sel = el('select', { id: `${uid}-chipped`, name: 'chipped' },
    ...['unknown', 'yes', 'no'].map((v) => tr(el('option', { value: v, selected: v === chipped }), `chipped.opt.${v}`)));
  const err = el('span', { id: `${uid}-e-chip`, className: 'err' });
  const hint = tr(el('small', { id: `${uid}-h-chip`, hidden: !found }), 'chip.hint_found');
  const input = el('input', { id: `${uid}-chip`, name: 'chip_number', inputMode: 'numeric', maxLength: 30, autocomplete: 'off' });
  input.setAttribute('aria-describedby', `${err.id} ${hint.id} ${uid}-p-chip`);
  const wrap = el('div', { id: `${uid}-chip-wrap`, hidden: chipped !== 'yes' },
    el('label', {}, tr(el('span'), 'chip.number'), input),
    el('div', {}, hint),
    el('div', {}, tr(el('small', { id: `${uid}-p-chip` }), 'chip.private')),
    el('div', {}, err));
  const sync = (isFound = found) => { wrap.hidden = sel.value !== 'yes'; hint.hidden = !isFound; if (wrap.hidden) { input.value = ''; err.textContent = ''; } };
  sel.addEventListener('change', () => sync(!hint.hidden));
  const root = el('div', {}, el('label', {}, tr(el('span'), 'chipped'), sel), wrap);
  return { root, sel, input, err, sync };
}

/** Downscale to MAX_SIDE and re-encode as JPEG. Drawing on a canvas also drops EXIF client-side. */
export async function downscale(file) {
  const bmp = await createImageBitmap(file, { imageOrientation: 'from-image' });
  const k = Math.min(1, MAX_SIDE / Math.max(bmp.width, bmp.height));
  const canvas = document.createElement('canvas');
  canvas.width = Math.round(bmp.width * k);
  canvas.height = Math.round(bmp.height * k);
  canvas.getContext('2d').drawImage(bmp, 0, 0, canvas.width, canvas.height);
  bmp.close?.();
  return new Promise((res, rej) => canvas.toBlob((b) => (b ? res(b) : rej(new Error('encode'))), 'image/jpeg', 0.85));
}

// ---- state ----
// The wizard keeps its state in the form fields themselves (plus `point` and `photos`). Everything except photos
// and the chip number is mirrored to sessionStorage until publish; photos cannot be stored there and stay in memory.
let ctx;               // { getMap, onChanged }
let point = null;      // chosen last-seen point
let photos = [];       // { blob, url }
let chip;              // create-form chip fields
let step = 1;
let done = false;      // manage-link screen showing
let wmap = null;       // inline map of step 2
let wmarker = null;
const STEPS = 3;
const DRAFT_KEY = 'gjm.draft';
const DRAFT_FIELDS = ['kind', 'species', 'name', 'sex', 'neutered', 'goes_outside', 'description', 'contact', 'last_seen_at'];
const STEP_OF = { pin: 2, when: 2, name: 3, description: 3, contact: 3, chip: 3 };
export const isPicking = () => false; // kept for main.js: the pin is now placed inside the form, never on the main map

const nowLocalInput = () => {
  const d = new Date(Date.now() - new Date().getTimezoneOffset() * 6e4);
  return d.toISOString().slice(0, 16);
};

export function initPostForm(context) {
  ctx = context;
  const form = $('post-form');
  chip = chipFields('pf');
  form.description.closest('label').before(chip.root);
  restoreDraft();
  $('new-post').addEventListener('click', () => openForm({ tap: true })); // a real button: a tap adds an entry
  $('pf-cancel').addEventListener('click', closeForm);
  $('tk-done').addEventListener('click', closeForm);
  $('wz-back').addEventListener('click', () => moveTo(step - 1));
  $('wz-next').addEventListener('click', next);
  $('wz-locate').addEventListener('click', locate);
  $('photo-input').addEventListener('change', onFiles);
  $('tk-copy').addEventListener('click', copyLink);
  form.addEventListener('submit', onSubmit);
  form.addEventListener('change', (e) => {
    if (e.target.name === 'kind') { chip.sync(e.target.value === 'found'); syncKind(); }
    saveDraft();
    liveReview();
  });
  form.addEventListener('input', () => { saveDraft(); liveReview(); });
  syncKind();
  // Story 109: the map library came (or failed) while step 2 is open: the box fills in by itself, what was entered stays.
  document.addEventListener('mapstate', () => { if (step === 2 && !done && $('post-dlg').open) ensureMap(); });
  // Esc on the "published" screen must not close the dialog: the manage link is shown only once (use the Done button).
  const keepDone = (e) => { if (done) e.preventDefault(); };
  $('post-dlg').addEventListener('cancel', keepDone);
  $('post-dlg').addEventListener('keydown', (e) => { if (e.key === 'Escape') keepDone(e); });
  $('post-dlg').addEventListener('close', onClosed);
  document.addEventListener('langchange', () => {
    clearErrors(); renderPin(); renderPhotos(); paint(); if (step === 3 && !done) renderReview();
    $('manage-dlg').close();
  });
  window.addEventListener('hashchange', handleHash);
  $('manage-dlg').addEventListener('close', () => {
    if (location.hash.startsWith('#manage=')) history.replaceState(history.state, '', location.pathname + location.search);
  });
  handleHash();
}

// Story 098: the form is one history layer (step 1) and every further step is one more layer, so Back goes 3 -> 2 -> 1 -> closed
// and Forward goes up again, checking the fields of the step it leaves. Typed text lives in the form fields and stays.
let formLayer = null;
const stepLayers = {}; // step number -> layer

/** Opens the form. `tap` says the person tapped (one history entry); a link (?new=lost) passes false and adds none. */
export function openPostForm({ tap = false } = {}) { openForm({ tap }); }

function openForm({ tap = false, again = false } = {}) {
  const f = $('post-form');
  if (!f.last_seen_at.value) f.last_seen_at.value = nowLocalInput();
  f.last_seen_at.max = nowLocalInput();
  done = false;
  chip.sync(f.kind.value === 'found');
  syncKind();
  const was = $('post-dlg').open;
  if (!was) $('post-dlg').showModal();
  go(1);
  if (!was && !again) formLayer = trackDialog($('post-dlg'), { entry: tap, reopen: () => openForm({ again: true }) });
}

function pushStep(s) {
  const l = appHistory.open({
    onPop: ({ direct }) => { delete stepLayers[s]; if (!direct) go(s - 1); },
    onForward: () => {
      const errs = stepErrors();
      if (Object.keys(errs).length) { showErrors(errs); return false; } // Forward cannot skip an error
      stepLayers[s] = l;
      go(s);
      return true;
    },
  });
  stepLayers[s] = l;
}

/** A step change with its history entries: one per step forward, and the same number closed going back. */
function moveTo(n) {
  const to = Math.max(1, Math.min(STEPS, n));
  for (let s = step + 1; s <= to; s++) pushStep(s);
  if (to < step && stepLayers[to + 1]) {
    appHistory.close(stepLayers[to + 1]); // also closes the steps above it
    for (let s = to + 1; s <= STEPS; s++) delete stepLayers[s];
  }
  go(to);
}

// After publishing the manage link is shown once: the first Back stays on that screen and repeats the warning, the second leaves.
function guardDone() {
  const top = stepLayers[STEPS];
  for (const l of [formLayer, ...Object.values(stepLayers)]) if (l) l.dead = true; // Forward never brings the form back
  if (!top) return;
  let warned = false;
  top.onPop = ({ direct }) => {
    if (direct) return undefined;
    if (!warned) {
      warned = true;
      const msg = $('tk-msg');
      msg.textContent = t('token.warn');
      msg.setAttribute('role', 'alert');
      $('tk-link').scrollIntoView({ block: 'center' }); // on a phone the message sits below the visible part
      return false;
    }
    setTimeout(() => closeDialog($('post-dlg')), 0); // closes the dialog itself, and the entries below the screen go with it
    return undefined;
  };
}

function closeForm() { $('post-dlg').close(); }

function onClosed() {
  done = false;
  for (const s of Object.keys(stepLayers)) delete stepLayers[s];
  $('tk-link').value = '';
  $('tk-msg').textContent = '';
  $('tk-share').replaceChildren();
  wmap?.remove();
  wmap = null;
  wmarker = null;
}

// ---- draft (sessionStorage, this tab only; no photos, no chip number) ----
function saveDraft() {
  if (done) return;
  const f = $('post-form');
  const d = { point, chipped: chip.sel.value };
  for (const k of DRAFT_FIELDS) d[k] = f[k].value;
  try { sessionStorage.setItem(DRAFT_KEY, JSON.stringify(d)); } catch { /* storage full or blocked: the draft is optional */ }
}

function restoreDraft() {
  let d;
  try { d = JSON.parse(sessionStorage.getItem(DRAFT_KEY)); } catch { d = null; }
  if (!d || typeof d !== 'object') return;
  const f = $('post-form');
  for (const k of DRAFT_FIELDS) if (typeof d[k] === 'string') f[k].value = d[k];
  if (['yes', 'no', 'unknown'].includes(d.chipped)) chip.sel.value = d.chipped;
  chip.sync(f.kind.value === 'found');
  if (d.point && Number.isFinite(d.point.lat) && Number.isFinite(d.point.lon) && inSerbia(d.point)) point = d.point;
  renderPin();
}

// ---- steps ----
function paint() {
  const bar = $('wz-bar');
  $('wz-progress').hidden = bar.hidden = done;
  if (done) { $('pf-title').textContent = t('wiz.done_title'); return; }
  $('wz-progress').textContent = t('wiz.progress', { n: step, total: STEPS });
  bar.setAttribute('aria-valuenow', String(step));
  $('wz-fill').style.width = `${(step / STEPS) * 100}%`;
  $('pf-title').textContent = wizardTitle(step, $('post-form').kind.value, t);
}

function go(n) {
  step = Math.max(1, Math.min(STEPS, n));
  clearErrors();
  syncKind(); // the kind radio can be preset by script (no change event), so labels follow it on every step change
  track(['post_started', 'post_step2', 'post_step3'][step - 1], $('post-form').kind.value === 'found' ? 'found' : 'lost');
  for (let s = 1; s <= STEPS; s++) $(`wz-${s}`).hidden = s !== step;
  $('wz-done').hidden = true;
  $('wz-back').hidden = step === 1;
  $('wz-next').hidden = step === STEPS;
  $('pf-submit').hidden = step !== STEPS;
  $('tk-done').hidden = true;
  paint();
  if (step === 2) ensureMap();
  if (step === 3) renderReview();
  saveDraft();
  $('post-dlg').querySelector('.wz-body').scrollTop = 0;
  $('pf-title').focus();
}

// The errors of the fields that belong to the step being left (Next and Forward both use this).
const stepErrors = () => Object.fromEntries(Object.entries(validate(values())).filter(([k]) => STEP_OF[k] === step));

function next() {
  const mine = stepErrors();
  if (Object.keys(mine).length) { showErrors(mine); return; }
  moveTo(step + 1);
}

// ---- inline map (step 2) ----
// Story 109: a line inside the map box while the map is coming, or when it cannot be shown (then "My location" is the way).
function mapNote(key) {
  const box = $('wz-map');
  const hint = $('wz-2').querySelector('[data-i18n="wiz.map_hint"]'); // "tap the map" makes no sense without a map
  if (hint) hint.hidden = key === 'wiz.map_none';
  let n = box.querySelector('.wz-map-msg');
  if (!key) { n?.remove(); return; }
  if (!n) {
    n = document.createElement('p');
    n.className = 'wz-map-msg';
    n.setAttribute('role', 'status');
    box.append(n);
  }
  n.dataset.i18n = key;
  n.textContent = t(key);
}

function ensureMap() {
  if (wmap) { wmap.resize(); return; }
  const main = ctx.getMap();
  if (!main || !globalThis.maplibregl) { // the big map (or its library) is late, or is not coming at all
    mapNote(ctx.mapState?.() === 'failed' ? 'wiz.map_none' : 'wiz.map_loading');
    return;
  }
  let style;
  try { style = main.getStyle(); } catch { style = { version: 8, sources: {}, layers: [] }; }
  let m;
  try {
    m = new maplibregl.Map({
      container: 'wz-map', style,
      center: point ? [point.lon, point.lat] : main.getCenter().toArray(),
      zoom: point ? 15 : main.getZoom(),
      attributionControl: { compact: false, customAttribution: MAP.attributionShort }, // story 110: the credit is seen without touching the map
    });
  } catch { // e.g. no WebGL for a second map
    mapNote('wiz.map_none');
    return;
  }
  wmap = m;
  mapNote(null);
  attachSmallLabels(wmap, getLang);
  wmap.addControl(new maplibregl.NavigationControl({ showCompass: false }), 'top-right');
  wmap.on('click', (e) => setPoint({ lat: +e.lngLat.lat.toFixed(5), lon: +e.lngLat.lng.toFixed(5) }));
  // Story 110, keyboard: the focused map pans with the arrows (MapLibre); Enter drops the pin in the middle of the view.
  const box = $('wz-map');
  if (!box.dataset.keys) {
    box.dataset.keys = '1';
    box.addEventListener('keydown', (e) => {
      const onMap = e.target === box || e.target === box.querySelector('canvas');
      if (e.key !== 'Enter' || !onMap || !wmap) return;
      e.preventDefault();
      const c = wmap.getCenter();
      setPoint({ lat: +c.lat.toFixed(5), lon: +c.lng.toFixed(5) });
    });
  }
  if (point) placeMarker(point);
}

/** Story 110: when the pin is (nearly) out of the visible map, the map follows it. */
function keepInView(map, p) {
  if (!map || !p) return;
  const c = map.getCanvas();
  const s = map.project([p.lon, p.lat]);
  if (s.x < 30 || s.y < 60 || s.x > c.clientWidth - 30 || s.y > c.clientHeight - 30) map.jumpTo({ center: [p.lon, p.lat] });
}

function placeMarker(p) {
  if (!wmap) return;
  if (!wmarker) {
    wmarker = new maplibregl.Marker({ color: '#4F46E5', draggable: true });
    wmarker.on('dragend', () => {
      const ll = wmarker.getLngLat();
      setPoint({ lat: +ll.lat.toFixed(5), lon: +ll.lng.toFixed(5) });
    });
    const n = wmarker.getElement();
    n.tabIndex = 0;
    n.addEventListener('keydown', (e) => {
      const d = { ArrowUp: [1, 0], ArrowDown: [-1, 0], ArrowLeft: [0, -1], ArrowRight: [0, 1] }[e.key];
      if (!d || !point) return;
      e.preventDefault();
      e.stopPropagation();
      setPoint({ lat: +(point.lat + d[0] * PIN_STEP.lat).toFixed(5), lon: +(point.lon + d[1] * PIN_STEP.lon).toFixed(5) });
      keepInView(wmap, point);
      wmarker.getElement().focus();
    });
  }
  wmarker.setLngLat([p.lon, p.lat]).addTo(wmap);
  const n = wmarker.getElement(); // MapLibre writes its own label when the marker is added, so ours goes on after
  n.setAttribute('role', 'button');
  n.setAttribute('aria-label', t('wiz.pin_label'));
}

function setPoint(p) {
  if (!inSerbia(p)) {
    $('e-pin').textContent = t('err.pin_outside');
    if (point) placeMarker(point); // a dragged marker snaps back
    return;
  }
  $('e-pin').textContent = '';
  point = p;
  placeMarker(p);
  renderPin();
  saveDraft();
}

// "My location": read once in the browser and used only as the starting pin. Nothing is sent or stored by this button.
function locate() {
  const btn = $('wz-locate');
  const fail = () => { $('e-pin').textContent = t(wmap ? 'wiz.locate_failed' : 'wiz.locate_failed_nomap'); btn.disabled = false; };
  if (!navigator.geolocation) { fail(); return; }
  btn.disabled = true;
  $('e-pin').textContent = '';
  navigator.geolocation.getCurrentPosition((pos) => {
    btn.disabled = false;
    const p = { lat: +pos.coords.latitude.toFixed(5), lon: +pos.coords.longitude.toFixed(5) };
    if (!inSerbia(p)) { $('e-pin').textContent = t('err.pin_outside'); return; }
    setPoint(p);
    wmap?.jumpTo({ center: [p.lon, p.lat], zoom: 15 });
  }, fail, { timeout: 10000, maximumAge: 60000 });
}

function renderPin() {
  $('pin-text').textContent = point ? t('pick.set', { lat: point.lat.toFixed(3), lon: point.lon.toFixed(3) }) : t('pick.none');
}

// ---- review summary (step 3) ----
const liveReview = () => { if (step === 3 && !done) renderReview(); };

// The found flow asks "Where it was found", the lost flow "Where was the pet last seen" / "Last seen".
function syncKind() {
  const f = $('post-form');
  const found = f.kind.value === 'found';
  const lead = $('wz-2').querySelector('.wz-lead');
  const label = f.last_seen_at.closest('label').firstElementChild;
  for (const [node, key] of [[lead, found ? 'post.where_found' : 'post.where'], [label, found ? 'found_when' : 'last_seen']]) {
    node.dataset.i18n = key;
    node.textContent = t(key);
  }
}

function renderReview() {
  const v = values();
  const dash = '—';
  const when = v.lastSeen && !Number.isNaN(Date.parse(v.lastSeen)) ? new Date(v.lastSeen).toLocaleString(getLang() === 'en' ? 'en-GB' : getLang() === 'sr-Cyrl' ? 'sr-Cyrl-RS' : 'sr-Latn-RS', { dateStyle: 'medium', timeStyle: 'short' }) : dash;
  const rows = [
    ['kind', `${t('kind.' + v.kind)}, ${t('species.' + v.species)}`],
    ['post.photos', photos.length ? t('wiz.photos_count', { n: photos.length }) : dash],
    [v.kind === 'found' ? 'found_where' : 'post.where', point ? t('pick.set', { lat: point.lat.toFixed(3), lon: point.lon.toFixed(3) }) : dash],
    [v.kind === 'found' ? 'found_when' : 'last_seen', when],
    ['name', v.name || dash],
    ['chipped', t('chipped.opt.' + v.chipped)],
    ['post.contact', v.contact || dash],
  ];
  $('wz-review').replaceChildren(...rows.flatMap(([k, val]) => [el('dt', {}, t(k).replace(/ \(.*\)$/, '')), el('dd', {}, val)]));
}

// ---- photos ----
async function onFiles(e) {
  const files = [...e.target.files];
  e.target.value = '';
  $('e-photos').textContent = '';
  for (const f of files) {
    if (photos.length >= LIMITS.photos) { $('e-photos').textContent = t('err.photos_max', { n: LIMITS.photos }); break; }
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) { $('e-photos').textContent = t('err.photo_type'); continue; }
    try {
      const blob = await downscale(f);
      photos.push({ blob, url: URL.createObjectURL(blob) });
    } catch { $('e-photos').textContent = t('err.photo_read'); }
  }
  renderPhotos();
}

function renderPhotos() {
  const list = $('photo-list');
  list.replaceChildren(...photos.map((p, i) => {
    const btn = (label, fn, disabled) => {
      const b = el('button', { type: 'button', textContent: label.sym, disabled });
      b.setAttribute('aria-label', t(label.key, { n: i + 1 }));
      b.addEventListener('click', fn);
      return b;
    };
    const move = (d) => () => { [photos[i], photos[i + d]] = [photos[i + d], photos[i]]; renderPhotos(); };
    return el('li', {},
      el('img', { src: p.url, alt: t('post.photo_n', { n: i + 1 }) }),
      el('div', { className: 'row' },
        btn({ sym: '←', key: 'photo.left' }, move(-1), i === 0),
        btn({ sym: '→', key: 'photo.right' }, move(1), i === photos.length - 1),
        btn({ sym: '×', key: 'photo.remove' }, () => { URL.revokeObjectURL(p.url); photos.splice(i, 1); renderPhotos(); })));
  }));
}

// 503 = decode slots busy: wait (server sends Retry-After: 5) and retry the same upload, a few times.
// 429 (hourly limit) is never retried. Errors from here are tagged so the message names photos.
const RETRY_MAX = 6;
async function uploadWithRetry(blob) {
  for (let n = 0; ; n++) {
    try { return await uploadPhoto(blob); } catch (err) {
      if (err instanceof ApiError && err.status === 503 && n < RETRY_MAX) { await new Promise((r) => setTimeout(r, (err.retryAfter || 5) * 1000)); continue; }
      if (err instanceof ApiError) err.photoStage = true;
      throw err;
    }
  }
}

// ---- submit ----
const values = () => {
  const f = $('post-form');
  return {
    kind: f.kind.value, species: f.species.value, name: f.name.value.trim(), sex: f.sex.value,
    neutered: f.neutered.value, goes_outside: f.goes_outside.value, description: f.description.value.trim(),
    contact: f.contact.value.trim(), lastSeen: f.last_seen_at.value, point,
    chipped: chip.sel.value, chipNumber: chip.input.value.trim(),
  };
};

function clearErrors() {
  for (const id of ['e-name', 'e-description', 'e-pin', 'e-when', 'e-contact', 'e-photos', 'pf-summary']) $(id).textContent = '';
  chip.err.textContent = '';
  $('post-form').querySelectorAll('[aria-invalid]').forEach((n) => n.removeAttribute('aria-invalid'));
}

/** Inline errors next to each field; focus goes to the first invalid one. */
function showErrors(errs) {
  clearErrors();
  const slot = { name: 'e-name', description: 'e-description', pin: 'e-pin', when: 'e-when', contact: 'e-contact' };
  const input = { name: 'name', description: 'description', when: 'last_seen_at', contact: 'contact' };
  let first;
  for (const [k, [key, vars]] of Object.entries(errs)) {
    const node = k === 'chip' ? chip.input : k === 'pin' ? $('wz-locate') : $('post-form')[input[k]];
    (k === 'chip' ? chip.err : $(slot[k])).textContent = t(key, vars);
    if (k !== 'pin') node.setAttribute('aria-invalid', 'true');
    first ??= node;
  }
  first?.focus();
}

async function onSubmit(e) {
  e.preventDefault();
  if (step < STEPS) { next(); return; }
  const v = values();
  const errs = validate(v);
  if (Object.keys(errs).length) {
    const target = Math.min(...Object.keys(errs).map((k) => STEP_OF[k] ?? STEPS));
    if (target !== step) moveTo(target);
    showErrors(errs);
    return;
  }
  clearErrors();
  const btn = $('pf-submit');
  btn.disabled = true;
  btn.textContent = t('post.sending');
  try {
    const ids = [];
    for (const p of photos) ids.push((await uploadWithRetry(p.blob)).id); // one at a time
    const body = {
      kind: v.kind, species: v.species, sex: v.sex, neutered: v.neutered, goes_outside: v.goes_outside,
      last_seen_point: v.point, last_seen_at: new Date(v.lastSeen).toISOString(),
    };
    if (v.name) body.name = v.name;
    if (v.description) body.description = v.description;
    if (v.contact) body.contact = v.contact;
    body.chipped = v.chipped;
    if (v.chipped === 'yes' && v.chipNumber) body.chip_number = chipDigits(v.chipNumber);
    if (ids.length) body.photo_ids = ids;
    const created = await createPost(body);
    saveToken(created.id, created.manage_token);
    track('post_published', v.kind === 'found' ? 'found' : 'lost');
    resetForm();
    showDone(created);
    ctx.onChanged(created);
  } catch (err) {
    const s = err instanceof ApiError ? err.status : 0;
    track('post_failed', v.kind === 'found' ? 'found' : 'lost');
    if (s === 422 && v.chipped === 'yes' && v.chipNumber) { chip.err.textContent = t('chip.err_422'); chip.input.setAttribute('aria-invalid', 'true'); }
    $('pf-summary').textContent = t(err.photoStage && s === 429 ? 'err.photo_rate' : err.photoStage && s === 503 ? 'err.photo_busy' : s === 429 ? 'err.rate' : s === 422 ? 'err.server_invalid' : s === 413 ? 'err.photo_big' : 'err.submit');
    $('pf-summary').focus();
  } finally {
    btn.disabled = false;
    btn.textContent = t('post.submit');
  }
}

function resetForm() {
  $('post-form').reset();
  chip.sync(false);
  syncKind();
  photos.forEach((p) => URL.revokeObjectURL(p.url));
  photos = [];
  point = null;
  wmarker?.remove();
  try { sessionStorage.removeItem(DRAFT_KEY); } catch { /* ignore */ }
  renderPhotos();
  renderPin();
}

// ---- manage link, shown once, after publishing ----
function showDone(created) {
  done = true;
  guardDone();
  const link = manageLink(created.id, created.manage_token);
  $('tk-share').replaceChildren(shareBlock(created, 'h3', { alwaysNote: true })); // public link first, the private one below it (story 088)
  for (let s = 1; s <= STEPS; s++) $(`wz-${s}`).hidden = true;
  $('wz-done').hidden = false;
  for (const b of ['wz-back', 'wz-next', 'pf-submit']) $(b).hidden = true;
  $('tk-done').hidden = false;
  $('tk-link').value = link;
  $('tk-inapp').hidden = !inAppBrowser(); // built-in browser: the saved link will not exist in Safari or Chrome
  paint();
  $('post-dlg').querySelector('.wz-body').scrollTop = 0;
  const h = document.querySelector('#wz-done .wz-ok'); // keyboard and screen reader users land on the new content
  h?.focus();
}

async function copyLink() {
  const input = $('tk-link');
  try { await navigator.clipboard.writeText(input.value); $('tk-msg').textContent = t('token.copied'); }
  catch { input.select(); $('tk-msg').textContent = t('token.copy_manual'); }
}

// ---- manage flows ----
function handleHash() {
  const m = /^#manage=([^.]+)(?:\.(.+))?$/.exec(location.hash);
  if (!m) return;
  const id = decodeURIComponent(m[1]);
  // Drop the token from the URL bar but keep the post id, so a reload reopens the manage view
  // (token comes from localStorage; the fragment is never sent to the server).
  history.replaceState(history.state, '', `${location.pathname}${location.search}#manage=${encodeURIComponent(id)}`);
  if (!m[2]) { openManage(id); return; }
  // The link token stays in memory until the server accepts it; a failing one never replaces a saved token.
  let token;
  try { token = decodeURIComponent(m[2]); } catch { token = ''; }
  const hadToken = !!getToken(id);
  let checkErr = null; // what the link check threw: tells "the server refused it" from "no answer"
  const check = async (i, tk) => { try { return await tokenWorks(i, tk); } catch (e) { checkErr = e; throw e; } };
  acceptLinkToken(id, token, { getSaved: getToken, check, save: saveToken })
    .then((r) => openManage(id, r !== 'saved' && r, isForeignManageLink(hadToken, r), r === 'rejected' ? rejectedLinkKey(checkErr) : null));
}

// A token works when GET /posts/{id}/manage answers 204 (401 otherwise). It has no side effects, so messages stay unread.
async function tokenWorks(id, token) {
  if (!token) return false;
  await checkManage(id, token);
  return true;
}

/** Returns a "Manage this post" button when this device holds the token, else null. */
export function manageButton(id, closeFirst) {
  if (!getToken(id)) return null;
  const b = el('button', { type: 'button' }, t('manage.open'));
  b.addEventListener('click', () => { closeFirst?.(); openManage(id, undefined, false, null, { tap: true }); });
  return b;
}

// `linkResult` is 'kept' or 'rejected' when a link token failed the server check: show "this link doesn't work",
// and for 'kept' still open the manage view with the saved token.
async function openManage(id, linkResult, foreign = false, rejectKey = null, { tap = false, again = false } = {}) {
  const dlg = $('manage-dlg');
  // Story 098: a tap adds one history entry; a #manage= link adds none; Forward shows it again without a new entry.
  const present = () => {
    const was = dlg.open;
    if (!was) dlg.showModal();
    if (!was && !again) trackDialog(dlg, { entry: tap, reopen: () => { openManage(id, undefined, false, null, { again: true }); } });
  };
  const token = getToken(id);
  let p;
  let loadErr = null;
  try { p = await getPost(id, token); } catch (err) { p = null; loadErr = err ?? new Error('load'); }
  if (!p || !token) {
    const toMap = el('button', { type: 'button', className: 'primary' }, t('manage.to_map'));
    toMap.addEventListener('click', () => dlg.close()); // the close handler clears #manage=..., which leaves the map
    dlg.replaceChildren(el('h2', { id: 'mg-title' }, t('manage.title')), el('p', { role: 'alert' }, t(rejectKey ?? (linkResult ? 'manage.link_bad' : manageFailKey(loadErr, !!token)))), el('div', { className: 'row' }, toMap, closeBtn(dlg)));
    present();
    return;
  }
  const msg = el('p', { role: 'status', ariaLive: 'polite' });
  const say = (k, vars) => { msg.textContent = t(k, vars); };
  if (linkResult) say('manage.link_bad');
  const desc = el('textarea', { id: 'mg-desc', rows: 4, maxLength: LIMITS.description, value: p.description ?? '' });
  const contact = el('input', { id: 'mg-contact', maxLength: LIMITS.contact, value: p.contact ?? '', autocomplete: 'off' });
  const guard = async (fn, okKey, errKeys = {}) => {
    try { await fn(); say(okKey); ctx.onChanged(); }
    catch (err) {
      const s = err instanceof ApiError ? err.status : 0;
      if (s === 401) { forgetToken(id); say('manage.bad_token'); }
      else say(errKeys[s] ?? 'err.submit');
    }
  };
  // Opt-in (default off) to keep name + first photo after "reunited". Lives here because the reunite button does.
  const keepBox = el('input', { type: 'checkbox', id: 'mg-keep', checked: p.keep_after_reunion === true });
  const keepNote = el('small', { id: 'mg-keep-note' });
  keepBox.setAttribute('aria-describedby', keepNote.id);
  if (!p.name) keepNote.textContent = t('keep.no_name'); // hint only: not disabled, the server answers 422 with the specific message
  const mchip = chipFields('mg', { chipped: p.chipped ?? 'unknown', found: p.kind === 'found' });
  const matches = Array.isArray(p.chip_matches) ? p.chip_matches : [];
  const matchBox = matches.length
    ? el('div', { className: 'chip-match', role: 'status' }, el('b', {}, t('chip.match')),
      el('ul', {}, ...matches.map((mid, i) => {
        const a = el('a', { href: `#post=${encodeURIComponent(mid)}` }, t('chip.match_link', { n: i + 1 }));
        a.addEventListener('click', (e) => { e.preventDefault(); closeDialog(dlg); document.dispatchEvent(new CustomEvent('openpost', { detail: mid })); });
        return el('li', {}, a);
      }))) : null;
  const save = el('button', { type: 'button', className: 'primary' }, t('manage.save'));
  save.addEventListener('click', () => {
    const d = desc.value.trim();
    const c = contact.value.trim();
    if (d.length > LIMITS.description) return say('err.max', { n: LIMITS.description });
    if (c && (c.length < LIMITS.contactMin || c.length > LIMITS.contact)) return say('err.contact_len', { min: LIMITS.contactMin, max: LIMITS.contact });
    const patch = { description: d, contact: c, chipped: mchip.sel.value };
    const num = mchip.input.value.trim();
    mchip.err.textContent = '';
    if (patch.chipped === 'yes' && num) {
      if (!chipValid(num)) { mchip.err.textContent = t('chip.err_digits'); return; }
      patch.chip_number = chipDigits(num);
    }
    guard(async () => {
      try { await updatePost(id, token, patch); } catch (err) {
        if (err instanceof ApiError && err.status === 422 && patch.chip_number) mchip.err.textContent = t('chip.err_422');
        throw err;
      }
      mchip.input.value = '';
    }, 'manage.saved', { 422: patch.chip_number ? 'chip.err_422' : 'err.server_invalid' });
  });
  const unchip = el('button', { type: 'button' }, t('chip.remove'));
  unchip.addEventListener('click', () => guard(async () => { await updatePost(id, token, { chip_number: '' }); mchip.input.value = ''; }, 'chip.removed'));
  const renew = el('button', { type: 'button' }, t('manage.renew'));
  renew.addEventListener('click', () => guard(() => renewPost(id, token), 'manage.renewed'));
  const reunite = el('button', { type: 'button' }, t('manage.reunite'));
  reunite.addEventListener('click', () => {
    if (!confirm(t('manage.reunite_confirm'))) return;
    guard(async () => { await reunitePost(id, token, keepBox.checked); reunite.disabled = renew.disabled = save.disabled = true; },
      'manage.reunited', { 422: 'keep.err_422', 409: 'keep.err_409' });
  });
  const forget = el('button', { type: 'button' }, t('manage.forget'));
  forget.addEventListener('click', () => { forgetToken(id); dlg.close(); });
  const del = el('button', { type: 'button', className: 'danger' }, t('manage.delete'));
  del.addEventListener('click', async () => {
    if (!confirm(t('manage.delete_confirm'))) return;
    try {
      await deletePost(id, token);
    } catch (err) {
      const s = err instanceof ApiError ? err.status : 0;
      if (s === 401) { forgetToken(id); say('manage.bad_token'); } else say('err.submit');
      return;
    }
    forgetToken(id);
    ctx.onChanged();
    dlg.replaceChildren(el('h2', { id: 'mg-title' }, t('manage.title')), el('p', { role: 'status' }, t('manage.deleted')), closeBtn(dlg));
  });
  // Story 088: a link opened on a device that did not have it says whose link it is, and leads to the public post.
  let privateLine = null;
  if (foreign) {
    const toPublic = el('button', { type: 'button' }, t('manage.view_public'));
    toPublic.addEventListener('click', () => { closeDialog(dlg); document.dispatchEvent(new CustomEvent('openpost', { detail: id })); });
    privateLine = el('div', { className: 'private-line', role: 'note' }, el('p', {}, t('manage.private_line')), toPublic);
  }
  dlg.replaceChildren(
    el('h2', { id: 'mg-title' }, `${t('manage.title')}: `, p.name || t('unnamed'), ' ', p.kind ? el('span', { className: `tag ${p.kind}` }, p.status === 'reunited' ? t('status.reunited') : t('kind.' + p.kind)) : null),
    ...(privateLine ? [privateLine] : []),
    ...(p.kind ? [shareBlock(p)] : []), // a kept reunited post has no kind: nothing to share
    ...(matchBox ? [matchBox] : []), // replaceChildren(null) would render the text "null"
    el('p', {}, `${t('last_seen')}: ${formatDate(p.last_seen_at)} · ${t('manage.expires')}: ${formatDate(p.expires_at)}`),
    el('p', {}, el('small', {}, t('manage.photos_note'))),
    el('label', { htmlFor: 'mg-desc' }, t('description')), desc,
    el('label', { htmlFor: 'mg-contact' }, t('post.contact')), contact,
    el('small', {}, t('post.contact_public')),
    mchip.root, unchip,
    el('div', { className: 'keep' }, el('label', {}, keepBox, ' ', el('span', {}, t('keep.label'))), keepNote),
    el('div', { className: 'row' }, save, renew, reunite),
    msg,
    ownerInbox(id, token, () => { forgetToken(id); say('manage.bad_token'); }),
    el('div', { className: 'row' }, forget, closeBtn(dlg)),
    el('small', {}, t('manage.forget_note')),
    el('div', { className: 'row danger-zone' }, del));
  present();
  if (linkResult) msg.scrollIntoView({ block: 'center' });
}

function closeBtn(dlg) {
  const b = el('button', { type: 'button' }, t('close'));
  b.addEventListener('click', () => dlg.close());
  return b;
}
