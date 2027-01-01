// Flows: alerts for a spot. A new lost post nearby gives one push, a far one gives none; change the spot; turn off.
// Chromium only (headless Chrome cannot register push; see lib/push.mjs).
import { test, expect, unique, freshPage } from '../lib/test.mjs';
import { createPost, waitPublic } from '../lib/api.mjs';
import { newSubscription, subBody, installFakePush, waitForPushes, received, deliverToServiceWorker, shownNotifications } from '../lib/push.mjs';
import { cellCenter, alertCity, offset, distanceM } from '../lib/geo.mjs';
import { openHome, turnOnAlerts, markSpot, alertsState } from '../lib/ui.mjs';

const FAR = { lat: 44.3, lon: 19.9 }; // near Valjevo: no alert test uses a city or a spot there

const lostAt = (request, page, pt, name = unique('Alert')) => createPost(request, { page, photo: true, body: { name, last_seen_point: pt } });

test('alerts: places and radius: one push for a post nearby, none far away; second place, radius, overlap, remove, off @chromium-only', async ({ request, browser }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'no push in WebKit');
  test.setTimeout(240_000); // one long story: on, push, far post, places, radius, overlap, remove, off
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
  // The notification has the same tag every time, so asking again never makes a second one.
  await expect.poll(async () => { const n = (await shownNotifications(page)).length; if (!n) await cdp.redeliver(); return n; }, { timeout: 30_000, intervals: [3000] }).toBe(1);
  expect((await shownNotifications(page))[0]).toMatchObject({ tag: `alert-${JSON.parse(push1.text).post_id}`, body: 'Tap to see the post.' });
  await cdp.detach();

  // 3. A second place (story 094), a few km north of the first one.
  const dlg = page.locator('#alerts-dlg');
  const total = async () => (await received(request, sub)).length;
  // "No alert": the count must stay at `n` for a short window (the worker runs every second in the test build), not just once.
  const stays = async (n) => { for (let i = 0; i < 5; i++) { expect(await total()).toBe(n); await page.waitForTimeout(600); } };
  const post = async (pt) => { const p = await lostAt(request, page, pt); await waitPublic(request, p.id); return p; };
  await dlg.getByRole('button', { name: 'Add a place' }).click();
  await markSpot(page, { north: 45 }); // the pin in the middle of the map, then 45 arrow presses north: about 4.5 km from the first place
  const places = (await alertsState(page)).places;
  expect(places).toHaveLength(2);
  expect(places.map((p) => p.radius_m)).toEqual([2000, 2000]);
  const pin1 = { lat: places[0].lat, lon: places[0].lon };
  const pin2 = { lat: places[1].lat, lon: places[1].lon };
  expect(distanceM(pin1, pin2), 'the two places must be apart for this test').toBeGreaterThan(3500);
  expect(distanceM(pin1, pin2), 'the first place must lie inside the 10 km circle of the second').toBeLessThan(9000);
  const atTwo = await post(pin2); // only the second place covers this
  await waitForPushes(request, sub, 3);
  expect(JSON.parse((await received(request, sub))[2].text).post_id).toBe(atTwo.id);

  // 4. The radius of the second place: 4 km north of it is outside 2 km (no alert) and inside 10 km (an alert).
  const north4 = offset(pin2, 4000);
  expect(distanceM(pin1, north4), 'north of place 2 must be outside place 1').toBeGreaterThan(3500);
  const outside = await post(north4); // no alert at 2 km
  const marker = await post(pin2); // an alert: proves that `outside` was handled before it
  await waitForPushes(request, sub, 4);
  expect(JSON.parse((await received(request, sub))[3].text).post_id).toBe(marker.id);
  await stays(4);
  await dlg.getByRole('button', { name: 'Change: Place 2' }).click();
  await dlg.getByLabel('10 km', { exact: true }).check({ force: true });
  await dlg.getByRole('button', { name: 'Confirm this spot' }).click();
  await expect(dlg.getByRole('button', { name: 'Add a place' })).toBeVisible();
  expect((await alertsState(page)).places.map((p) => p.radius_m)).toEqual([2000, 10000]);
  const inside = await post(north4);
  await waitForPushes(request, sub, 5);
  expect(JSON.parse((await received(request, sub))[4].text).post_id).toBe(inside.id);
  expect(outside.id).not.toBe(inside.id);

  // 5. Two overlapping places give one alert: the first pin is inside its own 2 km circle and inside the 10 km one.
  const both = await post(pin1);
  const next = await post(pin1);
  const seven = await waitForPushes(request, sub, 7);
  await stays(7); // exactly one alert for `both`, not two
  expect(seven.slice(5).map((p) => JSON.parse(p.text).post_id).sort()).toEqual([both.id, next.id].sort());

  // 6. Remove the second place: its area gives nothing any more. The first place is still on.
  await dlg.getByRole('button', { name: 'Remove: Place 2' }).click();
  await dlg.getByRole('button', { name: 'Yes, remove' }).click();
  await expect.poll(async () => (await alertsState(page)).places.length).toBe(1);
  await expect(dlg.getByRole('button', { name: 'Remove: Place 2' })).toHaveCount(0);
  await post(pin2); // outside place 1 (2 km): no alert
  const last = await post(pin1);
  await waitForPushes(request, sub, 8);
  expect(JSON.parse((await received(request, sub))[7].text).post_id).toBe(last.id);
  await stays(8);

  // 7. Remove the last place: it asks first, then alerts are off. A control device registered for the same cell still gets the next post, ours does not.
  await dlg.getByRole('button', { name: 'Remove: Place 1' }).click();
  await expect(dlg.getByText('This is your last place')).toBeVisible();
  await dlg.getByRole('button', { name: 'Yes, turn alerts off' }).click();
  await expect(dlg.getByText('Alerts are off.')).toBeVisible();
  expect(await page.evaluate(() => localStorage.getItem('gjm.alerts'))).toBeNull();
  const reg = await request.post('/api/v1/alerts/subscriptions', { data: { ...subBody(control), areas: [{ cell: places[0].cell, radius_m: 2000 }], lang: 'en' } });
  expect(reg.status(), await reg.text()).toBeLessThan(300);
  await post(pin1);
  await waitForPushes(request, control, 1);
  await stays(8);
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
