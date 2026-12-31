// Flows: share, poster, reports, filters, city picker, location, languages, privacy and terms pages.
import { test, expect, unique, freshPage } from '../lib/test.mjs';
import { createPost, waitPublic } from '../lib/api.mjs';
import { openHome } from '../lib/ui.mjs';

async function visiblePost(request, page, body = {}) {
  const post = await createPost(request, { page, photo: true, body: { name: unique('Ui'), description: 'A short description', contact: '064 1234567', ...body } });
  await waitPublic(request, post.id);
  return post;
}

test('share: the share menu has WhatsApp, Facebook and copy, and the link is the public one', async ({ page, request }) => {
  await page.addInitScript(() => { Object.defineProperty(Navigator.prototype, 'share', { value: undefined, configurable: true }); }); // force the menu
  const post = await visiblePost(request, page);
  await page.goto(`/#/p/${post.id}`);
  await expect(page.locator('.pp-name')).toHaveText(post.name);
  await page.locator('.pp-share').click();
  const menu = page.locator('dialog.share-dlg');
  await expect(menu).toBeVisible();
  await expect(menu.getByRole('link', { name: 'WhatsApp' })).toHaveAttribute('href', new RegExp(`wa\\.me/\\?text=.*${post.id}`));
  await expect(menu.getByRole('link', { name: 'Facebook' })).toHaveAttribute('href', /facebook\.com\/sharer/);
  const hrefs = await menu.locator('a').evaluateAll((a) => a.map((x) => x.href).join(' '));
  expect(hrefs).not.toContain('manage');
  await menu.getByRole('button', { name: 'Close' }).click();
  await expect(menu).toHaveCount(0);
});

test('poster: opens from the post page and goes back', async ({ page, request }) => {
  const post = await visiblePost(request, page);
  await page.goto(`/#/p/${post.id}`);
  await page.locator('a.pp-poster').click();
  await expect(page).toHaveURL(new RegExp(`#/p/${post.id}/plakat$`));
  await expect(page.locator('.poster-sheet .poster-name')).toHaveText(post.name);
  await expect(page.locator('.poster-sheet .poster-contact')).toContainText('064 1234567');
  await expect(page.locator('.poster-scan svg')).toBeVisible(); // the QR code
  await page.locator('.poster-back').click();
  await expect(page.locator('.pp-name')).toHaveText(post.name);
});

test('report a post', async ({ page, request }) => {
  const post = await visiblePost(request, page);
  await page.goto(`/#/p/${post.id}`);
  await page.getByRole('button', { name: 'Report this post' }).click();
  await page.locator('#r-reason').fill('This looks like an advert');
  await page.getByRole('button', { name: 'Send report' }).click();
  await expect(page.getByText('Thank you, the report was sent.')).toBeVisible();
});

test('filters: the chips decide what the list shows (the 083 rule itself is in 80-regression)', async ({ page, request }) => {
  const lost = await visiblePost(request, page, { kind: 'lost', species: 'cat' });
  const found = await visiblePost(request, page, { kind: 'found', species: 'dog' });
  await openHome(page);
  const chip = (k) => page.locator(`button[data-chip=${k}]`);
  for (const [k, on] of [['lost', 'true'], ['found', 'false'], ['dog', 'false'], ['cat', 'false'], ['days7', 'false']]) await expect(chip(k)).toHaveAttribute('aria-pressed', on);
  const item = (p) => page.locator(`#list button.item[data-id="${p.id}"]`);
  await expect(item(lost)).toBeVisible();
  await expect(item(found)).toHaveCount(0);
  await chip('found').click();
  await expect(chip('found')).toHaveAttribute('aria-pressed', 'true');
  await expect(chip('lost')).toHaveAttribute('aria-pressed', 'true'); // untouched
  await expect(item(found)).toBeVisible();
  await expect(item(lost)).toBeVisible();
  await chip('lost').click(); // only "found" is left on
  await expect(chip('found')).toHaveAttribute('aria-pressed', 'true');
  await expect(item(lost)).toHaveCount(0);
  await chip('dog').click();
  await expect(chip('cat')).toHaveAttribute('aria-pressed', 'false');
  await expect(item(found)).toBeVisible();
  await chip('found').click(); // all kind chips off = no kind filter
  await expect(item(found)).toBeVisible();
  await expect(chip('days7')).toHaveAttribute('aria-pressed', 'false');
});

test('city picker: choose another city', async ({ page }) => {
  await openHome(page);
  await page.locator('#area-btn').click();
  const dlg = page.locator('#city-dlg');
  await expect(dlg).toBeVisible();
  await dlg.locator('#city-q').fill('Nis');
  await dlg.getByRole('button', { name: 'Niš' }).click();
  await expect(page.locator('#area-btn')).toContainText('Niš');
  expect(await page.evaluate(() => localStorage.getItem('gjm.city'))).toBe('nis');
});

test('location denied: the city picker opens and says what to do', async ({ browser }, testInfo) => {
  const { page, context, w } = await freshPage(browser, testInfo, { city: null });
  await page.goto('/');
  const dlg = page.locator('#city-dlg');
  await expect(dlg).toBeVisible({ timeout: 20_000 });
  await dlg.getByRole('button', { name: 'Use my location' }).click();
  await expect(dlg.locator('.city-err')).toContainText('Location is not available');
  await dlg.getByRole('button', { name: 'Beograd' }).click();
  await expect(page.locator('#area-btn')).toContainText('Beograd');
  expect(w.problems).toEqual([]);
  await context.close();
});

test('location allowed: no question, the area shows the nearest city', async ({ browser }, testInfo) => {
  const { page, context, w } = await freshPage(browser, testInfo, { city: null, geolocation: { latitude: 43.32, longitude: 21.9 }, permissions: ['geolocation'] });
  await page.goto('/');
  await expect(page.locator('#area-btn')).toContainText('Niš', { timeout: 20_000 });
  await expect(page.locator('#city-dlg')).toBeHidden();
  expect(w.problems).toEqual([]);
  await context.close();
});

test('three languages: the language button cycles Latin, Cyrillic, English', async ({ browser }, testInfo) => {
  const { page, context, w } = await freshPage(browser, testInfo, { lang: null });
  await openHome(page);
  await expect(page.locator('html')).toHaveAttribute('lang', 'sr-Latn');
  await expect(page.locator('button[data-chip=lost]')).toHaveText('Nestali');
  await page.locator('#lang-btn').click();
  await expect(page.locator('html')).toHaveAttribute('lang', 'sr-Cyrl');
  await expect(page.locator('button[data-chip=lost]')).toHaveText('Нестали');
  await page.locator('#lang-btn').click();
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  await expect(page.locator('button[data-chip=lost]')).toHaveText('Lost');
  await page.reload(); // the choice is kept
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  expect(w.problems).toEqual([]);
  await context.close();
});

test('privacy and terms pages exist in all three languages and are linked from the app', async ({ page, request }) => {
  for (const [path, h1] of [['/privatnost/', /Privatnost/i], ['/privatnost/cirilica/', /[Пп]риватност/], ['/privacy/', /Privacy/i], ['/uslovi/', /Uslov/i], ['/uslovi/cirilica/', /[Уу]слов/], ['/terms/', /Terms/i]]) {
    const res = await request.get(path);
    expect(res.status(), path).toBe(200);
    expect(await res.text(), path).toMatch(h1);
  }
  await openHome(page);
  await expect(page.locator('.legal-links a[data-legal=privacy]')).toHaveAttribute('href', '/privacy/'); // English is the saved language
  await expect(page.locator('.legal-links a[data-legal=terms]')).toHaveAttribute('href', '/terms/');
  await page.goto('/privacy/');
  await expect(page.locator('h1')).toBeVisible();
});

test('the map works with and without the tiles file', async ({ page }) => {
  await openHome(page);
  const msg = page.locator('#map .map-msg');
  if (process.env.E2E_TILES === '1') await expect(msg).toHaveCount(0);
  else await expect(msg).toContainText('Map tiles are not built');
  await expect(page.locator('#map .maplibregl-canvas')).toBeVisible();
  await expect(page.locator('#list-panel')).toBeVisible();
});
