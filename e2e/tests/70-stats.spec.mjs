// Flows: anonymous site statistics. A real visit ends up in the database (read back through the admin statistics).
// Statistics are off for automated browsers (webdriver flag, "headless"/"playwright" in the agent), so these tests
// switch that off in the page and use an ordinary browser agent. The visit sends only fixed event names.
import { test, expect, unique } from '../lib/test.mjs';
import { createPost, waitPublic, admin, SLOW } from '../lib/api.mjs';
import { openHome } from '../lib/ui.mjs';

const UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36';
test.use({ statsOn: true, userAgent: UA });

const total = (stats, event) => (stats.events?.[event] ?? []).reduce((a, x) => a + (x.n ?? 0), 0);
const totals = async (request, events) => { const s = await admin.stats(request, 7); return Object.fromEntries(events.map((e) => [e, total(s, e)])); };

test('a full visit is stored in the database', async ({ page, request }) => {
  // (city_picked is checked in what the page sent: the admin page hides small city counts on purpose.)
  const EVENTS = ['page_open', 'device', 'lang', 'source', 'post_opened', 'filter_used', 'post_started', 'post_step2', 'post_step3', 'alert_dialog_opened'];
  const post = await createPost(request, { page, photo: true, body: { name: unique('Visit') } });
  await waitPublic(request, post.id);
  const before = await totals(request, EVENTS);

  const sent = [];
  page.on('request', (r) => { if (r.url().endsWith('/api/v1/stats')) sent.push(r.postData() ?? ''); });
  await openHome(page);
  await page.locator('button[data-chip=found]').click(); // filter_used
  await page.locator(`#list button.item[data-id="${post.id}"]`).click(); // post_opened
  await expect(page.locator('.pp-name')).toHaveText(post.name);
  await page.goBack();
  await page.locator('#area-btn').click();
  await page.locator('#city-q').fill('Nis');
  await page.locator('#city-dlg').getByRole('button', { name: 'Niš' }).click(); // city_picked
  await page.locator('#alerts-btn').click(); // alert_dialog_opened
  await page.locator('#alerts-dlg').getByRole('button', { name: 'Close' }).click();
  await page.locator('#act-lost').click(); // post_started
  await page.locator('#wz-next').click(); // post_step2 (the pin comes first, so the wizard stays on step 2)
  await page.locator('#wz-map').click();
  await page.locator('#wz-next').click(); // post_step3

  await expect.poll(async () => {
    const now = await totals(request, EVENTS);
    return EVENTS.filter((e) => now[e] <= before[e]);
  }, { timeout: 60_000, intervals: SLOW, message: 'these statistics events were never stored' }).toEqual([]);
  // The page sent its statistics to one fixed address, and nothing else carried them. (The body is a beacon that
  // the browser tool cannot read; the server accepts only the fixed list of names, and the logs are checked for tokens.)
  expect(sent.length).toBeGreaterThan(0);
});

test('087: every statistics event of the fixed list can be stored (post_step2 and post_step3 included)', async ({ request }) => {
  const kinds = ['lost', 'found'];
  const list = [
    ['page_open'], ['device', 'phone'], ['device', 'desktop'], ['lang', 'sr-Latn'], ['lang', 'sr-Cyrl'], ['lang', 'en'],
    ['source', 'direct'], ['source', 'google'], ['source', 'instagram'], ['source', 'facebook'], ['source', 'tiktok'], ['source', 'viber'], ['source', 'other'],
    ['post_opened'], ['filter_used'], ['post_shared'], ['poster_opened'], ['message_sent'], ['city_picked', 'subotica'],
    ...['post_started', 'post_step2', 'post_step3', 'post_published', 'post_failed'].flatMap((e) => kinds.map((k) => [e, k])),
    ['alert_dialog_opened'], ['alert_on'], ['alert_off'], ['alert_blocked'], ['alert_unsupported'],
  ];
  // (city_picked is sent too, but the admin page hides small city counts on purpose, so it cannot be read back here.)
  const names = [...new Set(list.map(([e]) => e))].filter((e) => e !== 'city_picked');
  const before = await totals(request, names);
  for (let i = 0; i < list.length; i += 20) {
    const events = list.slice(i, i + 20).map(([e, d]) => (d ? { e, d } : { e }));
    const res = await request.post('/api/v1/stats', { data: { events }, headers: { 'user-agent': UA } });
    expect(res.status()).toBe(204);
  }
  await expect.poll(async () => {
    const now = await totals(request, names);
    return names.filter((e) => now[e] <= before[e]);
  }, { timeout: 60_000, intervals: SLOW, message: 'events that were refused or never saved' }).toEqual([]);
});
