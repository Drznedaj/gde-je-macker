// The stack is up and the real site answers with the real headers.
import { test, expect, env, unique } from '../lib/test.mjs';
import { createPost, waitPublic } from '../lib/api.mjs';

test('the home page loads with the live CSP, and an approved post is listed', async ({ page, request }) => {
  const res = await page.goto('/');
  const csp = res.headers()['content-security-policy'];
  expect(csp).toContain("script-src 'self'");
  expect(csp).toContain('upgrade-insecure-requests');
  const name = unique('Smoke');
  const post = await createPost(request, { page, photo: true, body: { name } });
  await waitPublic(request, post.id);
  await page.reload();
  await expect(page.locator('#list button.item', { hasText: name })).toBeVisible();
  expect(env.base).toMatch(/^https:\/\/localhost:\d+$/);
});
