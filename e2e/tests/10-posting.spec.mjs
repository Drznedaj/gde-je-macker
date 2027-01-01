// Flows: lost and found posts through the whole wizard, and what is stored.
import fs from 'node:fs';
import path from 'node:path';
import { test, expect, env, unique, allow } from '../lib/test.mjs';
import { waitPublic, uploadPhoto, createPost, catJpeg } from '../lib/api.mjs';
import { openHome, publishViaWizard, finishPublish } from '../lib/ui.mjs';

test('lost post with photo, name, description and contact: published, approved, on the list, post page and share page', async ({ page, request }) => {
  const name = unique('Lost');
  const contact = `064 ${Math.floor(1000000 + Math.random() * 8999999)}`;
  // Known behaviour (listed in the report of story 092): until the check approves it, the new post is on the list
  // but its picture answers 404, which the browser logs.
  allow(page, /status of 404/);
  await openHome(page);
  const post = await publishViaWizard(page, { kind: 'lost', species: 'cat', photo: true, name, description: 'Black cat, white paws', contact });
  // Public link first, private link marked as private (story 088).
  expect(post.publicLink).toBe(`${env.base}/p/${post.id}`);
  expect(post.manageLink).toContain('#manage=');
  await finishPublish(page);

  const pub = await waitPublic(request, post.id); // the fake AI approved it
  expect(pub.name).toBe(name);
  expect(pub.contact).toBe(contact);
  expect(pub.photos).toHaveLength(1);
  expect(JSON.stringify(pub)).not.toContain(post.token);

  await openHome(page);
  const item = page.locator('#list button.item', { hasText: name });
  await expect(item).toBeVisible();
  await item.click();
  await expect(page.locator('.post-page .pp-name')).toHaveText(name);
  await page.locator('.pp-contact-btn').click();
  await expect(page.locator('#pp-contact')).toHaveText(contact);

  // The server-rendered share page works for a visitor without JavaScript.
  const share = await request.get(`/p/${post.id}`);
  expect(share.status()).toBe(200);
  expect(share.headers()['x-robots-tag']).toContain('noindex');
  expect(await share.text()).toContain(name);
});

test('found post without photo, name, description or contact', async ({ page, request }) => {
  await openHome(page);
  const post = await publishViaWizard(page, { kind: 'found', species: 'dog' });
  await finishPublish(page);
  const pub = await waitPublic(request, post.id);
  expect(pub.kind).toBe('found');
  expect(pub.species).toBe('dog');
  expect(pub.photos ?? []).toHaveLength(0);
  expect(pub.name ?? '').toBe('');
  expect(pub.contact ?? '').toBe('');
  // Found posts are off the list until the "found" filter is switched on.
  await openHome(page);
  await page.locator('button[data-chip=found]').click();
  await expect(page.locator(`#list button.item[data-id="${post.id}"]`)).toBeVisible();
});

test('step 2 asks for the place: the wizard does not go on without a pin', async ({ page }) => {
  await openHome(page);
  await page.locator('#act-lost').click();
  await page.locator('#wz-next').click();
  await page.locator('#wz-next').click();
  await expect(page.locator('#e-pin')).not.toHaveText('');
  await expect(page.locator('#wz-2')).toBeVisible();
});

test('the photo location is gone from the stored file (EXIF is stripped)', async ({ request }) => {
  const marker = `GPSMARK${Math.random().toString(36).slice(2, 10)}`;
  const jpeg = catJpeg();
  // An APP1/Exif segment right after the JPEG start, carrying a recognisable "GPS" text.
  const payload = Buffer.concat([Buffer.from('Exif\0\0'), Buffer.from(`II*\0\x08\0\0\0 GPSLatitude 44.81 GPSLongitude 20.46 ${marker}`)]);
  const seg = Buffer.concat([Buffer.from([0xff, 0xe1, (payload.length + 2) >> 8, (payload.length + 2) & 0xff]), payload]);
  const dirty = Buffer.concat([jpeg.subarray(0, 2), seg, jpeg.subarray(2)]);
  expect(dirty.includes(marker)).toBe(true);

  const photo = await uploadPhoto(request, dirty);
  const post = await createPost(request, { body: { photo_ids: [photo.id] } });
  const pub = await waitPublic(request, post.id); // a photo is served once its post is public
  const media = await request.get(pub.photos[0].url);
  expect(media.status()).toBe(200);
  expect((await media.body()).includes(marker)).toBe(false);
  expect((await media.body()).includes('Exif')).toBe(false);

  // And in the folder where the server keeps the file.
  const files = [];
  const walk = (d) => { for (const e of fs.readdirSync(d, { withFileTypes: true })) (e.isDirectory() ? walk(path.join(d, e.name)) : files.push(path.join(d, e.name))); };
  walk(env.photoDir);
  expect(files.length).toBeGreaterThan(0);
  for (const f of files) expect(fs.readFileSync(f).includes(marker), `${f} still has the photo location`).toBe(false);
});
