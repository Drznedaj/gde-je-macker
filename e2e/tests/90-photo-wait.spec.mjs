// Story 096: a calm drawing until a new post's picture is approved. The fake AI answers late for "[[slow]]" (8 s).
import { test, expect, unique, allow } from '../lib/test.mjs';
import { createPost, publicPost, aiRequests } from '../lib/api.mjs';
import { openHome } from '../lib/ui.mjs';

test('096 late AI: the drawing and the line show, then the picture appears without a reload', async ({ page, request }) => {
  const name = unique('Slow');
  const post = await createPost(request, { page, photo: true, body: { name, description: 'Please [[slow]] answer' } });
  allow(page, /status of 404/); // the picture answers 404 until the check approves it
  // The server already serves the photo of a pending post, so the wait is simulated: every picture answers 404 for 8 s.
  const readyAt = Date.now() + 8000;
  await page.route('**/media/**', (route) => (Date.now() < readyAt ? route.fulfill({ status: 404, contentType: 'application/json', body: '{"error":"not_found"}' }) : route.continue()));
  await page.goto(`/#/p/${post.id}`);
  const hero = page.locator('.pp-hero');
  await expect(hero.locator('.pp-ph')).toBeVisible();
  await expect(page.locator('.pp-pending')).toBeVisible();
  await expect(page.locator('.pp-pending')).toHaveText('The picture appears as soon as it passes the check.');
  await expect(hero.locator('.pp-photos img')).toHaveCount(0);

  // No reload: the same page picks the picture up by itself (tries after 5, 15, 35 s).
  await expect(hero.locator('.pp-photos img')).toBeVisible({ timeout: 60_000 });
  await expect(hero.locator('.pp-ph')).toHaveCount(0);
  await expect(page.locator('.pp-pending')).toBeHidden();
  expect(await hero.locator('.pp-photos img').evaluate((i) => i.naturalWidth)).toBeGreaterThan(0);
});

test('096 AI holds: the held post is hidden and not on the list', async ({ page, request }) => {
  const name = unique('HoldPic');
  const post = await createPost(request, { page, photo: true, body: { name, description: 'Picture test [[hold]]' } });
  await expect.poll(async () => (await aiRequests(request)).some((r) => r.postData?.name === name), { timeout: 30_000 }).toBe(true);
  await expect.poll(async () => (await publicPost(request, post.id)) === null, { timeout: 30_000 }).toBe(true);
  await openHome(page);
  await expect(page.locator('#list button.item', { hasText: name })).toHaveCount(0);
});
