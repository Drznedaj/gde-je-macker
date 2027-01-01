// Flows: the private manage link, opened in a fresh browser (no saved token).
import { test, expect, unique, freshPage, noteToken, allow } from '../lib/test.mjs';
import { createPost, waitPublic, publicPost } from '../lib/api.mjs';
import { openHome, openManageLink, acceptConfirms } from '../lib/ui.mjs';

const manageUrl = (post) => `/#manage=${post.id}.${post.manage_token}`;

async function ownerBrowser(browser, testInfo, post) {
  const f = await freshPage(browser, testInfo);
  noteToken(f.page, post.manage_token);
  acceptConfirms(f.page);
  await openManageLink(f.page, manageUrl(post));
  return f;
}

test('manage link in a fresh browser: private line, edit, renew', async ({ request, browser }, testInfo) => {
  const post = await createPost(request, { photo: true, body: { name: unique('Manage'), description: 'before' } });
  await waitPublic(request, post.id);
  const { page, context, w } = await ownerBrowser(browser, testInfo, post);
  const dlg = page.locator('#manage-dlg');
  await expect(dlg.locator('.private-line')).toContainText('private link'); // story 088: whose link this is
  await expect(dlg.locator('.share-block input')).toHaveValue(new RegExp(`/p/${post.id}$`)); // the public link is at the top
  await dlg.locator('#mg-desc').fill('after the edit');
  await dlg.getByRole('button', { name: 'Save changes' }).click();
  await expect(dlg.getByText('Saved.', { exact: true })).toBeVisible();
  await expect.poll(async () => (await publicPost(request, post.id))?.description).toBe('after the edit');
  const before = (await publicPost(request, post.id)).expires_at;
  await dlg.getByRole('button', { name: 'Renew', exact: true }).click();
  await expect(dlg.getByText('Renewed.', { exact: true })).toBeVisible();
  expect(new Date((await publicPost(request, post.id)).expires_at).getTime()).toBeGreaterThanOrEqual(new Date(before).getTime());
  expect(page.url()).not.toContain(post.manage_token); // the token is taken out of the address bar
  expect(w.problems).toEqual([]);
  await context.close();
});

test('delete from the manage link: the post is gone, and the same link then says so', async ({ request, browser }, testInfo) => {
  const name = unique('Delete');
  const post = await createPost(request, { photo: true, body: { name } });
  await waitPublic(request, post.id);
  const { page, context, w } = await ownerBrowser(browser, testInfo, post);
  await page.locator('#manage-dlg').getByRole('button', { name: 'Delete post' }).click();
  await expect(page.locator('#manage-dlg').getByText('The post has been deleted.')).toBeVisible();
  expect(await publicPost(request, post.id)).toBeNull();
  expect((await request.get(`/p/${post.id}`)).status()).toBe(404);

  // Opening the private link of a deleted post, on a device that never had it: the post is gone, not "try again".
  const again = await freshPage(browser, testInfo);
  noteToken(again.page, post.manage_token);
  allow(again.page, /status of (401|404|410)/);
  await again.page.goto(manageUrl(post));
  await expect(again.page.locator('#manage-dlg')).toContainText('deleted or the link is no longer valid');
  await expect(again.page.locator('#manage-dlg').getByRole('button', { name: 'Back to the map' })).toBeVisible();
  expect(w.problems).toEqual([]);
  await context.close();
  await again.context.close();
});

for (const keep of [false, true]) {
  test(`mark reunited ${keep ? 'and keep the name and photo' : 'without keeping anything'}: the post leaves the list`, async ({ request, browser, page }, testInfo) => {
    const name = unique(keep ? 'Kept' : 'Reunited');
    allow(page, /status of 404/); // the open list may still ask for a picture that "reunited" has just deleted
    const post = await createPost(request, { page, photo: true, body: { name } });
    await waitPublic(request, post.id);
    await openHome(page);
    await expect(page.locator(`#list button.item[data-id="${post.id}"]`)).toBeVisible();

    const { page: owner, context, w } = await ownerBrowser(browser, testInfo, post);
    allow(owner, /status of 404/); // same: the owner's list reloads without the deleted picture
    const dlg = owner.locator('#manage-dlg');
    if (keep) await dlg.locator('#mg-keep').check();
    await dlg.getByRole('button', { name: 'Mark reunited' }).click();
    await expect(dlg.getByText('Marked as reunited. Great news!')).toBeVisible();
    await owner.close();

    // The post is off the map and the list ...
    await expect.poll(async () => (await request.get(`/api/v1/posts?bbox=18.5,42.1,23.1,46.3&limit=200`)).json().then((l) => l.some((p) => p.id === post.id))).toBe(false);
    await openHome(page);
    await expect(page.locator(`#list button.item[data-id="${post.id}"]`)).toHaveCount(0);
    // ... and only the kept ones stay in the "we helped them get found" gallery, with the name.
    const gallery = await (await request.get('/api/v1/reunited?limit=24')).json();
    expect(gallery.some((k) => k.name === name)).toBe(keep);
    expect(w.problems).toEqual([]);
    await context.close();
  });
}
