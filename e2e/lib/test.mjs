// Shared test setup (story 092). Every page opened through these tests is watched, and the test FAILS when
//   - the page logs a console error or throws, or the browser reports a Content-Security-Policy violation,
//   - the page asks a host other than the test site (a foreign request),
//   - a manage token appears in a URL that was requested, or in the body of a statistics request.
// (The server and Caddy logs are checked for tokens once, after the whole run, by run.mjs.)
// Tests that expect an error say so: `allow(page, /pattern/)`.
import fs from 'node:fs';
import { test as base, expect } from '@playwright/test';

export { expect };
export const BASE = process.env.E2E_BASE_URL ?? '';
export const env = {
  base: BASE,
  ai: process.env.E2E_AI_URL ?? '',
  push: process.env.E2E_PUSH_URL ?? '',
  adminUser: process.env.E2E_ADMIN_USER ?? '',
  adminPass: process.env.E2E_ADMIN_PASS ?? '',
  adminToken: process.env.E2E_ADMIN_TOKEN ?? '',
  photoDir: process.env.E2E_PHOTO_DIR ?? '',
  tokensFile: process.env.E2E_TOKENS_FILE ?? '',
  tiles: process.env.E2E_TILES === '1',
};

const host = BASE ? new URL(BASE).host : '';
const watchers = new WeakMap();

/** Remember a manage token: this test must never send it in a URL, and the logs must never contain it. */
export function noteToken(page, token) {
  if (!token) return;
  watchers.get(page)?.tokens.add(token);
  if (env.tokensFile) { try { fs.appendFileSync(env.tokensFile, `${token}\n`); } catch { /* the log check is then skipped for this token */ } }
}

/** This test expects a console error / page error matching `re` (a regular expression). */
export function allow(page, re) { watchers.get(page)?.allowed.push(re); }

/** Problems seen so far (empty when all is well). */
export const problems = (page) => [...(watchers.get(page)?.problems ?? [])];

function watch(page, label = 'page') {
  const w = {
    raw: [], refusals: [], inspector: 0, tokens: new Set(), allowed: [], pending: [],
    // WebKit's inspector injects a stylesheet into the page; the browser then logs a "Refused to apply a stylesheet"
    // console error without a source, next to a CSP report from web-inspector://. One such refusal is dropped per
    // inspector report; a refusal without a report (a real one from the site) still counts.
    get problems() { return [...this.raw, ...this.refusals.slice(Math.max(0, this.inspector))]; },
  };
  watchers.set(page, w);
  const bad = (what) => { w.raw.push(`${label}: ${what}`); };
  const okText = (s) => w.allowed.some((re) => re.test(s));
  page.on('console', (m) => {
    if (m.type() === 'log' && /^gjm-inspector-csp /.test(m.text())) { w.inspector++; return; }
    if (m.type() !== 'error') return;
    const text = m.text();
    const url = m.location()?.url ?? '';
    // The report may reach us as "CSP violation: style-src-elem inline" whose source is WebKit's inspector script
    // (web-inspector://...): that is the inspector, not the site. Counted like the logged report above.
    if (/^CSP violation: /.test(text) && url.startsWith('web-inspector://')) { w.inspector++; return; }
    if (/^Refused to apply a stylesheet because/.test(text)) { w.refusals.push(`${label}: console error: ${text} (${url})`); return; }
    // The map checks for the tiles file with a HEAD request; a stack without tiles answers 404, which the browser logs.
    if (/Failed to load resource/.test(text) && /\/tiles\//.test(url)) return;
    // Known behaviour, listed in the report of story 092: a new post is on the list at once, but its picture is served
    // only after the check approved it. Tests run in parallel, so any open list can hold another test's new post.
    // So a picture 404 is accepted only when it is a post still being checked: the same address must answer 200
    // within 40 seconds (the check is done). A picture that stays 404 is a real problem.
    if (/status of 404/.test(text) && /\/api\/v1\/media\//.test(url)) {
      const p = (async () => {
        for (let i = 0; i < 40; i++) {
          try { if ((await page.context().request.get(url)).status() === 200) return; } catch { return; } // page or context closed: nothing to check
          await new Promise((r) => setTimeout(r, 1000));
        }
        // Still 404: fine when the post was held, rejected or deleted meanwhile (then it is gone from the public list).
        // A post that is still listed (pending or approved) with a picture that stays 404 is a real problem.
        try {
          const name = new URL(url).pathname;
          const list = await (await page.context().request.get(new URL('/api/v1/posts?bbox=18.5,42.1,23.1,46.3&limit=500', url).href)).text();
          if (!list.includes(name)) return;
        } catch { return; }
        bad(`picture still 404 after 40 seconds although its post is listed: ${url}`);
      })();
      w.pending.push(p);
      return;
    }
    // On the iPhone browser the map library prints an error with no text when a page is left while it is still loading.
    // That one error is kept aside for 1 second: dropped only if the same page is left in that time, else it counts.
    if (text === 'Error' && url.endsWith('/vendor/maplibre-gl.js')) {
      w.pending.push(new Promise((resolve) => {
        const entry = { resolve, timer: setTimeout(() => { held.delete(entry); bad(`console error: ${text} (${url})`); resolve(); }, 1000) };
        held.add(entry);
      }));
      return;
    }
    if (okText(text) || okText(url)) return;
    bad(`console error: ${text} (${url})`);
  });
  const held = new Set();
  const leave = () => { for (const e of held) { clearTimeout(e.timer); e.resolve(); } held.clear(); };
  page.on('framenavigated', (f) => { if (f === page.mainFrame()) leave(); });
  page.on('close', leave);
  page.on('pageerror', (e) => { if (!okText(String(e?.message ?? e))) bad(`page error: ${e?.message ?? e}`); });
  page.on('request', (r) => {
    const u = r.url();
    if (/^(data|blob|about):/.test(u)) return;
    let parsed;
    try { parsed = new URL(u); } catch { return; }
    if (parsed.host !== host) { bad(`request to a foreign host: ${parsed.host}`); return; }
    for (const t of w.tokens) {
      if (u.includes(t)) bad('a manage token is in a requested URL');
      if (/\/stats(\?|$)/.test(parsed.pathname) && (r.postData() ?? '').includes(t)) bad('a manage token is in a statistics request');
    }
  });
  page.on('response', async (res) => {
    // The token is shown once, in the answer to POST /posts: from then on this page must not send it anywhere in a URL.
    const req = res.request();
    if (req.method() === 'POST' && /\/api\/v1\/posts$/.test(new URL(res.url()).pathname) && res.status() === 201) {
      try { noteToken(page, (await res.json()).manage_token); } catch { /* not JSON */ }
    }
  });
  return w;
}

const INIT = ({ city, lang }) => {
  try {
    if (city && !localStorage.getItem('gjm.city')) localStorage.setItem('gjm.city', city);
    if (lang && !localStorage.getItem('gjm.lang')) localStorage.setItem('gjm.lang', lang);
  } catch { /* storage blocked */ }
  window.__csp = [];
  addEventListener('securitypolicyviolation', (e) => {
    if (String(e.blockedURI).startsWith('web-inspector://') || String(e.sourceFile).startsWith('web-inspector://')) { console.log('gjm-inspector-csp ' + e.violatedDirective); return; } // WebKit's own inspector script, not the site (story 110)
    window.__csp.push(`${e.violatedDirective} ${e.blockedURI}`);
    console.error(`CSP violation: ${e.violatedDirective} ${e.blockedURI}`);
  });
};

export const test = base.extend({
  // Options: `city` is the saved city (so no location question opens); `lang` the saved language; null = leave unset.
  city: ['beograd', { option: true }],
  lang: ['en', { option: true }],
  // Statistics are off in automated browsers (webdriver flag, "headless" in the user agent). A test that needs them sets this.
  statsOn: [false, { option: true }],

  context: async ({ context, city, lang, statsOn }, use) => {
    await context.addInitScript(INIT, { city, lang });
    if (statsOn) await context.addInitScript(() => { Object.defineProperty(navigator, 'webdriver', { get: () => false }); });
    await use(context);
  },

  page: async ({ page }, use, testInfo) => {
    const w = watch(page);
    await use(page);
    await Promise.all(w.pending); // picture checks that are still waiting for an approval
    if (testInfo.status === testInfo.expectedStatus || testInfo.status === 'passed') {
      expect(w.problems, 'unexpected console errors, CSP violations, foreign requests or leaked tokens').toEqual([]);
    }
  },
});

/** A second, fresh browser profile (no saved token, no saved city unless given). Closed by the caller. */
export async function freshPage(browser, testInfo, { city = 'beograd', lang = 'en', statsOn = false, ...extra } = {}) {
  const u = testInfo.project.use;
  const opts = {};
  for (const k of ['viewport', 'userAgent', 'isMobile', 'hasTouch', 'deviceScaleFactor', 'ignoreHTTPSErrors', 'baseURL']) if (u[k] !== undefined) opts[k] = u[k];
  const context = await browser.newContext({ ...opts, ...extra });
  await context.addInitScript(INIT, { city, lang });
  if (statsOn) await context.addInitScript(() => { Object.defineProperty(navigator, 'webdriver', { get: () => false }); });
  const page = await context.newPage();
  const w = watch(page, 'fresh page');
  const close = context.close.bind(context);
  context.close = async (...a) => { await Promise.all(w.pending); return close(...a); }; // picture checks finish first
  return { page, context, w };
}

export const unique = (prefix = 'E2E') => `${prefix}-${Math.random().toString(36).slice(2, 8)}`;
