// Flows: share, poster, reports, filters, city picker, location, languages, privacy and terms pages.
import { test, expect, unique, freshPage, allow } from '../lib/test.mjs';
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

// ---- Story 110: the map credit is visible on every map, the pin can be set by keyboard, the map line leaves the buttons free ----
const SIZES = [['phone', { width: 320, height: 640 }], ['desktop', { width: 1280, height: 800 }]];

/** The element at the centre of the credit is the credit itself (nothing lies over it) and the text is readable. */
async function creditIsOnTop(loc) {
  await loc.scrollIntoViewIfNeeded();
  await expect(loc).toContainText('OpenStreetMap');
  const r = await loc.evaluate((n) => {
    const b = n.getBoundingClientRect();
    const hit = document.elementFromPoint(b.x + b.width / 2, b.y + b.height / 2);
    return { ok: n === hit || n.contains(hit), hit: `${hit?.tagName}#${hit?.id}.${hit?.className} at ${Math.round(b.y)} h ${Math.round(b.height)}`, font: parseFloat(getComputedStyle(n).fontSize), right: b.right, vw: innerWidth };
  });
  expect(r.ok, `something lies over the map credit: ${r.hit}`).toBe(true);
  expect(r.font).toBeGreaterThanOrEqual(10);
  expect(r.right).toBeLessThanOrEqual(r.vw);
}

for (const [label, size] of SIZES) {
  test(`110 the map credit is on the main map, above the buttons and the list (${label})`, async ({ page }) => {
    await page.setViewportSize(size);
    await openHome(page);
    const credit = page.locator('#map .maplibregl-ctrl-attrib');
    await creditIsOnTop(credit);
    if (size.width < 768) {
      for (const state of ['peek', 'half']) { // full: the list covers the map, nothing of it is left to credit
        while ((await page.locator('#sheet').getAttribute('data-state')) !== state) await page.locator('#sheet-grab').click();
        await expect.poll(async () => {
          const c = await credit.boundingBox();
          const s = await page.locator('#sheet').boundingBox();
          return c.y + c.height <= s.y + 1;
        }, { message: `credit above the list (${state})` }).toBe(true);
        await creditIsOnTop(credit);
      }
    }
  });

  test(`110 the map credit is on the form map (${label})`, async ({ page }) => {
    await page.setViewportSize(size);
    await openHome(page);
    await page.locator('#act-lost').click();
    await page.locator('#post-dlg input[name=species][value=cat]').check({ force: true });
    await page.locator('#wz-next').click();
    await expect(page.locator('#wz-map canvas')).toBeVisible({ timeout: 15_000 });
    await creditIsOnTop(page.locator('#wz-map .maplibregl-ctrl-attrib'));
  });

  test(`110 the map credit is on the map of the alerts window (${label})`, async ({ page }, testInfo) => {
    test.skip(testInfo.project.name === 'iphone-webkit', 'on an iPhone the bell asks to add the site to the Home Screen first (covered by 077)');
    await page.setViewportSize(size);
    await openHome(page);
    await page.locator('#alerts-btn').click();
    const dlg = page.locator('#alerts-dlg');
    await dlg.getByRole('button', { name: 'Tell me about lost pets nearby' }).click();
    await expect(dlg.locator('.alerts-map canvas')).toBeVisible();
    await creditIsOnTop(dlg.locator('.alerts-map .maplibregl-ctrl-attrib'));
  });

  test(`110 the line on the map leaves the zoom and location buttons free (${label})`, async ({ page }) => {
    allow(page, /maplibre-gl|ERR_FAILED/);
    await page.setViewportSize(size);
    await page.route(/\/vendor\/maplibre-gl\.js/, (r) => r.abort());
    await page.goto('/');
    const line = page.locator('#map .map-off');
    await expect(line).toContainText('The map cannot be shown');
    // The buttons are not there without the library, so check the space they would use: the right-hand 50 px of the map.
    const box = await line.boundingBox();
    const map = await page.locator('#map').boundingBox();
    expect(box.x + box.width).toBeLessThanOrEqual(map.x + map.width - 50);
  });
}

test('110 with the map running, the map line does not lie over the zoom and location buttons', async ({ page }) => {
  await openHome(page);
  const msg = page.locator('#map .map-msg');
  test.skip(await msg.count() === 0, 'this stack has tiles: no line');
  const m = await msg.boundingBox();
  for (const b of await page.locator('#map .maplibregl-ctrl-top-right button').all()) {
    const r = await b.boundingBox();
    const apart = m.x + m.width <= r.x || r.x + r.width <= m.x || m.y + m.height <= r.y || r.y + r.height <= m.y;
    expect(apart, 'the map line overlaps a map button').toBe(true);
  }
});

// Fix round 1 (PM check of PR 112): the credit covers no map button, its links open in a new tab, and the pin stays on the map.
const SIZES3 = [['320x568', { width: 320, height: 568 }], ['375x812', { width: 375, height: 812 }], ['desktop', { width: 1280, height: 800 }]];

const openMain = async (page) => { await openHome(page); return page.locator('#map'); };
const openForm = async (page) => {
  await openHome(page);
  await page.locator('#act-lost').click();
  await page.locator('#post-dlg input[name=species][value=cat]').check({ force: true });
  await page.locator('#wz-next').click();
  await expect(page.locator('#wz-map canvas')).toBeVisible({ timeout: 15_000 });
  return page.locator('#wz-map');
};
const openAlerts = async (page) => {
  await openHome(page);
  await page.locator('#alerts-btn').click();
  const dlg = page.locator('#alerts-dlg');
  await dlg.getByRole('button', { name: 'Tell me about lost pets nearby' }).click();
  await expect(dlg.locator('.alerts-map canvas')).toBeVisible();
  return dlg.locator('.alerts-map');
};
const MAPS = [['main map', openMain], ['form map', openForm], ['alerts map', openAlerts]];

for (const [label, size] of SIZES3) {
  for (const [name, open] of MAPS) {
    test(`110 fix 1: the credit covers no button and opens in a new tab, ${name} (${label})`, async ({ page }, testInfo) => {
      test.skip(name === 'alerts map' && testInfo.project.name === 'iphone-webkit', 'on an iPhone the bell asks to add the site to the Home Screen first (covered by 077)');
      await page.setViewportSize(size);
      const map = await open(page);
      const credit = map.locator('.maplibregl-ctrl-attrib');
      await expect(credit).toContainText('OpenStreetMap');
      const links = credit.locator('a');
      expect(await links.count()).toBeGreaterThan(0);
      for (const a of await links.all()) {
        await expect(a).toHaveAttribute('target', '_blank');
        await expect(a).toHaveAttribute('rel', /noopener/);
      }
      if (name !== 'main map') await expect(links).toHaveCount(1); // the small maps show only "© OpenStreetMap"
      const c = await credit.boundingBox();
      for (const b of await map.locator('.maplibregl-ctrl button').all()) {
        if (!(await b.isVisible())) continue;
        const r = await b.boundingBox();
        const apart = c.x + c.width <= r.x || r.x + r.width <= c.x || c.y + c.height <= r.y || r.y + r.height <= c.y;
        expect(apart, `the credit overlaps a map button (${await b.getAttribute('aria-label')})`).toBe(true);
      }
    });
  }

  for (const [name, open] of MAPS.slice(1)) {
    test(`110 fix 1: a pin moved 25 times by arrow key is still inside the map, ${name} (${label})`, async ({ page }, testInfo) => {
      test.skip(name === 'alerts map' && testInfo.project.name === 'iphone-webkit', 'on an iPhone the bell asks to add the site to the Home Screen first (covered by 077)');
      await page.setViewportSize(size);
      const map = await open(page);
      await map.locator('canvas').focus();
      await page.keyboard.press('Enter'); // the pin goes to the middle
      const pin = map.locator('.maplibregl-marker');
      await expect(pin).toBeVisible();
      await pin.focus();
      for (let i = 0; i < 25; i++) await page.keyboard.press(i % 2 ? 'ArrowRight' : 'ArrowUp');
      await expect(pin).toBeFocused();
      const m = await map.boundingBox();
      const p = await pin.boundingBox();
      expect(p.x).toBeGreaterThanOrEqual(m.x);
      expect(p.y).toBeGreaterThanOrEqual(m.y);
      expect(p.x + p.width).toBeLessThanOrEqual(m.x + m.width);
      expect(p.y + p.height).toBeLessThanOrEqual(m.y + m.height);
    });
  }
}

test('110 a whole post is published with the keyboard only',async ({ page }) => {
  await openHome(page);
  const press = async (sel, key = 'Enter') => { await page.locator(sel).focus(); await page.keyboard.press(key); };
  await press('#act-lost');
  await expect(page.locator('#post-dlg')).toBeVisible();
  await press('#post-dlg input[name=species][value=cat]', 'Space');
  await expect(page.locator('#post-dlg input[name=species][value=cat]')).toBeChecked();
  await press('#wz-next');
  await expect(page.locator('#wz-2')).toBeVisible();
  const canvas = page.locator('#wz-map canvas');
  await expect(canvas).toBeVisible({ timeout: 15_000 });
  await canvas.focus();
  await page.keyboard.press('ArrowRight'); // the map pans
  await page.keyboard.press('Enter'); // the pin goes to the middle
  await expect(page.locator('#pin-text')).toContainText(/\d/);
  const first = await page.locator('#pin-text').innerText();
  const pin = page.locator('#wz-map .maplibregl-marker');
  await expect(pin).toHaveAttribute('aria-label', /Arrow keys/);
  await pin.focus();
  await page.keyboard.press('ArrowUp'); // the pin moves about 100 m
  await expect(pin).toBeFocused();
  await expect(page.locator('#pin-text')).not.toHaveText(first); // the status line reads the new place out
  await press('#wz-next');
  await expect(page.locator('#wz-3')).toBeVisible();
  await page.locator('#post-dlg input[name=contact]').focus();
  await page.keyboard.type('Call after six in the evening');
  await press('#pf-submit');
  await expect(page.locator('#wz-done')).toBeVisible({ timeout: 30_000 });
});

// ---- Story 114: an empty list shows an example card and a line about the other kind nearby ----
// /api/v1/posts is answered in the test itself, so no other test's posts can get in.
const mockPost = (i, kind) => ({
  id: `11400000-0000-4000-8000-${String(i).padStart(12, '0')}`, kind, species: 'cat', name: `Mock${i}`, description: 'A short description',
  photos: [], last_seen_point: { lat: 44.8, lon: 20.46 }, last_seen_at: new Date().toISOString(), created_at: new Date().toISOString(), chipped: 'unknown', status: 'active',
});
const many = (n, kind, from = 1) => Array.from({ length: n }, (_, i) => mockPost(from + i, kind));

/** Answers the list by kind (no kind = both). `hold` delays the first answer; `fail` answers 500. Returns the kinds asked for. */
async function answerPosts(page, { lost = [], found = [], hold = null, fail = false } = {}) {
  const asked = [];
  await page.route((u) => u.pathname === '/api/v1/posts', async (route) => {
    const kind = new URL(route.request().url()).searchParams.get('kind');
    asked.push(kind ?? 'both');
    if (hold) await hold;
    if (fail) { await route.fulfill({ status: 500, json: { error: 'x' } }); return; }
    await route.fulfill({ json: kind === 'lost' ? lost : kind === 'found' ? found : [...lost, ...found] });
  });
  return asked;
}

test.describe('114 empty list example', () => {
  test('empty here and found pets nearby: the line, the example card, and "Show" turns the found chip on', async ({ page }) => {
    const asked = await answerPosts(page, { found: many(3, 'found') });
    await openHome(page);
    await expect(page.locator('#status')).toHaveText('No posts in this area.');
    const extra = page.locator('#empty-extra');
    await expect(extra).toBeVisible();
    await expect(extra).toHaveAttribute('data-nosnippet', '');
    await expect(extra.locator('.ex-found')).toContainText('There are 3 found pets in this area.');
    await expect(extra.locator('.ex-title')).toHaveText('This is what a post looks like');
    const card = extra.locator('.ex-card');
    await expect(card).toContainText('Mica');
    await expect(card.locator('.tag')).toHaveText('Example');
    await expect(card).toContainText('Cat · tabby, red collar');
    await expect(card).toContainText('Where it was last seen · 2 hours ago');
    await expect(card.getByRole('img', { name: 'Example: a tabby cat with a red collar' })).toHaveAttribute('src', /^img\/example-cat\.jpg$|\/img\/example-cat\.jpg$/);
    await expect(card.locator('button, a, [data-id], [id]')).toHaveCount(0);
    await expect(page.locator('#list button.item')).toHaveCount(0);
    await expect.poll(() => card.evaluate((n) => n.querySelector('img').naturalWidth)).toBe(228);
    await expect(card).toHaveAttribute('role', 'group');
    await expect(card).toHaveAttribute('aria-label', 'Example: This is what a post looks like');
    // At most one question per list load (an aborted one is asked again, a finished one for the same area is not).
    expect(asked.filter((k) => k === 'found').length).toBeLessThanOrEqual(asked.filter((k) => k === 'lost').length);
    await page.getByRole('button', { name: 'Show', exact: true }).click();
    await expect(page.locator('button[data-chip=found]')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('button[data-chip=lost]')).toHaveAttribute('aria-pressed', 'true'); // the first one stays on
    await expect(page.locator('#list button.item')).toHaveCount(3);
    await expect(page.locator('#list button.item').first()).toBeFocused();
    await expect(extra).toBeHidden();
  });

  test('114 fix 1: on a phone the whole example card is in the closed panel at first open, and the order is example, then button', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 664 });
    const inside = () => page.evaluate(() => {
      const c = document.querySelector('#empty-extra .ex-card').getBoundingClientRect();
      const s = document.querySelector('#sheet').getBoundingClientRect();
      return c.top >= s.top && c.bottom <= s.bottom;
    });
    await answerPosts(page); // nothing nearby: no line
    await openHome(page);
    await expect(page.locator('#empty-extra .ex-card')).toBeVisible();
    await expect(page.locator('#sheet')).toHaveAttribute('data-state', 'peek');
    await expect.poll(inside).toBe(true);
    const order = await page.evaluate(() => [...document.querySelector('#list-panel').children].map((n) => n.id).filter(Boolean));
    expect(order.indexOf('empty-extra')).toBeLessThan(order.indexOf('open-reunited'));
    // The copyright line is not covered by the panel.
    await expect.poll(async () => {
      const c = await page.locator('#map .maplibregl-ctrl-attrib').boundingBox();
      const s = await page.locator('#sheet').boundingBox();
      return c.y + c.height <= s.y + 1;
    }).toBe(true);
  });

  test('114 fix 2: the closed panel leaves the location button free at 375x553 and shows the whole card at 390x664', async ({ page }) => {
    await answerPosts(page);
    await page.setViewportSize({ width: 375, height: 553 });
    await openHome(page);
    await expect(page.locator('#empty-extra .ex-card')).toBeVisible();
    await expect(page.locator('#sheet')).toHaveAttribute('data-state', 'peek');
    await expect(page.locator('.maplibregl-ctrl-geolocate')).toBeVisible();
    await expect.poll(() => page.evaluate(() => {
      const b = document.querySelector('.maplibregl-ctrl-geolocate').getBoundingClientRect();
      const s = document.querySelector('#sheet').getBoundingClientRect();
      const free = window.innerHeight - document.querySelector('.actions').offsetHeight;
      return s.top >= b.bottom + 7.5 && s.height / free > 0.31;
    })).toBe(true);
    await page.setViewportSize({ width: 390, height: 664 });
    await expect.poll(() => page.evaluate(() => {
      const c = document.querySelector('#empty-extra .ex-card').getBoundingClientRect();
      const s = document.querySelector('#sheet').getBoundingClientRect();
      return c.top >= s.top && c.bottom <= s.bottom;
    })).toBe(true);
  });

  test('114 fix 1: with the line about found pets the card is still whole; after "Show" the closed panel is 30% again', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 664 });
    await answerPosts(page, { found: many(2, 'found') });
    await openHome(page);
    await expect(page.locator('#empty-extra .ex-found')).toBeVisible();
    await expect.poll(() => page.evaluate(() => {
      const c = document.querySelector('#empty-extra .ex-card').getBoundingClientRect();
      return c.bottom <= document.querySelector('#sheet').getBoundingClientRect().bottom;
    })).toBe(true);
    await page.getByRole('button', { name: 'Show', exact: true }).click();
    await expect(page.locator('#list button.item')).toHaveCount(2);
    await expect(page.locator('#sheet')).toHaveAttribute('data-state', 'peek');
    await expect.poll(() => page.evaluate(() => {
      const h = document.querySelector('#sheet').getBoundingClientRect().height;
      const free = window.innerHeight - document.querySelector('.actions').offsetHeight;
      return Math.abs(h / free - 0.3) < 0.01;
    })).toBe(true);
  });

  test('only "Found" on: the line is about lost pets', async ({ page }) => {
    await answerPosts(page, { lost: many(2, 'lost') });
    await openHome(page, '?kind=found');
    await expect(page.locator('#empty-extra .ex-found')).toContainText('There are 2 lost pets in this area.');
    await page.getByRole('button', { name: 'Show', exact: true }).click();
    await expect(page.locator('button[data-chip=lost]')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('button[data-chip=found]')).toHaveAttribute('aria-pressed', 'true');
  });

  test('empty here and nothing nearby: the example only, no line', async ({ page }) => {
    await answerPosts(page);
    await openHome(page);
    await expect(page.locator('#empty-extra .ex-card')).toBeVisible();
    await expect(page.locator('#empty-extra .ex-found')).toHaveCount(0);
  });

  test('one lost post: no example and no second question', async ({ page }) => {
    const asked = await answerPosts(page, { lost: many(1, 'lost'), found: many(2, 'found', 10) });
    await openHome(page);
    await expect(page.locator('#list button.item')).toHaveCount(1);
    await expect(page.locator('#empty-extra')).toBeHidden();
    await expect(page.locator('#empty-extra .ex-card')).toHaveCount(0);
    expect(asked).not.toContain('found');
  });

  test('an error shows no example', async ({ page }) => {
    allow(page, /status of 500/);
    await answerPosts(page, { fail: true });
    await openHome(page);
    await expect(page.locator('#status')).toHaveText('Could not load posts.');
    await expect(page.locator('#empty-extra')).toBeHidden();
    await expect(page.locator('#empty-extra .ex-card')).toHaveCount(0);
  });

  test('a slow first answer shows no example until the server has answered', async ({ page }) => {
    let release;
    const hold = new Promise((ok) => { release = ok; });
    await answerPosts(page, { hold });
    await page.goto('/');
    await expect(page.locator('#map .maplibregl-canvas')).toBeVisible();
    await expect(page.locator('#status')).toHaveText('Loading...');
    await page.waitForTimeout(500);
    await expect(page.locator('#empty-extra')).toBeHidden();
    release();
    await expect(page.locator('#status')).toHaveText('No posts in this area.');
    await expect(page.locator('#empty-extra .ex-card')).toBeVisible();
  });

  test('both kind chips on: the example stays, no question about the other kind', async ({ page }) => {
    const asked = await answerPosts(page, { found: many(2, 'found') });
    await openHome(page);
    await expect(page.locator('#empty-extra .ex-found')).toBeVisible();
    // The newest route wins: from here the server answers empty for both kinds.
    const asked2 = await answerPosts(page);
    await page.locator('button[data-chip=found]').click();
    await expect(page.locator('button[data-chip=found]')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#status')).toHaveText('No posts in this area.');
    await expect(page.locator('#empty-extra .ex-card')).toBeVisible();
    await expect(page.locator('#empty-extra .ex-found')).toHaveCount(0);
    // A late map settle can reload the list once before the tap; from the first "both" on, nothing asks for one kind.
    const fromBoth = asked2.slice(asked2.indexOf('both'));
    expect(asked2).toContain('both');
    expect(fromBoth.every((k) => k === 'both')).toBe(true);
    expect(asked.filter((k) => k === 'found').length).toBeLessThanOrEqual(asked.filter((k) => k === 'lost').length);
  });

  test.describe('languages', () => {
    test.use({ lang: 'sr-Latn' });
    test('three languages: the example and the line follow the language button', async ({ page }) => {
      await answerPosts(page, { found: many(2, 'found') });
      await openHome(page);
      const extra = page.locator('#empty-extra');
      await expect(extra.locator('.ex-title')).toHaveText('Ovako izgleda oglas');
      await expect(extra.locator('.tag')).toHaveText('Primer');
      await expect(extra.locator('.ex-found')).toContainText('U ovom području ima 2 pronađena ljubimca.');
      await expect(extra.getByRole('button', { name: 'Prikaži' })).toBeVisible();
      await expect(page.locator('#status')).toHaveText('Nema oglasa u ovom području.');
      await page.locator('#lang-btn').click();
      await expect(extra.locator('.ex-title')).toHaveText('Овако изгледа оглас');
      await expect(extra.locator('.tag')).toHaveText('Пример');
      await expect(extra.locator('.ex-found')).toContainText('У овом подручју има 2 пронађена љубимца.');
      await expect(extra.getByRole('button', { name: 'Прикажи' })).toBeVisible();
      await page.locator('#lang-btn').click();
      await expect(extra.locator('.ex-title')).toHaveText('This is what a post looks like');
      await expect(extra.locator('.ex-found')).toContainText('There are 2 found pets in this area.');
      await expect(extra.getByRole('button', { name: 'Show' })).toBeVisible();
    });

    test('number forms 1, 2, 5 and 21 in the found line', async ({ page }) => {
      const forms = { 1: 'pronađen ljubimac.', 2: 'pronađena ljubimca.', 5: 'pronađenih ljubimaca.', 21: 'pronađen ljubimac.' };
      for (const [n, text] of Object.entries(forms)) {
        await answerPosts(page, { found: many(Number(n), 'found') }); // the newest route wins
        await openHome(page);
        await expect(page.locator('#empty-extra .ex-found span')).toHaveText(`U ovom području ima ${n} ${text}`);
      }
    });
  });

  test('320 px wide: the example is not cut off and nothing sticks out sideways', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await answerPosts(page, { found: many(5, 'found') });
    await openHome(page);
    const card = page.locator('#empty-extra .ex-card');
    await expect(card).toBeAttached();
    const over = await page.evaluate(() => {
      const panel = document.getElementById('list-panel');
      return [...document.querySelectorAll('#empty-extra *')].filter((n) => n.scrollWidth > n.clientWidth + 1 && getComputedStyle(n).display !== 'inline').length + (panel.scrollWidth > panel.clientWidth + 1 ? 1 : 0);
    });
    expect(over).toBe(0);
  });
});
