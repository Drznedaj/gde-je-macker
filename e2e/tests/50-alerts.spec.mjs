// Flows: alerts for a spot. A new lost post nearby gives one push, a far one gives none; change the spot; turn off.
// Chromium only (headless Chrome cannot register push; see lib/push.mjs).
import { test, expect, unique, freshPage } from '../lib/test.mjs';
import { createPost, waitPublic } from '../lib/api.mjs';
import { newSubscription, subBody, installFakePush, waitForPushes, received, deliverToServiceWorker, shownNotifications } from '../lib/push.mjs';
import { cellCenter, alertCity } from '../lib/geo.mjs';
import { openHome } from '../lib/ui.mjs';

const FAR = { lat: 44.3, lon: 19.9 }; // near Valjevo: no alert test uses a city or a spot there

export async function turnOnAlerts(page, { at } = {}) {
  await page.locator('#alerts-btn').click();
  const dlg = page.locator('#alerts-dlg');
  await dlg.getByRole('button', { name: 'Tell me about lost pets nearby' }).click();
  const map = dlg.locator('.alerts-map');
  await expect(map).toBeVisible();
  await expect(map.locator('canvas')).toBeVisible();
  await map.click(at ? { position: at } : {});
  await expect(dlg.getByText('Pin placed.')).toBeVisible();
  await dlg.getByRole('button', { name: 'Confirm this spot' }).click();
  await expect(dlg.getByRole('button', { name: 'Change spot' })).toBeVisible();
  return JSON.parse(await page.evaluate(() => localStorage.getItem('gjm.alerts'))).cell;
}

const lostAt = (request, page, pt, name = unique('Alert')) => createPost(request, { page, photo: true, body: { name, last_seen_point: pt } });

test('alerts: one push for a new post nearby, none for a far one; change the spot; turn off @chromium-only', async ({ request, browser }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'no push in WebKit');
  test.setTimeout(120_000); // one long story: on, push, far post, change spot, off
  const sub = newSubscription();
  const control = newSubscription();
  const { page, context, w } = await freshPage(browser, testInfo, { city: alertCity(testInfo) });
  await installFakePush(context, sub);
  await openHome(page);

  // 1. Turn on for a spot.
  const cell1 = await turnOnAlerts(page);
  const spot1 = cellCenter(cell1);
  expect(cell1).toHaveLength(6);

  // 2. A new post inside the cell: one push. A far post (a different city): none. The next near post proves the far one was handled.
  const near1 = await lostAt(request, page, spot1);
  await waitPublic(request, near1.id);
  const [push1] = await waitForPushes(request, sub, 1);
  const far = await lostAt(request, page, FAR);
  await waitPublic(request, far.id);
  const near2 = await lostAt(request, page, spot1);
  await waitPublic(request, near2.id);
  const two = await waitForPushes(request, sub, 2);
  await expect.poll(async () => (await received(request, sub)).length).toBe(2); // the far post made no third one
  const payloads = two.map((p) => JSON.parse(p.text));
  expect(payloads.map((p) => p.post_id).sort()).toEqual([near1.id, near2.id].sort()); // the worker may send two posts in either order
  expect(Object.keys(payloads[0]).sort()).toEqual(['post_id', 'title', 'type']); // no place, contact or description in the push
  expect(push1.urgency).toBe('high');

  // The real service worker shows it, one notification per post.
  const cdp = await deliverToServiceWorker(context, page, push1.text);
  await expect.poll(async () => (await shownNotifications(page)).length, { timeout: 15_000 }).toBe(1);
  expect((await shownNotifications(page))[0]).toMatchObject({ tag: `alert-${JSON.parse(push1.text).post_id}`, body: 'Tap to see the post.' });
  await cdp.detach();

  // (the alerts dialog is still open from step 1)
  await page.locator('#alerts-dlg').getByRole('button', { name: 'Change spot' }).click();
  const map = page.locator('#alerts-dlg .alerts-map');
  await expect(map.locator('canvas')).toBeVisible();
  const box = await map.boundingBox();
  await map.click({ position: { x: box.width - 12, y: box.height / 2 } });
  await page.locator('#alerts-dlg').getByRole('button', { name: 'Confirm this spot' }).click();
  await expect(page.locator('#alerts-dlg').getByRole('button', { name: 'Change spot' })).toBeVisible();
  const cell2 = JSON.parse(await page.evaluate(() => localStorage.getItem('gjm.alerts'))).cell;
  expect(cell2).not.toBe(cell1);
  const oldSpot = await lostAt(request, page, spot1);
  await waitPublic(request, oldSpot.id);
  const newSpot = await lostAt(request, page, cellCenter(cell2));
  await waitPublic(request, newSpot.id);
  const three = await waitForPushes(request, sub, 3);
  await expect.poll(async () => (await received(request, sub)).length).toBe(3);
  expect(JSON.parse(three[2].text).post_id).toBe(newSpot.id);

  // 4. Turn off. A control device registered for the same cell still gets the next post, ours does not.
  await page.locator('#alerts-dlg').getByRole('button', { name: 'Tell me about lost pets nearby' }).click();
  await expect(page.locator('#alerts-dlg').getByText('Alerts are off.')).toBeVisible();
  expect(await page.evaluate(() => localStorage.getItem('gjm.alerts'))).toBeNull();
  const reg = await request.post('/api/v1/alerts/subscriptions', { data: { ...subBody(control), cells: [cell2], lang: 'en' } });
  expect(reg.status()).toBeLessThan(300);
  const afterOff = await lostAt(request, page, cellCenter(cell2));
  await waitPublic(request, afterOff.id);
  await waitForPushes(request, control, 1);
  expect((await received(request, sub)).length).toBe(3);
  expect(w.problems).toEqual([]);
  await context.close();
});

test('alerts: a post of the other species is not pushed (species filter) @chromium-only', async ({ request, browser }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'no push in WebKit');
  const sub = newSubscription();
  const { page, context, w } = await freshPage(browser, testInfo, { city: alertCity(testInfo, 1) });
  await installFakePush(context, sub);
  await openHome(page);
  const cell = await turnOnAlerts(page);
  const spot = cellCenter(cell);
  const state = async () => JSON.parse(await page.evaluate(() => localStorage.getItem('gjm.alerts')));
  const before = (await state()).at;
  await page.locator('#alerts-dlg').getByLabel('Dogs').check({ force: true });
  // The new species goes to the server with a silent re-registration; the device marks its time when the server has accepted it.
  await expect.poll(async () => (await state()).at).toBeGreaterThan(before);
  expect((await state()).species).toBe('dog');
  const cat = await createPost(request, { page, photo: true, body: { name: unique('Cat'), species: 'cat', last_seen_point: spot } });
  await waitPublic(request, cat.id);
  const dog = await createPost(request, { page, photo: true, body: { name: unique('Dog'), species: 'dog', last_seen_point: spot } });
  await waitPublic(request, dog.id);
  const got = await waitForPushes(request, sub, 1);
  expect(got.map((p) => JSON.parse(p.text).post_id)).toEqual([dog.id]);
  expect(w.problems).toEqual([]);
  await context.close();
});
