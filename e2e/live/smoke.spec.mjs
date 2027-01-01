// Story 093: what a visitor sees on the live site, right after a release. READ ONLY (guard.mjs): never writes, never logs in.
// Messages name the check, never the content: nothing of a real post (name, photo, id) goes to a log.
import { test, expect, get, guardOf } from './guard.mjs';
import { HOST, IS_LIVE, BREAK } from './target.mjs';

const CANVAS = '#map .maplibregl-canvas';
const settled = (page) => expect(page.locator('#status'), 'the list status text appears').not.toHaveText(/^$|Loading/, { timeout: 30_000 });

test('home: map canvas, and the list or its honest empty text', async ({ page, context }) => {
  const res = await page.goto('/');
  expect(res?.status(), 'home answers 200').toBe(200);
  await expect(page.locator(CANVAS), 'the map canvas shows').toBeVisible({ timeout: 30_000 });
  await settled(page);
  const items = await page.locator('#list button.item').count();
  if (items === 0) await expect(page.locator('#status'), 'an empty list says so').toHaveText(/No posts in this area/);
  // Self-test only (selftest.spec.mjs): a page that tries to write, and a page that sends statistics.
  if (BREAK === 'write') await page.evaluate(() => fetch('/api/v1/posts', { method: 'POST', body: '{}' }).catch(() => {}));
  if (BREAK === 'stats') {
    await page.evaluate(() => navigator.sendBeacon('/api/v1/stats', new Blob(['{}'], { type: 'application/json' })));
    await expect.poll(() => guardOf(context).statsBlocked, { message: 'the statistics call reached the guard' }).toBeGreaterThan(0);
    console.log('SMOKE: the statistics request was blocked and did not count as an error');
  }
});

test('city picker opens', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator(CANVAS), 'the map canvas shows').toBeVisible({ timeout: 30_000 });
  await page.locator('#area-btn').click();
  await expect(page.locator('#city-dlg'), 'the city picker is open').toBeVisible();
  await expect(page.locator('#city-q'), 'the city search field is there').toBeVisible();
  await page.keyboard.press('Escape'); // nothing is picked
  await expect(page.locator('#city-dlg'), 'the city picker closes').toBeHidden();
});

test('an existing post opens through its share address (skipped when the list is empty)', async ({ page }) => {
  const listed = page.waitForResponse((r) => /\/api\/v1\/posts\?/.test(r.url()) && r.request().method() === 'GET', { timeout: 30_000 }).catch(() => null);
  await page.goto('/');
  await settled(page);
  await listed; // the status can say "empty" before the list has arrived: wait for the list request, then give the page a moment to draw it
  const first = page.locator('#list button.item').first();
  await first.waitFor({ timeout: 5_000 }).catch(() => {}); // an empty list waits the 5 seconds out, then the check is skipped
  if (await first.count() === 0) {
    console.log('SMOKE: no post in the list, the post page check is skipped');
    test.skip(true, 'no post in the list');
    return;
  }
  const id = await first.getAttribute('data-id');
  expect(id, 'a list item carries its id').toBeTruthy();
  let status = 0;
  try {
    status = (await page.goto(`/p/${id}`))?.status() ?? 0; // the error of a failed navigation would name the address: keep it out of the log
  } catch { throw new Error('the post page could not be opened (details left out on purpose: it is a real post)'); }
  expect(status, 'the post page answers 200').toBe(200);
  // Count and evaluate only: a failing visibility assertion could print the element (the post name) into the public log.
  let hasHeading = false;
  for (let i = 0; i < 20 && !hasHeading; i++) { // the page fills the heading after it loads: poll up to 10 s
    try { hasHeading = await page.locator('h1').first().evaluate((el) => el.getBoundingClientRect().height > 0 && (el.textContent ?? '').trim().length > 0, null, { timeout: 500 }); } catch { /* not yet */ }
    if (!hasHeading) await page.waitForTimeout(500);
  }
  if (!hasHeading) throw new Error('the post page has no visible heading (content left out on purpose)');
  console.log('SMOKE: post page checked');
});

test('an unknown address answers 404', async ({ request }) => {
  const res = await get(request, `/smoke-no-such-page-${Math.random().toString(36).slice(2, 8)}`);
  expect(res.status(), 'an unknown address answers 404').toBe(404);
});

// The pages that search engines and the footer link to. The heading is the page's own h1 (web/privacy, web/terms, server/internal/posts/city.go).
const PAGES = [
  ['/privacy/', 'Privacy policy'],
  ['/terms/', 'Terms of use'],
  ['/privatnost/', 'Politika privatnosti'],
  ['/uslovi/', 'Uslovi korišćenja'],
  ['/privatnost/cirilica/', 'Политика приватности'],
  ['/uslovi/cirilica/', 'Услови коришћења'],
  ['/beograd/', 'Nestali i pronađeni psi i mačke u Beogradu'],
  ['/beograd/cirilica/', 'Нестали и пронађени пси и мачке у Београду'],
];
for (const [path, heading] of PAGES) {
  test(`page ${path} answers 200 with its heading`, async ({ page }) => {
    const target = BREAK === 'missing' && path === '/terms/' ? '/terms-gone-for-selftest/' : path; // self-test only
    const res = await page.goto(target);
    expect(res?.status(), `${path} answers 200`).toBe(200);
    await expect(page.locator('h1'), `${path} shows its heading`).toHaveText(heading);
  });
}

test('security headers: CSP, HSTS, nosniff', async ({ request }) => {
  const res = await get(request, '/');
  expect(res.status(), 'home answers 200').toBe(200);
  const h = res.headers();
  expect(h['content-security-policy'] ?? '', 'Content-Security-Policy is set').toContain("default-src 'none'");
  expect(h['strict-transport-security'] ?? '', 'Strict-Transport-Security is set').toMatch(/max-age=\d+/);
  expect(h['x-content-type-options'] ?? '', 'X-Content-Type-Options is nosniff').toBe('nosniff');
});

test('www.gdejemacker.rs and gdejemacker.com redirect to the main site', async ({ request }) => {
  test.skip(!IS_LIVE, `the redirect domains exist only for the live domain (this run: ${HOST})`);
  for (const host of ['www.gdejemacker.rs', 'gdejemacker.com']) {
    const res = await get(request, `https://${host}/`);
    expect([301, 302, 307, 308], `${host} redirects`).toContain(res.status());
    expect(res.headers().location ?? '', `${host} redirects to the main site`).toMatch(/^https:\/\/gdejemacker\.rs(\/|$)/);
  }
});

test('/admin asks for a password (401), nothing more', async ({ request }) => {
  for (const path of ['/admin', '/admin/']) {
    const res = await get(request, path); // one GET without credentials; never a login
    expect(res.status(), `${path} answers 401 without credentials`).toBe(401);
  }
});
