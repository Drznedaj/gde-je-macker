// Regression tests, one per real bug. The story number is in the test name: `--grep 088` runs one of them.
// Each test fails when its fix is taken out (the proof is in the report of story 092).
import { test, expect, env, unique, freshPage, noteToken, allow } from '../lib/test.mjs';
import { createPost, waitPublic, publicPost, aiRequests, admin, SLOW } from '../lib/api.mjs';
import { openHome, publishViaWizard, finishPublish, openManageLink, acceptConfirms, turnOnAlerts, alertsState } from '../lib/ui.mjs';
import { alertCity } from '../lib/geo.mjs';
import { newSubscription, installFakePush } from '../lib/push.mjs';

const visible = async (request, page, body = {}) => {
  const post = await createPost(request, { page, photo: true, body: { name: unique('Reg'), ...body } });
  await waitPublic(request, post.id);
  return post;
};

test('071 the delete button works on the live CSP', async ({ request, browser }, testInfo) => {
  const post = await visible(request, undefined);
  const { page, context, w } = await freshPage(browser, testInfo);
  noteToken(page, post.manage_token);
  acceptConfirms(page);
  allow(page, /status of 404/); // the open list asks for the picture of the post that was just deleted
  const home = await page.goto('/');
  expect(home.headers()['content-security-policy']).toContain("script-src 'self'"); // the real Caddy header
  await openManageLink(page, `/#manage=${post.id}.${post.manage_token}`);
  await page.locator('#manage-dlg').getByRole('button', { name: 'Delete post' }).click();
  await expect(page.locator('#manage-dlg').getByText('The post has been deleted.')).toBeVisible();
  expect(await publicPost(request, post.id)).toBeNull();
  expect(await page.evaluate(() => window.__csp)).toEqual([]); // no policy violation on the way
  expect(w.problems).toEqual([]);
  await context.close();
});

test('072 the own alert spot is kept when the city or the location changes @chromium-only', async ({ browser }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'no push in WebKit');
  const sub = newSubscription();
  const { page, context, w } = await freshPage(browser, testInfo, { city: alertCity(testInfo, 2) });
  await installFakePush(context, sub);
  await openHome(page);
  const cell = await turnOnAlerts(page);
  await page.locator('#alerts-dlg').getByRole('button', { name: 'Close' }).click();
  // Browsing somewhere else must not move the spot.
  await page.locator('#area-btn').click();
  await page.locator('#city-q').fill('Subotica');
  await page.locator('#city-dlg').getByRole('button', { name: 'Subotica' }).click();
  await expect(page.locator('#area-btn')).toContainText('Subotica');
  // Story 109: closing a window takes its history entry with history.back(), which finishes a moment later. A reload started
  // before that is cancelled by the browser (net::ERR_ABORTED), so wait until the app's own history is back at its start.
  await page.waitForFunction(() => (history.state?.d ?? 0) === 0);
  await page.reload();
  expect((await alertsState(page)).places.map((p) => p.cell)).toEqual([cell]);
  await page.locator('#alerts-btn').click();
  await expect(page.locator('#alerts-dlg').getByText('Alerts are on for this device.')).toBeVisible();
  expect(w.problems).toEqual([]);
  await context.close();
});

for (const [os, ua] of [
  ['iPhone', 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 Instagram 330.0.0.0'],
  ['Android', 'Mozilla/5.0 (Linux; Android 13; Pixel 7 Build/TQ3A.230901.001; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/120.0.0.0 Mobile Safari/537.36 Instagram 330.0.0.0 Android'],
]) {
  test(`077 Instagram on ${os}: the alerts dialog gives instructions, not a dead bell`, async ({ browser }, testInfo) => {
    const { page, context, w } = await freshPage(browser, testInfo, { userAgent: ua });
    await openHome(page);
    await page.locator('#alerts-btn').click();
    const dlg = page.locator('#alerts-dlg');
    await expect(dlg).toContainText('Alerts cannot be turned on in the built-in browser');
    await expect(dlg.locator('.alerts-toggle')).toHaveCount(0);
    if (os === 'Android') await expect(dlg.getByRole('button', { name: 'Open in browser' })).toHaveAttribute('href', /^intent:\/\//);
    else await expect(dlg.locator('ol li')).toHaveCount(3);
    expect(w.problems).toEqual([]);
    await context.close();
  });
}

test('083 filters toggle only themselves, and only "Lost" is on at the start', async ({ page }) => {
  await openHome(page);
  const chip = (k) => page.locator(`button[data-chip=${k}]`);
  const states = async () => Object.fromEntries(await Promise.all(['lost', 'found', 'dog', 'cat', 'days7'].map(async (k) => [k, await chip(k).getAttribute('aria-pressed')])));
  expect(await states()).toEqual({ lost: 'true', found: 'false', dog: 'false', cat: 'false', days7: 'false' });
  for (const k of ['found', 'dog', 'cat', 'days7', 'lost']) {
    const before = await states();
    await chip(k).click();
    const after = await states();
    expect(after[k], `${k} toggled`).not.toBe(before[k]);
    for (const other of Object.keys(before).filter((x) => x !== k)) expect(after[other], `${other} must not change when ${k} is clicked`).toBe(before[other]);
  }
});

test('085 the exact place cannot be found by narrowing the map box', async ({ request }) => {
  const exact = { lat: 44.81249, lon: 20.46851 }; // rounds to 44.812, 20.469
  const post = await createPost(request, { photo: true, body: { name: unique('Place'), last_seen_point: exact } });
  await waitPublic(request, post.id);
  const list = async (w, s, e, n) => (await (await request.get(`/api/v1/posts?bbox=${w},${s},${e},${n}&limit=200`)).json()).filter((p) => p.id === post.id);
  const eps = 0.0001;
  // A box around the exact point, but not around the rounded one: the post is not in it.
  expect(await list(exact.lon - eps, exact.lat - eps, exact.lon + eps, exact.lat + eps)).toHaveLength(0);
  // A box around the rounded point finds it, and what it shows is the rounded point only.
  const found = await list(20.469 - eps, 44.812 - eps, 20.469 + eps, 44.812 + eps);
  expect(found).toHaveLength(1);
  expect(found[0].last_seen_point).toEqual({ lat: 44.812, lon: 20.469 });
  // Bisection: narrowing the box around the exact point never ends at it.
  let [w, s, e, n] = [20.46, 44.8, 20.48, 44.82];
  for (let i = 0; i < 12; i++) {
    const midLon = (w + e) / 2; const midLat = (s + n) / 2;
    const quarters = [[w, s, midLon, midLat], [midLon, s, e, midLat], [w, midLat, midLon, n], [midLon, midLat, e, n]];
    const hit = [];
    for (const q of quarters) if ((await list(...q)).length) hit.push(q);
    if (!hit.length) break;
    [w, s, e, n] = hit[0];
  }
  // The box the search ends in must contain the rounded point and must not be narrowed onto the exact one.
  expect(20.469 >= w - 1e-9 && 20.469 <= e + 1e-9 && 44.812 >= s - 1e-9 && 44.812 <= n + 1e-9).toBe(true);
  // And a single post answer shows the rounded point too.
  expect((await publicPost(request, post.id)).last_seen_point).toEqual({ lat: 44.812, lon: 20.469 });
});

test('087 statistics are saved after opening the post form (see 70-stats: all event names)', async ({ request }) => {
  // The browser flow is in 70-stats.spec.mjs ("a full visit"); here the two events behind the bug, sent the way the page sends them.
  const UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36';
  const read = async () => { const s = await admin.stats(request, 7); return ['post_step2', 'post_step3'].map((e) => (s.events?.[e] ?? []).reduce((a, x) => a + (x.n ?? 0), 0)); };
  const before = await read();
  const res = await request.post('/api/v1/stats', { data: { events: [{ e: 'post_step2', d: 'lost' }, { e: 'post_step3', d: 'found' }] }, headers: { 'user-agent': UA } });
  expect(res.status()).toBe(204);
  await expect.poll(async () => { const now = await read(); return [now[0] > before[0], now[1] > before[1]]; }, { timeout: 60_000, intervals: SLOW }).toEqual([true, true]);
});

test('088 the public link comes first, the private link is marked; deleted and offline links say the right thing', async ({ page, request, browser }, testInfo) => {
  allow(page, /status of 404/); // the new post's picture is not served until the check approves it
  await openHome(page);
  const post = await publishViaWizard(page, { kind: 'lost', photo: true, name: unique('Link') });
  const order = await page.evaluate(() => {
    const share = document.querySelector('#tk-share .share-block');
    const priv = document.querySelector('#wz-done .private-block');
    return { before: !!(share.compareDocumentPosition(priv) & Node.DOCUMENT_POSITION_FOLLOWING), lock: !!priv.querySelector('svg.lock'), warn: priv.textContent };
  });
  expect(order.before).toBe(true); // "Share this post" first
  expect(order.lock).toBe(true);
  expect(order.warn).toContain('Do not send it to anyone');
  await expect(page.locator('#tk-share .share-block input')).toHaveValue(`${env.base}/p/${post.id}`);
  await expect(page.locator('#tk-share .share-note')).toContainText('goes through a short check'); // text since story 075: the post is published at once and checked
  expect(await page.locator('#tk-link').inputValue()).toContain('#manage=');
  await finishPublish(page);
  await waitPublic(request, post.id);

  // The link on another device: whose link it is, with a way to the public post.
  const owner = await freshPage(browser, testInfo);
  noteToken(owner.page, post.token);
  await openManageLink(owner.page, `/#manage=${post.id}.${post.token}`);
  await expect(owner.page.locator('#manage-dlg .private-line')).toContainText('private link');
  await owner.page.locator('#manage-dlg .private-line').getByRole('button', { name: 'Open the public post' }).click();
  await expect(owner.page.locator('.pp-name')).toBeVisible();

  // Offline (the check cannot be made): "try again", never "deleted".
  const offline = await freshPage(browser, testInfo);
  noteToken(offline.page, post.token);
  allow(offline.page, /net::ERR|Failed to load resource/);
  await offline.context.route('**/api/v1/posts/*/manage', (r) => r.abort());
  await offline.page.goto(`/#manage=${post.id}.${post.token}`);
  await expect(offline.page.locator('#manage-dlg')).toContainText("can't check the link right now");
  await expect(offline.page.locator('#manage-dlg')).not.toContainText('deleted');

  // Deleted: says so, with a way back to the map.
  await request.delete(`/api/v1/posts/${post.id}`, { headers: { 'x-manage-token': post.token } });
  const gone = await freshPage(browser, testInfo);
  noteToken(gone.page, post.token);
  allow(gone.page, /status of (401|404|410)/);
  await gone.page.goto(`/#manage=${post.id}.${post.token}`);
  await expect(gone.page.locator('#manage-dlg')).toContainText('deleted or the link is no longer valid');
  for (const f of [owner, offline, gone]) { expect(f.w.problems).toEqual([]); await f.context.close(); }
});

test('090 a photo and no description: the AI is told that missing text is no reason to hold, and gets only the four fields', async ({ request }) => {
  const name = unique('PhotoOnly');
  const post = await createPost(request, { photo: true, body: { name, kind: 'found', species: 'cat' } }); // no description
  // A post is listed at once and checked a moment later: wait until the AI has been asked.
  await expect.poll(async () => (await aiRequests(request)).filter((r) => r.postData?.name === name).length, { timeout: 30_000 }).toBe(1);
  const asked = (await aiRequests(request)).filter((r) => r.postData?.name === name);
  expect(Object.keys(asked[0].postData).sort()).toEqual(['description', 'kind', 'name', 'species']); // nothing else is sent (no place, contact or chip)
  expect(asked[0].postData.description).toBe('');
  expect(asked[0].photos).toBe(1);
  expect(asked[0].system).toContain('A missing description, name, place or date is never a reason to hold or reject');
  expect(asked[0].system).toContain('A post with an empty description and an ordinary photo of an animal is approved');
  expect(asked[0].system).toContain('A post with no photo and no description is held');

  // A post that is still being checked (or held) gets a page that does not claim the pet was found.
  const held = await createPost(request, { photo: true, body: { name: unique('HeldPage'), description: '[[hold]]' } });
  await expect.poll(async () => (await admin.queue(request)).posts.some((p) => p.id === held.id), { timeout: 40_000, intervals: SLOW }).toBe(true);
  const page404 = await request.get(`/p/${held.id}`);
  expect(page404.status()).toBe(404);
  expect(await page404.text()).toContain('Možda još čeka proveru');
});

test('091 a shared link opens straight on the post: no home screen, no location question, back leaves at once', async ({ browser, request }, testInfo) => {
  const post = await visible(request, undefined);
  const { page, context, w } = await freshPage(browser, testInfo, { city: null });
  // The map code and the tiles never arrive.
  await context.route(/\/vendor\/maplibre-gl\.js|\/tiles\//, (r) => r.abort());
  allow(page, /net::ERR|Failed to load resource|maplibregl/);
  await page.addInitScript(() => {
    window.__home = false;
    const look = () => {
      if (document.querySelector('.pp-name')) return; // the post is shown: from here on the page may show the map beside it (desktop)
      // The home counts as seen when its header is what the visitor sees at that spot (not covered by the post page).
      // (On a wide screen the search bar stays by design; the filters, the list and the buttons never show.)
      const parts = ['.chips', '#sheet', '.actions'];
      if (innerWidth < 768) parts.push('.chrome');
      for (const sel of parts) {
        const c = document.querySelector(sel);
        if (!c || !c.getClientRects().length) continue;
        const r = c.getBoundingClientRect();
        const top = document.elementFromPoint(r.left + r.width / 2, r.top + Math.min(r.height / 2, 20));
        if (top && c.contains(top)) window.__home = true;
      }
      requestAnimationFrame(look);
    };
    requestAnimationFrame(look);
  });
  await page.goto('about:blank');
  await page.goto(`/p/${post.id}`); // the share page, which sends the browser on to the post
  await expect(page.locator('.pp-name')).toHaveText(post.name);
  expect(await page.evaluate(() => typeof maplibregl)).toBe('undefined'); // shown without the map
  expect(await page.evaluate(() => window.__home)).toBe(false); // the home screen was never visible
  await expect(page.locator('#city-dlg')).toHaveCount(0); // no location question over the post
  await page.goBack(); // one press leaves the site (no loop through /p/{id})
  await expect(page).toHaveURL('about:blank');
  expect(w.problems).toEqual([]);
  await context.close();
});

test('091 the post is shown before a slow map arrives, and "Back" goes to the map', async ({ browser, request }, testInfo) => {
  const post = await visible(request, undefined);
  const { page, context, w } = await freshPage(browser, testInfo, { city: 'beograd' });
  let release;
  const gate = new Promise((r) => { release = r; });
  await context.route(/\/vendor\/maplibre-gl\.js/, async (r) => { await gate; await r.continue(); });
  await page.goto(`/#/p/${post.id}`, { waitUntil: 'commit' }); // (the load event waits for the held script)
  await expect(page.locator('.pp-name')).toHaveText(post.name); // while the map code is still held back
  expect(await page.evaluate(() => typeof maplibregl)).toBe('undefined');
  release();
  await expect.poll(() => page.evaluate(() => typeof maplibregl)).toBe('object');
  await page.locator('.pp-back').click();
  await expect(page.locator('#list button.item', { hasText: post.name })).toBeVisible();
  expect(w.problems).toEqual([]);
  await context.close();
});

test('091 the location question comes only once the visitor goes to the map', async ({ browser, request }, testInfo) => {
  const post = await visible(request, undefined);
  const { page, context, w } = await freshPage(browser, testInfo, { city: null });
  await page.goto(`/#/p/${post.id}`);
  await expect(page.locator('.pp-name')).toHaveText(post.name);
  await page.waitForFunction(() => typeof maplibregl !== 'undefined');
  await expect(page.locator('#city-dlg')).toHaveCount(0);
  await page.locator('.pp-back').click();
  await expect(page.locator('#city-dlg')).toBeVisible({ timeout: 20_000 }); // now it asks (location is denied here, so the picker)
  expect(w.problems).toEqual([]);
  await context.close();
});

// ---- Story 109: the app stays honest when the map or the network is late ----
const LISTED = /^(\d+ posts in view|No posts in this area\.)$/;
const isPostsList = (r) => /\/api\/v1\/posts\?/.test(r.url());
const localStamp = () => {
  const d = new Date(Date.now() - 3600_000);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
};
const toStep2 = async (page) => {
  await page.locator('#act-lost').click();
  await expect(page.locator('#post-dlg')).toBeVisible();
  await page.locator('#post-dlg input[name=species][value=cat]').check({ force: true });
  await page.locator('#wz-next').click();
  await expect(page.locator('#wz-2')).toBeVisible();
};

test('109 the map library is 6 seconds late while the form is open: the list comes first, the map by itself', async ({ page }) => {
  await page.route(/\/vendor\/maplibre-gl\.js/, async (r) => { await new Promise((ok) => setTimeout(ok, 6000)); await r.continue(); });
  const listed = page.waitForResponse(isPostsList, { timeout: 5000 }); // before the library is there
  await page.goto('/', { waitUntil: 'commit' });
  await listed;
  await expect(page.locator('#status')).toHaveText(LISTED);
  await toStep2(page);
  await expect(page.locator('#wz-map')).toContainText('The map is loading');
  const when = localStamp();
  await page.locator('#post-form input[name=last_seen_at]').fill(when);
  await expect(page.locator('#wz-map canvas')).toBeVisible({ timeout: 25_000 }); // appears by itself
  await expect(page.locator('#wz-map .wz-map-msg')).toHaveCount(0);
  await expect(page.locator('#post-form input[name=last_seen_at]')).toHaveValue(when); // what was entered stays
  await page.locator('#wz-map').click();
  await expect(page.locator('#pin-text')).toContainText(/\d/);
});

const noMapCase = (title, setup) => test(title, async ({ page, context }) => {
  allow(page, /maplibre-gl|ERR_FAILED/);
  await setup(page);
  await context.grantPermissions(['geolocation']);
  await context.setGeolocation({ latitude: 44.81, longitude: 20.46 });
  const listed = page.waitForResponse(isPostsList, { timeout: 15_000 });
  await page.goto('/');
  await listed; // the list asks the server without a map
  await expect(page.locator('#status')).toHaveText(LISTED);
  await expect(page.locator('#map .map-msg')).toContainText('The map cannot be shown');
  await toStep2(page);
  await expect(page.locator('#wz-map')).toContainText('My location');
  await expect(page.locator('#wz-2 [data-i18n="wiz.map_hint"]')).toBeHidden(); // no "tap the map" without a map
  await page.locator('#wz-locate').click();
  await expect(page.locator('#pin-text')).toContainText(/\d/); // the place is set without a map
});

noMapCase('109 the map library is blocked: one line says so, the list works, "My location" sets the place', async (page) => {
  await page.route(/\/vendor\/maplibre-gl\.js/, (r) => r.abort());
});
noMapCase('109 no WebGL: one line says so, the list works, "My location" sets the place', async (page) => {
  await page.addInitScript(() => {
    const get = HTMLCanvasElement.prototype.getContext;
    HTMLCanvasElement.prototype.getContext = function (type, ...a) { return /webgl/i.test(type) ? null : get.call(this, type, ...a); };
  });
});

test('109 a post page with no connection or a server error says so and has "Try again"; only a 404 says "not available"', async ({ request, page }) => {
  const post = await visible(request, undefined);
  allow(page, new RegExp(`/api/v1/posts/${post.id}`)); // the browser logs the failed requests
  // The list behind the page must not hold the post (a retry would then find it there instead of asking the server).
  allow(page, /\/api\/v1\/posts\?/);
  await page.route(/\/api\/v1\/posts\?/, (r) => r.abort());
  let calls = 0;
  await page.route(new RegExp(`/api/v1/posts/${post.id}$`), async (r) => {
    calls++;
    if (calls === 1) await r.abort('internetdisconnected');
    else if (calls === 2) await r.fulfill({ status: 500, body: 'oops' });
    else await r.continue();
  });
  await page.goto(`/#/p/${post.id}`);
  await expect(page.getByRole('heading', { name: 'No internet connection' })).toBeVisible();
  await expect(page.getByText('This post is not available right now')).toHaveCount(0);
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('heading', { name: 'Server problem' })).toBeVisible();
  await expect(page.getByText('This post is not available right now')).toHaveCount(0);
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.locator('.pp-name')).toHaveText(post.name);
  // A post the server does not know: that is the "not available" text, without a retry button.
  const missing = crypto.randomUUID();
  allow(page, new RegExp(`/api/v1/posts/${missing}`));
  await page.goto(`/#/p/${missing}`);
  await expect(page.getByRole('heading', { name: 'This post is not available right now' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(0);
});

test('109 with browser storage blocked the app starts, shows the map and the list, and switches language', async ({ browser }, testInfo) => {
  const { page, context, w } = await freshPage(browser, testInfo, { city: null, lang: null });
  await page.addInitScript(() => {
    for (const k of ['localStorage', 'sessionStorage']) {
      Object.defineProperty(window, k, { configurable: true, get() { throw new DOMException('blocked', 'SecurityError'); } });
    }
  });
  await page.goto('/?lang=en&city=beograd');
  await expect(page.locator('#map .maplibregl-canvas')).toBeVisible();
  await expect(page.locator('#status')).toHaveText(LISTED, { timeout: 20_000 });
  await page.locator('#lang-btn').click(); // the language choice is not saved, and does not throw
  await expect(page.locator('#lang-btn')).not.toHaveText('EN');
  expect(w.problems).toEqual([]);
  await context.close();
});

// ---- Story 109, fix round 2 ----
// The two tests that use it are @chromium-only: in WebKit the CSP watcher reported the browser's own inspector script (cause not found).
// Remember how the map was made and keep the instances: the test can then see the first view and move the map.
const trackMaps = (page, { moveAtStyle } = {}) => page.addInitScript((move) => {
  let lib;
  Object.defineProperty(window, 'maplibregl', {
    configurable: true,
    get: () => lib,
    set(v) {
      const Base = v.Map;
      v.Map = class extends Base {
        constructor(o) {
          super(o);
          (window.__maps ??= []).push(this);
          (window.__first ??= []).push({ hasBounds: !!o.bounds, center: o.center, zoom: o.zoom });
          this.once('load', () => { window.__loadedAt = performance.now(); });
          if (move) this.once('style.load', () => this.jumpTo({ center: move, zoom: 9 }));
        }
      };
      lib = v;
    },
  });
}, moveAtStyle ?? null);

test('109 the first map view is the saved city, never all of Serbia @chromium-only', async ({ browser }, testInfo) => {
  const { page, context, w } = await freshPage(browser, testInfo, { city: 'beograd' });
  await trackMaps(page);
  await page.goto('/');
  await page.waitForFunction(() => window.__first?.length > 0);
  const first = await page.evaluate(() => window.__first[0]);
  expect(first.hasBounds).toBe(false);
  expect(Math.abs(first.center[0] - 20.46)).toBeLessThan(0.3);
  expect(Math.abs(first.center[1] - 44.8)).toBeLessThan(0.3);
  await context.close();
  expect(w.problems).toEqual([]);
});

test('109 a map moved by the person before it finished loading stays where it was put @chromium-only', async ({ browser }, testInfo) => {
  const { page, context, w } = await freshPage(browser, testInfo, { city: 'beograd' });
  await trackMaps(page, { moveAtStyle: [21.9, 43.32] }); // Nis, while Belgrade is the saved city
  await page.goto('/');
  await page.waitForFunction(() => window.__loadedAt > 0, null, { timeout: 30_000 });
  const c = await page.evaluate(() => window.__maps[0].getCenter());
  expect(Math.abs(c.lng - 21.9)).toBeLessThan(0.05);
  expect(Math.abs(c.lat - 43.32)).toBeLessThan(0.05);
  await context.close();
  expect(w.problems).toEqual([]);
});

test('109 the form map appears while the big map still waits for its tiles; the big map says it is loading', async ({ page }) => {
  // The tiles file "exists" (the check passes) but never answers: the big map never finishes loading.
  await page.route(/\/tiles\/serbia\.pmtiles/, (r) => (r.request().method() === 'HEAD' ? r.fulfill({ status: 200, body: '' }) : new Promise(() => {})));
  await page.goto('/');
  await expect(page.locator('#status')).toHaveText(LISTED, { timeout: 20_000 });
  await expect(page.locator('#map .map-off')).toContainText('The map is loading', { timeout: 10_000 });
  await toStep2(page);
  await expect(page.locator('#wz-map canvas')).toBeVisible({ timeout: 15_000 });
  await expect(page.locator('#wz-map .wz-map-msg')).toHaveCount(0);
});

for (const [label, size] of [['phone', { width: 375, height: 812 }], ['desktop', { width: 1280, height: 800 }]]) {
  test(`109 the "map cannot be shown" line is on top and in the free part of the map (${label})`, async ({ page }) => {
    allow(page, /maplibre-gl|ERR_FAILED/);
    await page.setViewportSize(size);
    await page.route(/\/vendor\/maplibre-gl\.js/, (r) => r.abort());
    await page.goto('/');
    const line = page.locator('#map .map-off');
    await expect(line).toContainText('The map cannot be shown');
    const box = await line.boundingBox();
    expect(box.x).toBeGreaterThanOrEqual(size.width >= 768 ? 400 : 0); // not under the side panel
    const onTop = await line.evaluate((n) => {
      const r = n.getBoundingClientRect();
      const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
      return n === hit || n.contains(hit);
    });
    expect(onTop).toBe(true);
    if (size.width < 768) {
      const chips = await page.locator('.chips').boundingBox();
      expect(box.y).toBeGreaterThanOrEqual(chips.y + chips.height - 1); // under the filter buttons
    }
  });
}

test('109 without a map and with the location refused, the text says to allow it in the browser settings', async ({ page }) => {
  allow(page, /maplibre-gl|ERR_FAILED/);
  await page.route(/\/vendor\/maplibre-gl\.js/, (r) => r.abort());
  await page.goto('/');
  await expect(page.locator('#map .map-off')).toContainText('The map cannot be shown');
  await toStep2(page);
  await page.evaluate(() => {
    navigator.geolocation.getCurrentPosition = (ok, fail) => fail({ code: 1, message: 'denied' });
  });
  await page.locator('#wz-locate').click();
  await expect(page.locator('#e-pin')).toContainText('Allow it in your browser settings');
  await expect(page.locator('#e-pin')).not.toContainText('Tap the map');
});

test('109 a post link opened cold loads the list behind the post page', async ({ request, page }) => {
  const post = await visible(request, undefined);
  const listed = page.waitForResponse(isPostsList, { timeout: 15_000 });
  await page.goto(`/#/p/${post.id}`);
  await listed;
  await expect(page.locator('.pp-name')).toHaveText(post.name);
  await expect(page.locator('#status')).toHaveText(LISTED, { timeout: 15_000 });
});
