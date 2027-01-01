// Story 075: the Belgrade page for search engines, /beograd/ (Latin) and /beograd/cirilica/ (Cyrillic).
// Server-rendered HTML with only approved posts; every card picture has the same height.
import { test, expect, unique } from '../lib/test.mjs';
import { createPost, waitPublic, admin, aiRequests, SLOW } from '../lib/api.mjs';

test('/beograd/ lists approved posts only, in both scripts, and the card pictures are equally tall', async ({ page, request }) => {
  const okName = unique('Gradski');
  const heldName = unique('Zadrzan');
  const ok = await createPost(request, { page, photo: true, body: { name: okName, description: 'A normal post' } });
  const noPic = await createPost(request, { page, body: { name: unique('Bezslike'), description: 'A normal post' } });
  await waitPublic(request, ok.id);
  await waitPublic(request, noPic.id);
  const held = await createPost(request, { page, photo: true, body: { name: heldName, description: 'City page [[hold]] check' } });
  await expect.poll(async () => (await aiRequests(request)).some((r) => r.postData?.name === heldName), { timeout: 30_000, message: 'the AI was never asked' }).toBe(true);
  await expect.poll(async () => (await admin.queue(request)).posts.some((p) => p.id === held.id), { timeout: 40_000, intervals: SLOW, message: 'the post never reached the admin queue' }).toBe(true);

  // Latin script: the approved post is there, the held one is not (not in the page, not as a link).
  const lat = await request.get('/beograd/');
  expect(lat.status()).toBe(200);
  const latHtml = await lat.text();
  expect(latHtml).toContain('lang="sr-Latn"');
  expect(latHtml).toContain(okName);
  expect(latHtml).not.toContain(heldName);
  expect(latHtml).not.toContain(held.id);

  // Cyrillic script: the heading is Cyrillic and the page says so in its language.
  const cyr = await request.get('/beograd/cirilica/');
  expect(cyr.status()).toBe(200);
  const cyrHtml = await cyr.text();
  expect(cyrHtml).toContain('lang="sr-Cyrl"');
  expect(/<h1>[^<]*[Ѐ-ӿ]/.test(cyrHtml), 'the Cyrillic heading').toBe(true);
  expect(cyrHtml).not.toContain(held.id);

  // In a browser: both pages load without console errors; every card picture (or the "no picture" box) is equally tall.
  for (const path of ['/beograd/', '/beograd/cirilica/']) {
    await page.goto(path);
    await expect(page.locator('h1')).toBeVisible();
    await expect(page.locator('.city-card', { hasText: okName }).first()).toBeVisible({ timeout: 20_000 });
    await expect(page.locator('.city-card', { hasText: heldName })).toHaveCount(0);
    await page.waitForLoadState('load');
    // The box height must come from the CSS (fixed aspect ratio), not from the picture or its height attribute: measure every box.
    const heights = await page.locator('.city-pic, .city-nopic').evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().height)));
    expect(heights.length).toBeGreaterThan(1);
    expect(new Set(heights).size, `card picture heights on ${path}: ${heights.join(', ')}`).toBe(1);
  }
});
