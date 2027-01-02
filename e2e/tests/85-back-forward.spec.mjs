// Story 098: the browser's Back and Forward work in every window. All clicks are real mouse clicks (Playwright presses
// the button the way a person does, so the browser counts them as taps); Back and Forward are the real browser history.
// "Leaves the site" is seen as the address becoming about:blank, the page the test started from.
import { test, expect, env, unique, freshPage, allow } from '../lib/test.mjs';
import { createPost, waitPublic, catJpeg } from '../lib/api.mjs';
import { newSubscription, installFakePush } from '../lib/push.mjs';
import { openHome, publishViaWizard, markSpot, alertsState, openManageLink, watchRequests } from '../lib/ui.mjs';

const HOME = `${env.base}/`;
const depth = (page) => page.evaluate(() => history.state?.d ?? 0); // the history owner's own counter
// A close with X starts its own history step in the background; the test's next Back must wait until that one is done.
const settled = (page, d) => expect.poll(() => depth(page), { message: 'the history step of the close did not finish' }).toBe(d);
const back = (page) => page.goBack();
const forward = (page) => page.goForward();
const atHome = (page) => expect(page).toHaveURL(HOME);
const left = (page) => expect(page).toHaveURL('about:blank');

// The share menu is the one opened by the site when the browser has no system share sheet (it differs by browser).
const noSystemShare = (page) => page.addInitScript(() => { Object.defineProperty(navigator, 'share', { value: undefined, configurable: true }); });

/** A post with its own name, on the list. */
async function listedPost(request, page) {
  const name = unique('BF');
  const post = await createPost(request, { page, photo: true, body: { name } });
  await waitPublic(request, post.id);
  return { ...post, name };
}

/** On a phone the list is a sheet at the bottom: pull it up (one history entry). Returns whether that happened. */
async function pullUp(page) {
  const grab = page.locator('#sheet-grab');
  if (!(await grab.isVisible()) || (await page.locator('#sheet').getAttribute('data-state')) !== 'peek') return false;
  await grab.click();
  await expect(page.locator('#sheet')).not.toHaveAttribute('data-state', 'peek');
  return true;
}

/** The last Backs of a test: the pulled-up list (if it was) collapses, and then Back leaves the site. */
async function leaveSite(page, pulled) {
  await settled(page, pulled ? 1 : 0);
  if (pulled) {
    await back(page);
    await expect(page.locator('#sheet')).toHaveAttribute('data-state', 'peek');
  }
  await back(page);
  await left(page);
}

// ---------------------------------------------------------------- the two big buttons (fix round 1)
for (const [button, label] of [['#act-lost', 'Lost'], ['#act-found', 'Found']]) {
  test(`098 the big button "${label}": Back on step 1 closes the form and stays on the site, Forward opens it again, X leaves no dead step`, async ({ page }) => {
    await openHome(page);
    await page.locator(button).click(); // the real button, through main.js's own wiring
    await expect(page.locator('#post-dlg')).toBeVisible();
    await expect(page.locator('#wz-1')).toBeVisible();

    await back(page);
    await expect(page.locator('#post-dlg')).not.toBeVisible();
    await atHome(page); // without an entry of its own, this Back would have left the site
    await expect(page.locator('#map .maplibregl-canvas')).toBeVisible();

    await forward(page);
    await expect(page.locator('#post-dlg')).toBeVisible();
    await expect(page.locator('#wz-1')).toBeVisible();

    await page.locator('#pf-cancel').click(); // X
    await expect(page.locator('#post-dlg')).not.toBeVisible();
    await settled(page, 0);
    await back(page); // no dead step: this Back leaves the site, and does not reopen the form
    await left(page);
  });
}

// ---------------------------------------------------------------- form steps
test('098 form steps 1-2-3: text, species and photo stay going back and forward; a wrong field stops Forward', async ({ page }) => {
  await openHome(page);
  await page.locator('#act-lost').click();
  const dlg = page.locator('#post-dlg');
  await dlg.locator('input[name=species][value=dog]').check({ force: true });
  await page.setInputFiles('#photo-input', { name: 'pet.jpg', mimeType: 'image/jpeg', buffer: catJpeg() });
  await expect(page.locator('#photo-list li')).toHaveCount(1);
  await page.locator('#wz-next').click();
  await expect(page.locator('#wz-2')).toBeVisible();
  await page.locator('#wz-next').click(); // no pin yet: stays
  await expect(page.locator('#e-pin')).not.toHaveText('');
  await expect(page.locator('#wz-2')).toBeVisible();
  await page.locator('#wz-map').click();
  await expect(page.locator('#pin-text')).toContainText(/\d/);
  await page.locator('#wz-next').click();
  await expect(page.locator('#wz-3')).toBeVisible();
  const name = unique('Typed');
  await dlg.locator('input[name=name]').fill(name);
  await dlg.locator('textarea[name=description]').fill('Typed description');

  await back(page); // 3 -> 2
  await expect(page.locator('#wz-2')).toBeVisible();
  await expect(page.locator('#pin-text')).toContainText(/\d/);
  await back(page); // 2 -> 1
  await expect(page.locator('#wz-1')).toBeVisible();
  await expect(dlg.locator('input[name=species][value=dog]')).toBeChecked();
  await expect(page.locator('#photo-list li')).toHaveCount(1);
  await back(page); // 1 -> closed
  await expect(dlg).not.toBeVisible();
  await atHome(page);

  await forward(page);
  await expect(dlg).toBeVisible();
  await expect(page.locator('#wz-1')).toBeVisible();
  await forward(page);
  await expect(page.locator('#wz-2')).toBeVisible();
  await forward(page);
  await expect(page.locator('#wz-3')).toBeVisible();
  await expect(dlg.locator('input[name=name]')).toHaveValue(name);
  await expect(dlg.locator('textarea[name=description]')).toHaveValue('Typed description');

  // Forward cannot skip an error: the date of step 2 is emptied, so going on to step 3 again is refused.
  await back(page);
  await expect(page.locator('#wz-2')).toBeVisible();
  await dlg.locator('input[name=last_seen_at]').fill('');
  const d2 = await depth(page);
  await forward(page);
  await expect(page.locator('#e-when')).not.toHaveText('');
  await expect(page.locator('#wz-2')).toBeVisible();
  await expect(page.locator('#wz-3')).not.toBeVisible();
  await expect.poll(() => depth(page)).toBe(d2); // the browser is back on the step-2 entry
});

// ---------------------------------------------------------------- published screen
test('098 publish, then Back twice and Forward: the first Back keeps the link screen with a visible reminder, Forward never publishes again', async ({ page }) => {
  let posted = 0;
  page.on('request', (r) => { if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/v1/posts') posted++; });
  await openHome(page);
  const post = await publishViaWizard(page, { kind: 'lost', species: 'cat', name: unique('Pub') });
  expect(posted).toBe(1);
  const d = await depth(page);

  await back(page); // first Back: stays, and says why
  await expect(page.locator('#tk-msg')).not.toHaveText('');
  await expect(page.locator('#tk-msg')).toBeInViewport();
  await expect(page.locator('#wz-done')).toBeVisible();
  await expect.poll(() => depth(page)).toBe(d);
  expect(await page.locator('#tk-link').inputValue()).toBe(post.manageLink); // the link is still there

  await back(page); // second Back: leaves the window, not the site
  await expect(page.locator('#post-dlg')).not.toBeVisible();
  await atHome(page);
  await expect.poll(() => depth(page)).toBe(0);

  await forward(page); // the form (filled, published) never comes back
  await expect(page.locator('#post-dlg')).not.toBeVisible();
  await expect.poll(() => depth(page)).toBe(0);
  expect(posted).toBe(1);
});

// ---------------------------------------------------------------- alerts, city, "Pomogli smo"
test('098 alerts: Back from the pin step saves nothing, Forward returns to the pin step, Back closes the window @chromium-only', async ({ page, context }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'no push in WebKit');
  await installFakePush(context, newSubscription());
  await openHome(page);
  await page.locator('#alerts-btn').click();
  const dlg = page.locator('#alerts-dlg');
  const start = dlg.getByRole('button', { name: 'Tell me about lost pets nearby' });
  const pinStep = dlg.getByRole('heading', { name: 'Mark a place' });
  await start.click();
  await expect(pinStep).toBeVisible();

  await back(page);
  await expect(pinStep).not.toBeVisible();
  await expect(start).toBeVisible(); // back at the list of places, still in the window
  expect(await alertsState(page)).toBeNull(); // nothing was saved
  await forward(page);
  await expect(pinStep).toBeVisible();
  expect(await alertsState(page)).toBeNull();

  await markSpot(page);
  expect((await alertsState(page)).places).toHaveLength(1);
  await expect.poll(() => depth(page)).toBe(1); // the pin step's entry went with the confirmation
  await back(page);
  await expect(dlg).not.toBeVisible();
  await atHome(page);
  expect((await alertsState(page)).places).toHaveLength(1); // Back does not remove the place either
});

test('098 city choice: Back closes it, Forward opens it again, choosing a city leaves no dead step', async ({ page }) => {
  await openHome(page);
  await page.locator('#area-btn').click();
  const dlg = page.locator('#city-dlg');
  await expect(dlg).toBeVisible();
  await back(page);
  await expect(dlg).not.toBeVisible();
  await atHome(page);
  await forward(page);
  await expect(dlg).toBeVisible();
  await page.locator('#city-q').fill('Subotica');
  await dlg.getByRole('button', { name: 'Subotica' }).click();
  await expect(page.locator('#area-btn')).toContainText('Subotica');
  await settled(page, 0);
  await back(page);
  await left(page);
});

test('098 "We helped them get found": Back closes it, Forward opens it again, X leaves no dead step', async ({ page }) => {
  await openHome(page);
  const pulled = await pullUp(page);
  await page.locator('#open-reunited').click();
  const dlg = page.locator('#reunited-dlg');
  await expect(dlg).toBeVisible();
  await back(page);
  await expect(dlg).not.toBeVisible();
  await forward(page);
  await expect(dlg).toBeVisible();
  await dlg.getByRole('button', { name: 'Close' }).click();
  await expect(dlg).not.toBeVisible();
  await leaveSite(page, pulled);
});

// ---------------------------------------------------------------- post, share, poster
test('098 post, share and poster: each Back goes one step, Forward returns, closing with the button leaves no dead step', async ({ page, request }) => {
  await noSystemShare(page);
  const post = await listedPost(request, page);
  await openHome(page);
  await pullUp(page);
  await page.locator('#list button.item', { hasText: post.name }).click();
  const postPage = page.locator('.post-page');
  await expect(postPage.locator('.pp-name')).toHaveText(post.name);

  // share
  await page.locator('.pp-share').click();
  const share = page.getByRole('dialog', { name: 'Share this post' });
  await expect(share).toBeVisible();
  await back(page);
  await expect(share).not.toBeVisible();
  await expect(postPage.locator('.pp-name')).toBeVisible();
  await forward(page);
  await expect(page.getByRole('dialog', { name: 'Share this post' })).toBeVisible();
  await page.getByRole('dialog', { name: 'Share this post' }).getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('dialog', { name: 'Share this post' })).toHaveCount(0);
  await expect(postPage.locator('.pp-name')).toBeVisible();

  // poster
  await page.locator('.pp-poster').click();
  await expect(page.locator('.poster-page')).toBeVisible();
  await back(page);
  await expect(page.locator('.poster-page')).not.toBeVisible();
  await expect(postPage.locator('.pp-name')).toBeVisible();
  await forward(page);
  await expect(page.locator('.poster-page')).toBeVisible();
  await page.locator('.poster-back').click();
  await expect(page.locator('.poster-page')).not.toBeVisible();
  await expect(postPage.locator('.pp-name')).toBeVisible();

  // the post itself: the share and the poster left nothing behind, so one Back closes the post
  await back(page);
  await expect(postPage.locator('.pp-name')).not.toBeVisible();
  await expect(page.locator('#list button.item', { hasText: post.name })).toBeVisible();
  await leaveSite(page, false); // opening a post from the list collapses the pulled-up list, and its entry with it
});

test('098 pulled-up list on a phone: Back collapses it, Forward pulls it up; a post and its share from it take one Back each, then Back leaves', async ({ page, request }) => {
  await noSystemShare(page);
  await page.setViewportSize({ width: 375, height: 812 });
  const post = await listedPost(request, page);
  await openHome(page);
  expect(await pullUp(page)).toBe(true);
  await back(page);
  await expect(page.locator('#sheet')).toHaveAttribute('data-state', 'peek');
  await atHome(page);
  await forward(page);
  await expect(page.locator('#sheet')).not.toHaveAttribute('data-state', 'peek');

  await page.locator('#list button.item', { hasText: post.name }).click();
  await expect(page.locator('.post-page .pp-name')).toHaveText(post.name);
  await expect(page.locator('#sheet')).toHaveAttribute('data-state', 'peek');
  await page.locator('.pp-share').click();
  const share = page.getByRole('dialog', { name: 'Share this post' });
  await expect(share).toBeVisible();
  await settled(page, 2); // the post and the share
  await back(page);
  await expect(share).not.toBeVisible();
  await expect(page.locator('.post-page .pp-name')).toBeVisible();
  await back(page);
  await expect(page.locator('.post-page .pp-name')).not.toBeVisible();
  await forward(page); // Forward shows the post again
  await expect(page.locator('.post-page .pp-name')).toBeVisible();
  await back(page);
  await expect(page.locator('.post-page .pp-name')).not.toBeVisible();
  await settled(page, 0);
  await back(page);
  await left(page);
});

// ---------------------------------------------------------------- reload and direct links
test('098 reload with the form open on step 2: the page opens in a sane state and one Back leaves', async ({ page }) => {
  const net = watchRequests(page); // before the page opens
  await openHome(page);
  net.mark();
  await page.locator('#act-lost').click();
  await page.locator('#wz-next').click();
  await expect(page.locator('#wz-2')).toBeVisible();
  // Story 113: let the small map finish loading so the reload does not cut off its requests
  // (the map library logs an empty "Error" for a cut-off request).
  await expect(page.locator('#wz-map .maplibregl-canvas')).toBeVisible();
  await net.idle();
  await page.reload();
  await expect(page.locator('#map .maplibregl-canvas')).toBeVisible();
  await expect.poll(() => page.evaluate(() => history.state)).toBeNull(); // stepped below the window entries
  await expect(page.locator('#post-dlg')).not.toBeVisible();
  await atHome(page);
  await back(page);
  await left(page);
});

for (const kind of ['lost', 'found']) {
  test(`098 link ?new=${kind}: the first Back leaves to the page before, X shows the map`, async ({ page }) => {
    await page.goto('/terms/');
    const before = page.url();
    await openHome(page, `?new=${kind}`);
    await expect(page.locator('#post-dlg')).toBeVisible();
    await back(page);
    await expect(page).toHaveURL(before);

    await openHome(page, `?new=${kind}`);
    await expect(page.locator('#post-dlg')).toBeVisible();
    await page.locator('#pf-cancel').click();
    await expect(page.locator('#post-dlg')).not.toBeVisible();
    await expect(page.locator('#map .maplibregl-canvas')).toBeVisible();
    await back(page);
    await expect(page).toHaveURL(before); // nothing dead was left behind
  });
}

test('098 links /p/{id} and #manage=: the first Back leaves to the page before, X on the post shows the map', async ({ page, request }) => {
  const post = await listedPost(request, page);
  await page.goto('/terms/');
  const before = page.url();

  await page.goto(`/p/${post.id}`);
  await expect(page.locator('.post-page .pp-name')).toHaveText(post.name);
  await back(page);
  await expect(page).toHaveURL(before);

  await page.goto(`/p/${post.id}`);
  await expect(page.locator('.post-page .pp-name')).toHaveText(post.name);
  await page.locator('.pp-back').click();
  await expect(page.locator('.post-page .pp-name')).not.toBeVisible();
  await expect(page.locator('#map .maplibregl-canvas')).toBeVisible();
  await back(page);
  await expect(page).toHaveURL(before);

  await openManageLink(page, `/#manage=${post.id}.${post.manage_token}`);
  await back(page);
  await expect(page).toHaveURL(before);
});

// ---------------------------------------------------------------- the same window closed with X, for each window
test('098 closing with X then Back leaves no dead step (alerts, city, share) @chromium-only', async ({ page, request, context }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'no push in WebKit');
  await installFakePush(context, newSubscription());
  await noSystemShare(page);
  const post = await listedPost(request, page);

  await openHome(page);
  await page.locator('#alerts-btn').click();
  await expect(page.locator('#alerts-dlg')).toBeVisible();
  await page.locator('#alerts-dlg').getByRole('button', { name: 'Close' }).click();
  await expect(page.locator('#alerts-dlg')).not.toBeVisible();
  await settled(page, 0);
  await back(page);
  await left(page);

  await openHome(page);
  await page.locator('#area-btn').click();
  await page.locator('#city-dlg').getByRole('button', { name: 'Close' }).click();
  await expect(page.locator('#city-dlg')).not.toBeVisible();
  await settled(page, 0);
  await back(page);
  await left(page);

  await openHome(page, `#/p/${post.id}`);
  await expect(page.locator('.post-page .pp-name')).toHaveText(post.name);
  await page.locator('.pp-share').click();
  await page.getByRole('dialog', { name: 'Share this post' }).getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('dialog', { name: 'Share this post' })).toHaveCount(0);
  await settled(page, 0);
  await back(page); // the post was opened by a link: this Back leaves, and no share entry stays
  await left(page);
});

// ---------------------------------------------------------------- admin
test('098 admin: Back from the statistics tab returns to the queue, Forward to the statistics', async ({ browser }, testInfo) => {
  const { page, context, w } = await freshPage(browser, testInfo, { httpCredentials: { username: env.adminUser, password: env.adminPass } });
  page.on('dialog', (d) => d.accept(env.adminToken));
  allow(page, /status of 429/); // the admin API is rate limited and shared by all tests
  await page.goto('/admin/');
  await expect(page.locator('#tab-queue')).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#tab-stats').click();
  await expect(page.locator('#tab-stats')).toHaveAttribute('aria-pressed', 'true');
  await back(page);
  await expect(page.locator('#tab-queue')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#view-stats')).not.toBeVisible();
  await expect(page).toHaveURL(/\/admin\/$/); // still in the admin page
  await forward(page);
  await expect(page.locator('#tab-stats')).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#tab-queue').click(); // the tab button closes its step: one Back now leaves the admin page
  await settled(page, 0);
  await back(page);
  await left(page);
  expect(w.problems).toEqual([]);
  await context.close();
});
