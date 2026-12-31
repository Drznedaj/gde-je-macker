// Flows: the AI check (fake AI) and the admin page. The fake AI answers by a marker in the text.
import { test, expect, env, unique, freshPage, allow } from '../lib/test.mjs';
import { createPost, waitPublic, publicPost, admin, aiRequests, SLOW } from '../lib/api.mjs';
import { openHome } from '../lib/ui.mjs';

// Waits until the fake AI has been asked about this post (it records the name it was sent).
async function aiAsked(request, name) {
  await expect.poll(async () => (await aiRequests(request)).some((r) => r.postData?.name === name), { timeout: 30_000, message: 'the AI was never asked' }).toBe(true);
}

// A held post is in the admin queue; a rejected one is in neither place.
async function heldInQueue(request, id) {
  await expect.poll(async () => (await admin.queue(request)).posts.some((p) => p.id === id), { timeout: 40_000, intervals: SLOW, message: 'the post never reached the admin queue' }).toBe(true);
}

test('AI approves: the post is on the list and the map, and /p/{id} works', async ({ page, request }) => {
  const name = unique('Approved');
  const post = await createPost(request, { page, photo: true, body: { name, description: 'A normal post' } });
  await waitPublic(request, post.id);
  await openHome(page);
  await expect(page.locator('#list button.item', { hasText: name })).toBeVisible();
  await expect(page.locator('#map .pin-wrap').first()).toBeVisible(); // pins or clusters are drawn
  const share = await request.get(`/p/${post.id}`);
  expect(share.status()).toBe(200);
  expect(await share.text()).toContain(name);
});

test('AI holds: hidden everywhere with the "not available" page; admin approves: visible', async ({ page, request, browser }, testInfo) => {
  const name = unique('Held');
  const post = await createPost(request, { page, photo: true, body: { name, description: 'Please [[hold]] this one' } });
  await aiAsked(request, name);
  await heldInQueue(request, post.id);

  // Hidden everywhere: API, share page (404 with a text that does not say why), list.
  expect(await publicPost(request, post.id)).toBeNull();
  const share = await request.get(`/p/${post.id}`);
  expect(share.status()).toBe(404);
  const html = await share.text();
  expect(html).toContain('trenutno nije dostupan');
  expect(html).toContain('čeka proveru');
  await openHome(page);
  await expect(page.locator('#list button.item', { hasText: name })).toHaveCount(0);
  allow(page, /status of 404/); // the browser logs the 404 of the post it asked for
  await page.goto(`/#/p/${post.id}`);
  await expect(page.locator('.pp-gone')).toBeVisible(); // the post page has the same "gone" text for every reason

  // The admin page: Caddy's password, then the admin token.
  const { page: adminPage, context, w } = await freshPage(browser, testInfo, { httpCredentials: { username: env.adminUser, password: env.adminPass } });
  adminPage.on('dialog', (d) => d.accept(env.adminToken));
  allow(adminPage, /status of 429/); // the admin API is rate limited and shared by all tests; the test presses again below
  await adminPage.goto('/admin/');
  const card = adminPage.locator('#posts .card', { hasText: 'Please [[hold]]' });
  await expect(card).toBeVisible({ timeout: 20_000 });
  await card.getByRole('button', { name: 'Odobri' }).click();
  await expect(adminPage.locator('#toast')).toBeVisible(); // 5 seconds to undo, then it is sent
  // The admin API is rate limited and shared by all tests: when the page's request is refused (429) the card comes back; press again.
  await expect.poll(async () => {
    if (await publicPost(request, post.id)) return true;
    if (await card.isVisible()) await card.getByRole('button', { name: 'Odobri' }).click().catch(() => {});
    return false;
  }, { timeout: 60_000, intervals: [2000, 4000] }).toBe(true);
  await waitPublic(request, post.id);
  expect(w.problems).toEqual([]);
  await context.close();

  await openHome(page);
  await expect(page.locator('#list button.item', { hasText: name })).toBeVisible();
  expect((await request.get(`/p/${post.id}`)).status()).toBe(200);
});

test('AI rejects, or the admin rejects a held post: hidden for good', async ({ page, request }) => {
  const rejected = await createPost(request, { page, photo: true, body: { name: unique('Rejected'), description: '[[reject]] spam' } });
  await expect.poll(async () => (await aiRequests(request)).some((r) => r.postData?.name === rejected.name), { timeout: 30_000 }).toBe(true);
  // The fake AI records the request before the server saves the answer: wait until the post is hidden.
  await expect.poll(async () => await publicPost(request, rejected.id), { timeout: 30_000, message: 'a rejected post stayed public' }).toBeNull();
  expect((await admin.queue(request)).posts.some((p) => p.id === rejected.id)).toBe(false);
  expect((await request.get(`/p/${rejected.id}`)).status()).toBe(404);

  const held = await createPost(request, { page, photo: true, body: { name: unique('HeldThenRejected'), description: '[[hold]]' } });
  await heldInQueue(request, held.id);
  await admin.decide(request, 'posts', held.id, 'reject');
  expect(await publicPost(request, held.id)).toBeNull();
  expect((await admin.queue(request)).posts.some((p) => p.id === held.id)).toBe(false);
  await openHome(page);
  await expect(page.locator(`#list button.item[data-id="${held.id}"]`)).toHaveCount(0);
});

test('the admin pages and API need both locks', async ({ request, playwright }) => {
  const anon = await playwright.request.newContext({ baseURL: env.base, ignoreHTTPSErrors: true });
  expect((await anon.get('/admin/')).status()).toBe(401); // no password
  expect((await anon.get('/api/v1/admin/queue')).status()).toBe(401);
  // (A wrong admin token is not tried here: the server locks the admin out after a few of them, and tests share one server.)
  const ok = await anon.get('/api/v1/admin/queue', { headers: admin.headers() });
  expect(ok.status()).toBe(200);
  expect(ok.headers()['x-robots-tag']).toContain('noindex');
  await anon.dispose();
  void request;
});
