// Anonymous site statistics (story 078, ADR 0010). Sends only fixed event names to POST /api/v1/stats.
// Nothing is stored on the device: no cookie, no web storage, no id.
// Never throws and never waits for the network. Sends nothing with GPC/DNT, on /admin/, in mock mode or for bots.
import { mockEnabled } from './safe.js';

const URL_PATH = '/api/v1/stats';
const MAX_EVENTS = 20;
const MAX_BYTES = 1800; // the server limit is 2 KB
const FLUSH_MS = 3000;
const SOURCES = ['google', 'instagram', 'facebook', 'tiktok', 'viber'];
const BOT = /bot|crawl|spider|slurp|headless|lighthouse|preview|python|curl|wget|facebookexternalhit|phantom|selenium|playwright/i;

/** Pure: map a utm_source value or a referrer to the fixed list. The full referrer never leaves this function. */
export function sourceOf(search, referrer, ownHost) {
  let utm = '';
  try { utm = (new URLSearchParams(search).get('utm_source') ?? '').toLowerCase(); } catch { /* ignore */ }
  const named = (s) => SOURCES.find((x) => s === x || s.includes(x)) ?? null;
  if (utm) return named(utm) ?? (utm === 'direct' ? 'direct' : 'other');
  if (!referrer) return 'direct';
  let host = '';
  try { host = new URL(referrer).hostname.toLowerCase(); } catch { return 'other'; }
  if (!host || host === String(ownHost ?? '').toLowerCase()) return 'direct';
  if (/(^|\.)google\.[a-z.]+$/.test(host) || host === 'goo.gl') return 'google';
  if (/(^|\.)(instagram\.com|ig\.me)$/.test(host)) return 'instagram';
  if (/(^|\.)(facebook\.com|fb\.com|fb\.me|fb\.watch|messenger\.com)$/.test(host)) return 'facebook';
  if (/(^|\.)tiktok\.com$/.test(host)) return 'tiktok';
  if (/(^|\.)viber\.com$/.test(host)) return 'viber';
  return 'other';
}

/** Pure: true when nothing may be sent. `env` is { nav, path, search, hostname }. */
export function disabled({ nav = {}, path = '', search = '', hostname = '' } = {}) {
  if (nav.globalPrivacyControl === true || nav.doNotTrack === '1' || nav.doNotTrack === 'yes' || nav.msDoNotTrack === '1') return true;
  if (/^\/admin(\/|$)/.test(path)) return true;
  if (mockEnabled(search, hostname)) return true;
  if (nav.webdriver === true) return true;
  if (!nav.userAgent || BOT.test(nav.userAgent)) return true;
  return false;
}

const langOf = () => {
  const l = document.documentElement.lang;
  return l === 'en' ? 'en' : l === 'sr-Cyrl' ? 'sr-Cyrl' : 'sr-Latn';
};

let off = true;
let queue = [];
let timer = 0;
let langPending = false;
const seen = new Set();
const ONCE = /^(post_(started|step2|step3)|alert_dialog_opened)$/;

function send(events) {
  while (events.length) {
    let n = Math.min(events.length, MAX_EVENTS);
    let body = JSON.stringify({ events: events.slice(0, n) });
    while (n > 1 && body.length > MAX_BYTES) { n -= 1; body = JSON.stringify({ events: events.slice(0, n) }); }
    events = events.slice(n);
    try {
      const blob = new Blob([body], { type: 'application/json' });
      if (!(navigator.sendBeacon && navigator.sendBeacon(URL_PATH, blob))) {
        fetch(URL_PATH, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body, keepalive: true, credentials: 'omit' }).catch(() => {});
      }
    } catch { /* statistics never break the page */ }
  }
}

function flush() {
  clearTimeout(timer);
  timer = 0;
  if (off) return;
  if (langPending) { langPending = false; queue.push({ e: 'lang', d: langOf() }); }
  if (!queue.length) return;
  const out = queue;
  queue = [];
  send(out);
}

/** Counts one event. `d` is the dimension where the fixed list has one. Safe to call anywhere. */
export function track(e, d) {
  try {
    if (off) return;
    if (ONCE.test(e)) {
      const key = `${e}:${d ?? ''}`;
      if (seen.has(key)) return;
      seen.add(key);
    }
    queue.push(d == null ? { e } : { e, d });
    if (!timer) timer = setTimeout(flush, FLUSH_MS);
  } catch { /* ignore */ }
}

/** Call once at start. Queues the page-load events; they go out in the first batch. */
export function initStats() {
  try {
    off = disabled({ nav: navigator, path: location.pathname, search: location.search, hostname: location.hostname });
    if (off) return;
    const phone = Math.min(screen.width || innerWidth, innerWidth) < 768;
    queue.push({ e: 'page_open' }, { e: 'device', d: phone ? 'phone' : 'desktop' },
      { e: 'source', d: sourceOf(location.search, document.referrer, location.hostname) });
    langPending = true; // added to the first batch, when i18n has started
    timer = setTimeout(flush, FLUSH_MS);
    document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'hidden') flush(); });
    addEventListener('pagehide', flush);
  } catch { off = true; }
}
