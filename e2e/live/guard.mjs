// Story 093: the read-only guard of the live smoke check.
//  - Every request of every page that is not GET or HEAD is stopped BEFORE it leaves the browser and recorded (context route;
//    service workers are blocked in the config, so nothing bypasses it; sendBeacon goes through the same route).
//  - The statistics endpoint is blocked too, but that expected block is not an error (it is counted, so the self-test can see it).
//  - Any other write attempt fails the test. Console errors and page errors fail the test, except the blocked statistics call.
// Nothing from a real post may reach a log: messages name the check, and every address is cut down by redact().
import { test as base, expect } from '@playwright/test';
import { IS_LIVE } from './target.mjs';

export { expect };
const STATS_PATH = '/api/v1/stats'; // web/js/stats.js: sendBeacon(URL_PATH) with fetch(POST, keepalive) as the fallback

/** Any address piece of 12 or more characters (post ids, tokens, file names) becomes <id>. */
export const redact = (s) => String(s ?? '')
  .replace(/(\/p\/)[^/\s?#"')]*/g, '$1<id>') // every id after /p/, whatever its length
  .replace(/(?<=[^/]\/)[^/\s?#"')]{12,}/g, '<id>');

const guards = new WeakMap();
export const guardOf = (context) => guards.get(context);

export const test = base.extend({
  context: async ({ context }, use) => {
    const g = { writes: [], statsBlocked: 0 };
    guards.set(context, g);
    // Saved city and language (as a returning visitor has), so that no location question opens. Device storage only, nothing is sent.
    await context.addInitScript(() => {
      try { localStorage.setItem('gjm.city', 'beograd'); localStorage.setItem('gjm.lang', 'en'); } catch { /* storage blocked */ }
    });
    await context.route('**/*', (route) => {
      const req = route.request();
      const method = req.method();
      if (method === 'GET' || method === 'HEAD') return route.continue();
      let p = '';
      try { p = new URL(req.url()).pathname; } catch { /* keep empty */ }
      if (p === STATS_PATH) { g.statsBlocked += 1; return route.abort('blockedbyclient'); }
      g.writes.push(`${method} ${redact(p)}`);
      return route.abort('blockedbyclient');
    });
    await use(context);
  },

  page: async ({ page, context }, use) => {
    const problems = [];
    page.on('console', (m) => {
      if (m.type() !== 'error') return;
      const url = m.location()?.url ?? '';
      // The blocked statistics call (the only expected error): "Failed to load resource" for exactly this address.
      if (/Failed to load resource/.test(m.text()) && url.endsWith(STATS_PATH)) return;
      // The throwaway stack has no map tiles file (the map checks for it with a HEAD request); the live site must have it.
      if (!IS_LIVE && /Failed to load resource/.test(m.text()) && /\/tiles\//.test(url)) return;
      // Only a category and the cut-down path: the text of the error could carry page content.
      let where = '';
      try { where = redact(new URL(url).pathname); } catch { /* no address */ }
      problems.push(`console error (${/Failed to load resource/.test(m.text()) ? 'a resource failed to load' : 'script or CSP error'}) at ${where || 'unknown address'}`);
    });
    page.on('pageerror', () => problems.push('page error (script exception, text left out on purpose)'));
    await use(page);
    const g = guards.get(context);
    expect(g.writes, 'the page tried to send a write request (the guard stopped it)').toEqual([]);
    expect(problems, 'console errors or page errors').toEqual([]);
  },
});

/** Get without following redirects and without failing on a status. Only GET exists here: this helper cannot write. */
export const get = (request, url, opts = {}) => request.get(url, { maxRedirects: 0, ...opts });
