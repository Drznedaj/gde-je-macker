// Flows: the AI check (fake AI) and the admin page. The fake AI answers by a marker in the text.
import { test, expect, env, unique, freshPage, allow, noteToken } from '../lib/test.mjs';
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

test('105: AI holds: hidden everywhere with the "not available" page; admin restores: visible', async ({ page, request, browser }, testInfo) => {
  test.slow();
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
  allow(adminPage, /status of (429|409)/); // the admin API is rate limited and shared by all tests; the test presses again below (a second press may meet "already decided")
  await adminPage.goto('/admin/');
  const card = adminPage.locator(`#posts .card[data-id="${post.id}"]`); // both projects run this test at once: pick this post
  await expect.poll(async () => { // the first load may have been refused (429): press "Osveži" again
    if (await card.isVisible()) return true;
    await adminPage.locator('#refresh').click();
    return false;
  }, { timeout: 60_000, intervals: [3000] }).toBe(true);
  // Story 105: a post decision is sent at once, with the version of the card. The admin API is rate limited and shared
  // by all tests: when the page's request is refused (429) the card stays; press again.
  await card.getByRole('button', { name: 'Vrati' }).click();
  await expect.poll(async () => {
    if (await publicPost(request, post.id)) return true;
    // (a short click timeout: the card may have just gone because the first press is answered)
    if (await card.isVisible()) await card.getByRole('button', { name: 'Vrati' }).click({ timeout: 2000 }).catch(() => {});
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

// ---- Story 105: find, hide, restore ----
const BBOX = '/api/v1/posts?bbox=18.5,42.1,23.1,46.3&limit=500';

// Every public place a post can be seen in.
async function places(request, post) {
  const list = await (await request.get(BBOX)).json();
  return {
    api: (await publicPost(request, post.id)) !== null,
    list: list.some((p) => p.id === post.id),
    share: (await request.get(`/p/${post.id}`)).status() === 200,
    photo: post.photos?.[0] ? (await request.get(post.photos[0].url)).status() === 200 : null,
  };
}

async function adminPageFor(browser, testInfo) {
  const f = await freshPage(browser, testInfo, { httpCredentials: { username: env.adminUser, password: env.adminPass } });
  f.page.on('dialog', (d) => d.accept(env.adminToken));
  allow(f.page, /status of (404|429)/); // an unknown id is a 404; the admin API is rate limited and shared by all tests
  await f.page.goto('/admin/');
  return f;
}

// The admin API is rate limited and shared by all tests: when the page got no answer, search again after a pause.
async function search(page, text, answer) {
  for (let i = 0; i < 10; i++) {
    await page.locator('#find-input').fill(text);
    await page.locator('#find-btn').click();
    if (await answer.waitFor({ timeout: 4000 }).then(() => true, () => false)) return;
    await page.waitForTimeout(3000);
  }
}

test('105: hide an approved post: gone from every public place; restore: back', async ({ page, request }) => {
  test.slow(); // the admin API is rate limited and shared by all tests
  const name = unique('Hide105');
  const post = await createPost(request, { page, photo: true, body: { name, description: 'Story 105 hide' } });
  const pub = await waitPublic(request, post.id);
  expect(await places(request, pub)).toEqual({ api: true, list: true, share: true, photo: true });

  const hidden = await admin.decide(request, 'posts', post.id, 'reject');
  expect(hidden.moderation).toBe('rejected');
  expect(await places(request, pub)).toEqual({ api: false, list: false, share: false, photo: false });
  allow(page, /status of 404/);
  await openHome(page);
  await expect(page.locator(`#list button.item[data-id="${post.id}"]`)).toHaveCount(0);
  expect((await admin.queue(request)).rejected.some((p) => p.id === post.id)).toBe(true);

  const back = await admin.decide(request, 'posts', post.id, 'approve');
  expect(back.moderation).toBe('approved');
  expect(await places(request, pub)).toEqual({ api: true, list: true, share: true, photo: true });
  await openHome(page);
  await expect(page.locator(`#list button.item[data-id="${post.id}"]`)).toBeVisible();
  expect((await admin.queue(request)).rejected.some((p) => p.id === post.id)).toBe(false);
});

test('105: hide a kept post: gone from the gallery and its page; restore: back', async ({ request }) => {
  test.slow();
  const name = unique('Kept105');
  const post = await createPost(request, { photo: true, body: { name } });
  await waitPublic(request, post.id);
  // The AI never checks a kept post, so the live post is approved (by the admin, not waiting for the AI) before it is reunited.
  // (If the AI answers between reading the version and deciding, the server says 409: look again.)
  await expect.poll(async () => {
    try { return (await admin.decide(request, 'posts', post.id, 'approve')).moderation; } catch { return (await admin.post(request, post.id)).moderation; }
  }, { timeout: 40_000, intervals: SLOW }).toBe('approved');
  const res = await request.post(`/api/v1/posts/${post.id}/reunite`, { headers: { 'x-manage-token': post.manage_token }, data: { keep: true } });
  expect(res.status()).toBe(200);
  const inGallery = async () => (await (await request.get('/api/v1/reunited?limit=24')).json()).some((k) => k.name === name);
  expect(await inGallery()).toBe(true);
  expect((await admin.post(request, post.id)).kept).toBe(true);

  await admin.decide(request, 'posts', post.id, 'reject');
  expect(await inGallery()).toBe(false);
  expect((await request.get(`/p/${post.id}`)).status()).toBe(404);
  expect((await admin.queue(request)).rejected.some((p) => p.id === post.id)).toBe(true);

  await admin.decide(request, 'posts', post.id, 'approve');
  expect(await inGallery()).toBe(true);
});

test('105: a pasted private link: only the id is sent, the token goes nowhere, the field is emptied', async ({ browser, request }, testInfo) => {
  test.slow();
  const name = unique('Paste105');
  const post = await createPost(request, { photo: true, body: { name } });
  await waitPublic(request, post.id);
  const { page, context, w } = await adminPageFor(browser, testInfo);
  noteToken(page, post.manage_token);
  const seen = [];
  page.on('request', (r) => seen.push(`${r.url()} ${r.postData() ?? ''}`));
  const input = page.locator('#find-input');
  await search(page, `Moj privatni link: ${env.base}/#manage=${post.id}.${post.manage_token} hvala!`, page.locator('#found .card'));
  await expect(page.locator('#found .card')).toContainText(name);
  await expect(input).toHaveValue('');
  expect(seen.some((s) => s.includes(`/api/v1/admin/posts/${post.id}`))).toBe(true);
  expect(seen.filter((s) => s.includes(post.manage_token))).toEqual([]);
  expect(page.url()).not.toContain(post.manage_token);
  const stored = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }));
  expect(stored).not.toContain(post.manage_token);

  // An id nobody has says so, in words.
  await search(page, '00000000-0000-4000-8000-0000000000ff', page.locator('#found .empty'));
  await expect(page.locator('#found')).toContainText('Oglas ne postoji ili je obrisan.');
  expect(w.problems).toEqual([]);
  await context.close();
});

test('105: HTML in the name, text and a report reason stays text in the admin page', async ({ browser, request }, testInfo) => {
  const name = `<b>Bold105</b>${unique('')}`;
  const post = await createPost(request, { photo: true, body: { name, description: '<i>slanted</i> <img src=x onerror=alert(1)>' } });
  await waitPublic(request, post.id);
  const rep = await request.post(`/api/v1/posts/${post.id}/report`, { data: { reason: '<u>underlined</u> reason' } });
  expect(rep.status()).toBe(202);
  const { page, context, w } = await adminPageFor(browser, testInfo);
  const card = page.locator('#found .card');
  await search(page, post.id, card);
  await expect(card).toContainText('<b>Bold105</b>');
  await expect(card).toContainText('<i>slanted</i>');
  await expect(card).toContainText('<u>underlined</u> reason');
  expect(await card.locator('b, i, u, img[src="x"]').count()).toBe(0);
  // The same post sits in "Prijavljeni" (visible, with an open report), also as text.
  const listed = page.locator(`#reported .card[data-id="${post.id}"]`);
  await expect.poll(async () => { // the first load of the lists may have been refused (429): press "Osveži" again
    if (await listed.count()) return true;
    await page.locator('#refresh').click();
    return false;
  }, { timeout: 60_000, intervals: [3000] }).toBe(true);
  await expect(listed).toContainText('<u>underlined</u> reason');
  await expect(listed).toBeVisible();
  expect(await listed.locator('b, i, u').count()).toBe(0);
  expect(w.problems).toEqual([]);
  await context.close();
});

test('the admin pages and API need both locks', async ({ request, playwright }) => {
  const anon = await playwright.request.newContext({ baseURL: env.base, ignoreHTTPSErrors: true });
  expect((await anon.get('/admin/')).status()).toBe(401); // no password
  expect((await anon.get('/api/v1/admin/queue')).status()).toBe(401);
  // (A wrong admin token is not tried here: the server locks the admin out after a few of them, and tests share one server.)
  let ok = await anon.get('/api/v1/admin/queue', { headers: admin.headers() });
  for (let i = 0; i < 8 && ok.status() === 429; i++) { // the admin API is rate limited and shared by all tests
    await new Promise((r) => setTimeout(r, Math.min(Number(ok.headers()['retry-after']) || 2, 10) * 1000));
    ok = await anon.get('/api/v1/admin/queue', { headers: admin.headers() });
  }
  expect(ok.status()).toBe(200);
  expect(ok.headers()['x-robots-tag']).toContain('noindex');
  await anon.dispose();
  void request;
});
