// Story 076: the fireworks guide, /vodici/ljubimac-pobegao-od-vatrometa/ (Latin) and .../cirilica/ (Cyrillic).
// Static pages: right heading, no sideways scroll on a phone, the script switch, the map link opens the lost-pet form,
// and the home page footer leads there.
import { test, expect } from '../lib/test.mjs';

const LAT = '/vodici/ljubimac-pobegao-od-vatrometa/';
const CYR = '/vodici/ljubimac-pobegao-od-vatrometa/cirilica/';

test('both guide pages answer 200 with the right heading and do not scroll sideways on a phone', async ({ page, request }) => {
  const want = { [LAT]: 'Ljubimac je pobegao od vatrometa ili petardi: šta da radite', [CYR]: 'Љубимац је побегао од ватромета или петарди: шта да радите' };
  for (const path of Object.keys(want)) {
    const res = await request.get(path);
    expect(res.status(), path).toBe(200);
    expect(await res.text()).not.toContain('<script');
  }
  await page.setViewportSize({ width: 375, height: 812 });
  for (const [path, h1] of Object.entries(want)) {
    await page.goto(path);
    await expect(page.locator('h1')).toHaveText(h1);
    const { scroll, inner } = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, inner: window.innerWidth }));
    expect(scroll, `sideways scroll on ${path}`).toBeLessThanOrEqual(inner);
    expect(await page.locator('body').evaluate((b) => parseFloat(getComputedStyle(b).fontSize))).toBeGreaterThanOrEqual(16);
  }
});

test('the script switch works, and the phone number is a tel: link', async ({ page }) => {
  await page.goto(LAT);
  await expect(page.locator('a[href="tel:+381112764366"]')).toHaveText('011 276 43 66');
  await page.locator('.gd-nav a[hreflang="sr-Cyrl"]').click();
  await expect(page).toHaveURL(new RegExp(`${CYR}$`));
  await expect(page.locator('h1')).toContainText('Љубимац');
  await page.locator('.gd-nav a[hreflang="sr-Latn"]').click();
  await expect(page).toHaveURL(new RegExp(`${LAT}$`));
  await expect(page.locator('h1')).toContainText('Ljubimac');
});

test('the map link opens the lost-pet form, and the home page footer leads to the guide', async ({ page }) => {
  await page.goto(LAT);
  await page.locator('a[href^="/?new=lost"]').click();
  await expect(page.locator('#post-dlg')).toBeVisible({ timeout: 20_000 });

  await page.goto('/?lang=sr-Latn');
  await page.locator('.legal-links a[data-legal=guide_fireworks]').click();
  await expect(page).toHaveURL(new RegExp(`${LAT}$`));
  await expect(page.locator('h1')).toBeVisible();

  await page.goto('/beograd/cirilica/');
  await page.locator('.city-foot a', { hasText: 'Побегао од ватромета' }).click();
  await expect(page).toHaveURL(new RegExp(`${CYR}$`));
});
