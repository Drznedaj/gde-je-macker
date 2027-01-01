// The alerts overview map (story 094). The PM once saw it blank in 1 of 5 openings (375 px, first opening): open the dialog
// several times and check that the circles and (when serbia.pmtiles is there) the tiles are really drawn each time.
// Chromium only (headless Chrome cannot register push; see lib/push.mjs).
import { test, expect, env, freshPage, allow } from '../lib/test.mjs';
import { newSubscription, installFakePush } from '../lib/push.mjs';
import { alertCity } from '../lib/geo.mjs';
import { decodePng, colourStats } from '../lib/png.mjs';
import { openHome, turnOnAlerts, markSpot, alertsState } from '../lib/ui.mjs';

const INDIGO = [0x4f, 0x46, 0xe5]; // the circle line colour in web/js/location.js

test('alerts map: circles (and tiles) are drawn on every opening of the dialog @chromium-only', async ({ browser }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'no push in WebKit');
  test.setTimeout(120_000);
  const sub = newSubscription();
  const { page, context, w } = await freshPage(browser, testInfo, { city: alertCity(testInfo, 3) });
  await installFakePush(context, sub);
  await openHome(page);
  await turnOnAlerts(page);
  const dlg = page.locator('#alerts-dlg');
  await dlg.getByRole('button', { name: 'Add a place' }).click();
  await markSpot(page, { at: { x: 12, y: 12 }, radiusKm: 5 });
  expect((await alertsState(page)).places).toHaveLength(2);
  await dlg.getByRole('button', { name: 'Close' }).click();

  const drawn = async () => colourStats(decodePng(await dlg.locator('.alerts-map').screenshot()), INDIGO);
  for (let i = 1; i <= 6; i++) {
    await page.locator('#alerts-btn').click();
    await expect(dlg.locator('.alerts-map canvas')).toBeVisible();
    // The map loads on its own time: wait for the circles, but a map that never draws them fails here.
    await expect.poll(async () => (await drawn()).near, { timeout: 15_000, message: `opening ${i}: no circle line on the map` }).toBeGreaterThan(150);
    if (env.tiles) await expect.poll(async () => (await drawn()).colours, { timeout: 15_000, message: `opening ${i}: no tiles on the map` }).toBeGreaterThan(8);
    await dlg.getByRole('button', { name: 'Close' }).click();
    await expect(dlg).not.toBeVisible();
  }
  expect(w.problems).toEqual([]);
  await context.close();
});

// The same check in mock mode (no server, fake push in the page), where the PM saw the blank map: several openings, first one included.
test('alerts map in mock mode: circles are drawn on every opening, the first one too', async ({ browser }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'on an iPhone the bell asks to add the site to the Home Screen first (covered by 077)');
  test.setTimeout(120_000);
  const { page, context, w } = await freshPage(browser, testInfo, { city: alertCity(testInfo, 4) });
  allow(page, /fixtures\/posts\.json/); // mock mode asks for sample posts that the real site does not serve
  await openHome(page, '?mock=1&push=1');
  await turnOnAlerts(page);
  const dlg = page.locator('#alerts-dlg');
  await dlg.getByRole('button', { name: 'Close' }).click();
  await expect(dlg).not.toBeVisible();
  const drawn = async () => colourStats(decodePng(await dlg.locator('.alerts-map').screenshot()), INDIGO);
  for (let i = 1; i <= 8; i++) {
    await page.locator('#alerts-btn').click();
    await expect(dlg.locator('.alerts-map canvas')).toBeVisible();
    await expect.poll(async () => (await drawn()).near, { timeout: 15_000, message: `mock opening ${i}: no circle line on the map` }).toBeGreaterThan(150);
    await dlg.getByRole('button', { name: 'Close' }).click();
    await expect(dlg).not.toBeVisible();
  }
  expect(w.problems).toEqual([]);
  await context.close();
});
