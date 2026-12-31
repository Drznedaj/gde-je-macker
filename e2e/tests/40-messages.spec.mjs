// Flows: the private message from "I saw this pet", the owner's inbox, and owner push.
import { test, expect, unique, freshPage, noteToken } from '../lib/test.mjs';
import { createPost, waitPublic } from '../lib/api.mjs';
import { acceptConfirms } from '../lib/ui.mjs';
import { newSubscription, installFakePush, waitForPushes, deliverToServiceWorker, shownNotifications } from '../lib/push.mjs';

async function finderSends(page, post, text) {
  await page.goto(`/#/p/${post.id}`);
  await expect(page.locator('.pp-name')).toHaveText(post.name);
  await page.locator('.pp-saw').click();
  await page.locator('.msg-form textarea').fill(text);
  await page.locator('.msg-form').getByRole('button', { name: 'Send message' }).click();
  await expect(page.locator('.msg-form .msg-status')).toHaveText('Sent. The owner will see it.');
}

test('finder sends a private message; the owner reads it, deletes one and reports one', async ({ page, request, browser }, testInfo) => {
  const post = await createPost(request, { page, photo: true, body: { name: unique('Msg') } });
  await waitPublic(request, post.id);
  const first = `I saw it near the bakery ${unique('m')}`;
  const second = `Maybe the same cat ${unique('m')}`;
  await finderSends(page, post, first);
  await page.locator('.msg-form textarea').fill(second);
  await page.locator('.msg-form').getByRole('button', { name: 'Send message' }).click();
  await expect(page.locator('.msg-form .msg-status')).toHaveText('Sent. The owner will see it.');

  const { page: owner, context, w } = await freshPage(browser, testInfo);
  noteToken(owner, post.manage_token);
  acceptConfirms(owner);
  await owner.goto(`/#manage=${post.id}.${post.manage_token}`);
  const inbox = owner.locator('#manage-dlg .inbox');
  await expect(inbox.getByText(first)).toBeVisible();
  await expect(inbox.getByText(second)).toBeVisible();
  await expect(inbox.locator('li.unread')).toHaveCount(2);
  await inbox.locator('li', { hasText: first }).getByRole('button', { name: /^Delete/ }).click();
  await expect(inbox.getByText('Message deleted.')).toBeVisible();
  await inbox.locator('li', { hasText: second }).getByRole('button', { name: /^Report/ }).click();
  await expect(inbox.getByText('Message reported and hidden.')).toBeVisible();
  await expect(inbox.getByText('No messages yet.')).toBeVisible();
  const list = await request.get(`/api/v1/posts/${post.id}/messages`, { headers: { 'x-manage-token': post.manage_token } });
  expect(await list.json()).toEqual([]);
  expect(w.problems).toEqual([]);
  await context.close();
});

test('a message from a finder reaches the owner as a push the service worker shows @chromium-only', async ({ page, request, browser }, testInfo) => {
  test.skip(testInfo.project.name === 'iphone-webkit', 'no push in WebKit');
  const post = await createPost(request, { page, photo: true, body: { name: unique('Push') } });
  await waitPublic(request, post.id);
  const sub = newSubscription();

  const { page: owner, context, w } = await freshPage(browser, testInfo);
  await installFakePush(context, sub);
  noteToken(owner, post.manage_token);
  await owner.goto(`/#manage=${post.id}.${post.manage_token}`);
  const dlg = owner.locator('#manage-dlg');
  await dlg.getByRole('button', { name: 'Turn on notifications for this post' }).click();
  await expect(dlg.getByText('Notifications turned on.')).toBeVisible();

  const text = `New info ${unique('p')}`;
  await finderSends(page, post, text);
  const [msg] = await waitForPushes(request, sub, 1);
  // The push says only that there is a message, never what it says.
  expect(msg.text).not.toContain(text);
  expect(msg.urgency).toBe('high');
  const cdp = await deliverToServiceWorker(context, owner, msg.text);
  await expect.poll(async () => (await shownNotifications(owner)).length).toBeGreaterThan(0);
  expect((await shownNotifications(owner))[0]).toMatchObject({ tag: 'owner-message', body: 'New message about your post' });
  await cdp.detach();
  expect(w.problems).toEqual([]);
  await context.close();
});
