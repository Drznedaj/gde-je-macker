// Small helpers that drive the real page the way a person does. The page speaks English in these tests (saved language).
import { expect } from './test.mjs';
import { catJpeg } from './api.mjs';

/** Opens the home page and waits until the map is ready and the list has loaded. */
export async function openHome(page, search = '') {
  await page.goto(`/${search}`);
  await expect(page.locator('#map .maplibregl-canvas')).toBeVisible();
  await expect(page.locator('#status')).not.toHaveText(/^$|Loading/, { timeout: 20_000 });
}

/**
 * Counts the page's own requests. Call it BEFORE the page opens. `networkidle` is not enough: it returns at once when the
 * page was already quiet for half a second, and a map that opens later has not asked for its data yet.
 * `mark()` starts "since now" (call it when the form opens); `idle()` waits until the map asked for data since then
 * (or 3 s passed without one: it may come from the cache) and nothing runs or starts for 500 ms. Fails after 20 s.
 */
export function watchRequests(page) {
  const running = new Set();
  let last = Date.now();
  let tilesSince = null;
  const touch = () => { last = Date.now(); };
  page.on('request', (r) => {
    running.add(r);
    touch();
    if (tilesSince !== null && /\.pmtiles(\?|$)/.test(r.url())) tilesSince = 'seen';
  });
  const done = (r) => { running.delete(r); touch(); };
  page.on('requestfinished', done);
  page.on('requestfailed', done);
  let markedAt = 0;
  return {
    mark() { markedAt = Date.now(); tilesSince = markedAt; },
    async idle() {
      const start = Date.now();
      while (Date.now() - start < 20_000) {
        const tilesOk = tilesSince === 'seen' || Date.now() - markedAt >= 3000;
        if (tilesOk && running.size === 0 && Date.now() - last >= 500) return;
        await page.waitForTimeout(50);
      }
      throw new Error(`the page was not quiet after 20 s (${running.size} requests still running)`);
    },
  };
}

const idFromLink =(s) => {
  const m = /#manage=([^.]+)\.(.+)$/.exec(s);
  if (!m) throw new Error(`not a manage link: ${s}`);
  return { id: decodeURIComponent(m[1]), token: decodeURIComponent(m[2]) };
};

/**
 * Runs the whole wizard: step 1 (animal, photo), step 2 (pin in the middle of the map), step 3 (details), publish.
 * Returns what the "published" screen shows: id, manage token, manage link, public link.
 */
export async function publishViaWizard(page, { kind = 'lost', species = 'cat', photo = false, name, description, contact } = {}) {
  await page.locator(kind === 'found' ? '#act-found' : '#act-lost').click();
  const dlg = page.locator('#post-dlg');
  await expect(dlg).toBeVisible();
  await dlg.locator(`input[name=species][value=${species}]`).check({ force: true });
  if (photo) {
    await page.setInputFiles('#photo-input', { name: 'pet.jpg', mimeType: 'image/jpeg', buffer: catJpeg() });
    await expect(page.locator('#photo-list li')).toHaveCount(1);
  }
  await page.locator('#wz-next').click();
  await expect(page.locator('#wz-2')).toBeVisible();
  await page.locator('#wz-map').click(); // a tap on the map puts the pin there
  await expect(page.locator('#pin-text')).toContainText(/\d/);
  await page.locator('#wz-next').click();
  await expect(page.locator('#wz-3')).toBeVisible();
  if (name) await dlg.locator('input[name=name]').fill(name);
  if (description) await dlg.locator('textarea[name=description]').fill(description);
  if (contact) await dlg.locator('input[name=contact]').fill(contact);
  await page.locator('#pf-submit').click();
  await expect(page.locator('#wz-done')).toBeVisible({ timeout: 30_000 });
  const manageLink = await page.locator('#tk-link').inputValue();
  const publicLink = await page.locator('#tk-share input').inputValue();
  return { ...idFromLink(manageLink), manageLink, publicLink };
}

/** Closes the "published" screen. */
export async function finishPublish(page) {
  await page.locator('#tk-done').click();
  await expect(page.locator('#post-dlg')).not.toBeVisible();
}

/** What the device stores for alerts (story 094): {places: [{id, cell, radius_m, lat, lon, label}], species, ...}, or null. */
export async function alertsState(page) {
  return JSON.parse(await page.evaluate(() => localStorage.getItem('gjm.alerts')));
}

/** In the alerts spot step: puts the pin (a tap on the map; the middle unless `at` is given), picks the radius, confirms. */
export async function markSpot(page, { at, radiusKm, north = 0 } = {}) {
  const dlg = page.locator('#alerts-dlg');
  const map = dlg.locator('.alerts-map');
  await expect(map).toBeVisible();
  await expect(map.locator('canvas')).toBeVisible();
  await map.click(at ? { position: at } : {});
  await expect(dlg.getByText('Pin placed.')).toBeVisible();
  // `north` arrow-key presses on the pin move it about 100 m each, the same on every screen size.
  for (let i = 0; i < north; i++) await dlg.locator('.maplibregl-marker').press('ArrowUp');
  if (radiusKm) await dlg.getByLabel(`${radiusKm} km`, { exact: true }).check({ force: true });
  await dlg.getByRole('button', { name: 'Confirm this spot' }).click();
  await expect(dlg.getByRole('button', { name: 'Add a place' }).or(dlg.getByText('You can have at most 5 places'))).toBeVisible();
}

/** Opens the alerts dialog, marks a first place (the middle of the map unless `at` is given) and confirms. Returns its stored cell. */
export async function turnOnAlerts(page, { at, radiusKm } = {}) {
  await page.locator('#alerts-btn').click();
  const dlg = page.locator('#alerts-dlg');
  await dlg.getByRole('button', { name: 'Tell me about lost pets nearby' }).click();
  await markSpot(page, { at, radiusKm });
  return (await alertsState(page)).places[0].cell;
}

/** Accepts every confirm() question the page asks (delete, reunite, ...). */
export function acceptConfirms(page) {
  page.on('dialog', (d) => { d.accept().catch(() => {}); });
}

/** Opens a private manage link in this page and waits for the manage view. */
export async function openManageLink(page, manageLink) {
  const u = new URL(manageLink, 'https://localhost');
  await page.goto(`${u.pathname}${u.search}${u.hash}`);
  await expect(page.locator('#manage-dlg')).toBeVisible({ timeout: 20_000 });
}
