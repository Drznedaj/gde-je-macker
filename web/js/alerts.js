// Alerts opt-in (story 042) and the Web Push helpers shared with owner messages (story 017).
// The device registers ONE precision-6 geohash cell of its home location. localStorage keeps only
// {cell, species, lang, at}; coordinates never leave location.js. The VAPID key comes from GET /push/vapid-key.
import { ALERTS } from './config.js';
import { track } from './stats.js';
import { MOCK, ApiError, getPushConfig, putAlertSub, deleteAlertSub } from './api.js';
import { t, getLang } from './i18n.js';
import { postHref } from './router.js';
import { homeCell, onHomeChange, openPicker, currentCity, cityLabel } from './location.js';

const KEY = 'gjm.alerts';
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

// ---- stored state: cell, species, lang, last registration time. Mirrored to IndexedDB for sw.js. ----
const loadState = () => { try { return JSON.parse(localStorage.getItem(KEY)); } catch { return null; } };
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
    if (s) store.put({ cell: s.cell, species: s.species, lang: s.lang, key: pushKey() }, 'alerts'); else store.delete('alerts');
  } catch { /* the service worker then simply cannot re-post */ }
}

async function register(s, sub) {
  const body = { ...sub, cells: [s.cell], lang: s.lang };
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
let wantOn = false; // user tapped "on" with no home location: continue once the picker answers
let bell;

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

async function turnOn() {
  const cell = homeCell();
  if (!cell) { // no home yet: the story-036 picker first, then carry on
    wantOn = true;
    dlg.close();
    openPicker();
    // A choice sets the home synchronously after closing; the close event comes later, so this only resets on cancel.
    document.getElementById('city-dlg')?.addEventListener('close', () => { wantOn = false; }, { once: true });
    return;
  }
  busy = true; status = ''; paint();
  try {
    const sub = await browserSubscribe();
    await register({ cell, species: speciesOf(), lang: getLang() }, sub);
    track('alert_on');
  } catch (err) {
    if (err?.message === 'denied') track('alert_blocked');
    saveState(null);
    await releaseBrowserSub().catch(() => {});
    status = err instanceof ApiError && err.status === 429 ? t('alerts.err_429') : err?.message === 'denied' ? '' : t('alerts.err');
  }
  busy = false; paint();
}

async function turnOff() {
  track('alert_off');
  busy = true; status = ''; paint();
  try {
    const sub = await existingSub();
    saveState(null);
    if (sub) await deleteAlertSub(sub.endpoint).catch(() => {}); // the 60-day sweep removes it if this fails
    await releaseBrowserSub();
  } catch { saveState(null); }
  busy = false; paint();
}

function paint() {
  if (!dlg) return;
  const s = loadState();
  const kids = [el('h2', { id: 'alerts-title' }, t('alerts.title'))];
  if (needsHomeScreen()) {
    kids.push(el('p', {}, t('alerts.ios')), el('ol', {}, el('li', {}, t('alerts.ios1')), el('li', {}, t('alerts.ios2')), el('li', {}, t('alerts.ios3'))));
  } else if (!pushSupported()) {
    kids.push(el('p', {}, t('alerts.unsupported')));
  } else if (permission() === 'denied' && !s) {
    kids.push(el('p', { className: 'err', role: 'alert' }, t('alerts.denied')));
  } else {
    const tog = el('button', { type: 'button', className: 'chip alerts-toggle', disabled: busy }, t('alerts.toggle'));
    tog.setAttribute('aria-pressed', String(!!s));
    tog.addEventListener('click', () => (loadState() ? turnOff() : turnOn()));
    kids.push(tog);
    const c = currentCity();
    if (c) kids.push(el('p', { className: 'alerts-area' }, t('alerts.area', { city: cityLabel(c) })));
    if (s) {
      const seg = el('div', { className: 'seg' });
      for (const v of ['dog', 'cat', 'both']) {
        const r = el('input', { type: 'radio', name: 'alerts-species', value: v, checked: s.species === v });
        r.addEventListener('change', () => { const cur = loadState(); if (cur) { cur.species = v; saveState(cur); refresh(cur); } });
        seg.append(el('label', {}, r, el('span', {}, t(`alerts.sp_${v}`))));
      }
      kids.push(el('fieldset', { className: 'seg-set' }, el('legend', {}, t('alerts.species')), seg));
    }
    kids.push(el('small', {}, t(s ? 'alerts.on' : 'alerts.off')), el('small', {}, t('alerts.privacy')));
  }
  kids.push(el('p', { className: 'err', role: 'status' }, status));
  const close = el('button', { type: 'button' }, t('close'));
  close.addEventListener('click', () => dlg.close());
  kids.push(el('div', { className: 'row' }, close));
  body.replaceChildren(...kids);
  if (bell) bell.setAttribute('aria-label', t('alerts.open'));
}

function openDialog() {
  status = '';
  paint();
  if (!dlg.open) {
    track('alert_dialog_opened');
    if (needsHomeScreen() || !pushSupported()) track('alert_unsupported');
  }
  if (!dlg.open) dlg.showModal();
}

function homeChanged() {
  const s = loadState();
  const cell = homeCell();
  if (wantOn && cell) { wantOn = false; openDialog(); turnOn(); return; }
  if (s && cell && cell !== s.cell) refresh({ ...s, cell });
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
export async function initAlerts({ before }) {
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
  bell.addEventListener('click', () => { wantOn = false; openDialog(); });
  if (mockPush && loadState()) mockGranted = params.get('perm') !== 'denied';
  document.addEventListener('langchange', langChanged);
  onHomeChange(homeChanged);
  if (mockPush) {
    window.mockAlertPush = mockAlertPush;
    const id = params.get('alert_push');
    if (id && loadState()) setTimeout(() => mockAlertPush(id), 500);
  }
  // Keep-alive: refresh last_seen at most once per day; also picks up a home change made before this ran.
  const s = loadState();
  if (s) {
    mirror(s);
    const cell = homeCell() ?? s.cell;
    if (cell !== s.cell || Date.now() - (s.at ?? 0) > ALERTS.refreshDays * 864e5) refresh({ ...s, cell });
  }
}
