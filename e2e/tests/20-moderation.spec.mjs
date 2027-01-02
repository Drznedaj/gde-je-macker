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

// `onConfirm(dialog)` answers the delete question (default: yes); the token prompt is always answered.
async function adminPageFor(browser, testInfo, onConfirm = (d) => d.accept()) {
  const f = await freshPage(browser, testInfo, { httpCredentials: { username: env.adminUser, password: env.adminPass } });
  f.page.on('dialog', (d) => (d.type() === 'prompt' ? d.accept(env.adminToken) : onConfirm(d)));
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

test('105: a card answers where it is: result in view, no scroll, no other button under the finger, one tap one request', async ({ browser, request }, testInfo) => {
  test.slow();
  const posts = [];
  for (let i = 0; i < 3; i++) {
    const post = await createPost(request, { photo: true, body: { name: unique('Where105'), description: 'Story 105 card in place' } });
    await waitPublic(request, post.id);
    const rep = await request.post(`/api/v1/posts/${post.id}/report`, { data: { reason: 'Story 105 report' } });
    expect(rep.status()).toBe(202);
    posts.push(post);
  }
  const { page, context, w } = await adminPageFor(browser, testInfo);
  const decisions = [];
  page.on('request', (r) => { if (r.method() === 'POST' && /\/decision$/.test(r.url())) decisions.push(r.url()); });
  const inReported = (id) => page.locator(`#reported > .card[data-id="${id}"]`);
  await expect.poll(async () => { // the first load may have been refused (429): press "Osveži" again
    let all = true;
    for (const p of posts) if (!(await inReported(p.id).count())) all = false;
    if (!all) await page.locator('#refresh').click();
    return all;
  }, { timeout: 60_000, intervals: [3000] }).toBe(true);

  // The middle one of ours on the page: far down, with another card below it (the last card of a page that gets
  // shorter would move the scroll position by itself, which the browser does for any page).
  const order = await page.locator('#reported > .card').evaluateAll((cs) => cs.map((c) => c.dataset.id));
  const target = posts.map((p) => p.id).sort((a, b) => order.indexOf(a) - order.indexOf(b))[1];
  const card = inReported(target);
  const hide = card.getByRole('button', { name: 'Sakrij' });
  await hide.scrollIntoViewIfNeeded();
  const box = await hide.boundingBox();
  const at = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  const scrollBefore = await page.evaluate(() => scrollY);
  expect(scrollBefore, 'the pressed card is far down the page').toBeGreaterThan(0);

  const note = card.locator('p.note[role="status"]');
  // A later tap on an empty spot of the new card may take the focus away again, so the test records that the
  // result text of the pressed card received it.
  await page.evaluate((id) => {
    window.__noteFocused = false;
    document.addEventListener('focusin', (e) => {
      if (e.target.matches?.('p.note[role="status"]') && e.target.closest('.card')?.dataset.id === id) window.__noteFocused = true;
    });
  }, target);
  let answered = false;
  for (let i = 0; i < 12 && !answered; i++) { // the admin API is rate limited and shared by all tests: after a refusal, press again
    decisions.length = 0;
    await page.mouse.click(at.x, at.y);
    await page.mouse.click(at.x, at.y); // the second tap at once
    await expect(note).not.toHaveText('Šaljem...', { timeout: 15_000 });
    await page.waitForTimeout(300);
    expect(decisions.length, 'a second tap at once sends nothing').toBeLessThanOrEqual(1);
    answered = (await note.textContent()).includes('sakriven');
    if (!answered) await page.waitForTimeout(3000);
  }
  expect(answered, 'the post was hidden').toBe(true);
  expect(decisions.length).toBe(1);

  await expect(card.locator('.actions button').first()).toBeVisible();
  const nb = await note.boundingBox();
  const vh = await page.evaluate(() => innerHeight);
  expect(nb.y, 'result text is inside the screen').toBeGreaterThanOrEqual(0);
  expect(nb.y + nb.height).toBeLessThanOrEqual(vh);
  expect(await page.evaluate(() => scrollY), 'the page did not scroll').toBe(scrollBefore);
  expect(await page.evaluate(() => window.__noteFocused), 'the result text got the focus').toBe(true);
  const under = await page.evaluate(({ x, y }) => document.elementFromPoint(x, y)?.closest('button')?.closest('.card')?.dataset.id ?? null, at);
  expect(under === null || under === target, 'no button of another post under the pressed point').toBe(true);
  expect((await publicPost(request, target))).toBeNull();
  for (const p of posts.filter((x) => x.id !== target)) await expect(inReported(p.id)).toBeVisible(); // the others stay
  expect(w.problems).toEqual([]);
  await context.close();
});

test('105: delete through the page: "no" sends nothing, "yes" removes the post', async ({ browser, request }, testInfo) => {
  test.slow();
  const name = unique('Delete105');
  const post = await createPost(request, { photo: true, body: { name } });
  await waitPublic(request, post.id);
  let answer = 'no';
  const questions = [];
  const { page, context, w } = await adminPageFor(browser, testInfo, (d) => {
    questions.push(d.message());
    return answer === 'yes' ? d.accept() : d.dismiss();
  });
  const deletes = [];
  page.on('request', (r) => { if (r.method() === 'DELETE') deletes.push(r.url()); });
  const card = page.locator('#found > article.card');
  await search(page, post.id, card);
  await expect(card).toContainText(name);
  const del = card.getByRole('button', { name: 'Obriši zauvek' });

  await del.click();
  await expect.poll(() => questions.length).toBe(1);
  expect(questions[0]).toContain(`Obrisati zauvek: `);
  expect(questions[0]).toContain(name);
  await page.waitForTimeout(500);
  expect(deletes, '"no" sends nothing').toEqual([]);
  await expect(card.getByRole('button', { name: 'Obriši zauvek' })).toBeEnabled();
  expect(await publicPost(request, post.id)).not.toBeNull();

  answer = 'yes';
  for (let i = 0; i < 8; i++) { // after a refusal (429) the card comes back: press again
    if (await page.locator('#found > article.card.small').count()) break;
    if (await del.isEnabled()) await del.click({ timeout: 3000 }).catch(() => {});
    await page.waitForTimeout(3000);
  }
  const small = page.locator('#found > article.card.small');
  await expect(small).toBeVisible();
  await expect(small.locator('p.note[role="status"]')).toHaveText('Oglas je obrisan.');
  await expect(small.locator('button')).toHaveCount(0);
  expect(deletes.length).toBeGreaterThanOrEqual(1); // (more only when an earlier try was refused with 429)
  expect(await publicPost(request, post.id)).toBeNull();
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
