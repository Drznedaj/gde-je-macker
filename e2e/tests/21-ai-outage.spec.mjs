// Story 104: when the AI account cannot work (no credit: the fake AI answers 402), a new post stays on the map
// and waits, the moderation health address says "attention", and after the AI recovers the post is approved and
// the address says "ok" again. (The test build shortens the 15-minute window and the retry delay to about a second.)
import { test, expect, env, unique } from '../lib/test.mjs';
import { createPost, publicPost, waitPublic, aiRequests } from '../lib/api.mjs';

const health = async (request) => {
  const res = await request.get('/api/v1/health/moderation');
  return { status: res.status(), body: (await res.text()).trim() };
};

const setAI = async (request, status) => {
  const res = await request.post(`${env.ai}/__fail${status ? `?status=${status}` : ''}`);
  expect(res.status()).toBe(200);
};

test('AI account error (402): the post stays visible, health says attention; recovery approves it and health says ok', async ({ page, request }) => {
  await setAI(request, 402);
  try {
    const name = unique('Outage');
    const post = await createPost(request, { page, photo: false, body: { name, description: 'A normal post during an AI outage' } });
    // The listing publishes at once and stays visible while the check cannot run.
    expect(await publicPost(request, post.id)).not.toBeNull();
    await expect.poll(async () => (await health(request)), { timeout: 30_000, message: 'health never said attention' })
      .toEqual({ status: 503, body: 'attention' });
    expect(await publicPost(request, post.id)).not.toBeNull();

    await setAI(request, 0);
    await waitPublic(request, post.id);
    await expect.poll(async () => (await aiRequests(request)).some((r) => r.postData?.name === name), { timeout: 30_000 }).toBe(true);
    await expect.poll(async () => (await health(request)), { timeout: 30_000, message: 'health never said ok again' })
      .toEqual({ status: 200, body: 'ok' });
  } finally {
    await setAI(request, 0);
  }
});
