// Direct calls to the site's API, for setting up a test's own data and for checks the page cannot show.
// Everything goes through Caddy (the real front door), the same as the browser.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { env, noteToken, expect } from './test.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
export const PHOTOS = path.resolve(HERE, '..', '..', 'web', 'fixtures', 'photos');
export const catJpeg = () => fs.readFileSync(path.join(PHOTOS, 'cat-01.jpg'));
export const dogJpeg = () => fs.readFileSync(path.join(PHOTOS, 'dog-08.jpg'));

/** A point near the middle of Belgrade, so the list (which opens on Belgrade) shows it. Each call differs a little. */
export const nearBelgrade = () => ({ lat: +(44.8 + Math.random() * 0.03).toFixed(5), lon: +(20.47 + Math.random() * 0.03).toFixed(5) });

const adminHeaders = (extra = {}) => ({
  authorization: `Basic ${Buffer.from(`${env.adminUser}:${env.adminPass}`).toString('base64')}`,
  'x-admin-token': env.adminToken,
  ...extra,
});

export async function uploadPhoto(request, buf = catJpeg(), name = 'photo.jpg') {
  const res = await request.post('/api/v1/photos', { multipart: { file: { name, mimeType: 'image/jpeg', buffer: buf } } });
  expect(res.status(), 'photo upload').toBe(201);
  return res.json();
}

/**
 * Creates a post through the API (as the web form does). Returns the created post, with `manage_token`.
 * `photo: true` uploads a picture first; `body` overrides any field.
 */
export async function createPost(request, { page, photo = false, body = {} } = {}) {
  const photo_ids = photo ? [(await uploadPhoto(request)).id] : undefined;
  const res = await request.post('/api/v1/posts', {
    data: {
      kind: 'lost', species: 'cat', sex: 'unknown', neutered: 'unknown', goes_outside: 'unknown', chipped: 'unknown',
      last_seen_point: nearBelgrade(), last_seen_at: new Date(Date.now() - 3600e3).toISOString(),
      ...(photo_ids ? { photo_ids } : {}), ...body,
    },
  });
  expect(res.status(), `create post: ${await res.text()}`).toBe(201);
  const post = await res.json();
  if (page) noteToken(page, post.manage_token);
  else noteToken({}, post.manage_token);
  return post;
}

/** Public view of a post: the post, or null when it is not public (404). */
export async function publicPost(request, id) {
  const res = await request.get(`/api/v1/posts/${id}`);
  return res.status() === 200 ? res.json() : null;
}

/** Waits until the post is public (the fake AI approved it) and returns it. */
export async function waitPublic(request, id, timeout = 30_000) {
  let post = null;
  await expect.poll(async () => (post = await publicPost(request, id)) !== null, { timeout, message: `post ${id} never became public` }).toBe(true);
  // A new post is listed at once, but its pictures are served only after the check approved it.
  if (post.photos?.length) {
    await expect.poll(async () => (await request.get(post.photos[0].url)).status(), { timeout, message: `the photo of ${id} was never served` }).toBe(200);
  }
  return post;
}

/** The admin API with both locks: Caddy's password and the admin token. */
// The admin API is rate limited and all tests share one address: when the server says 429, wait as long as it asks, then ask again.
async function adminCall(request, method, url, options = {}) {
  for (let i = 0; i < 10; i++) {
    const res = await request.fetch(url, { method, ...options, headers: adminHeaders(options.headers) });
    if (res.status() === 429) { await new Promise((r) => setTimeout(r, Math.min(Number(res.headers()['retry-after']) || 2, 10) * 1000)); continue; }
    return res;
  }
  throw new Error(`${url} stayed rate limited`);
}

export const admin = {
  async queue(request) {
    const res = await adminCall(request, 'GET', '/api/v1/admin/queue');
    expect(res.status(), 'admin queue').toBe(200);
    return res.json();
  },
  /** Any post by id (any status, any moderation state), with its `version`. */
  async post(request, id) {
    const res = await adminCall(request, 'GET', `/api/v1/admin/posts/${id}`);
    expect(res.status(), 'admin post lookup').toBe(200);
    return res.json();
  },
  /** Hide (reject) or restore (approve); a post decision sends the version it just read. Returns the post as it is now. */
  async decide(request, kind, id, verdict) {
    // The AI may answer between reading the version and deciding (409 version_changed): read again, at most a few times.
    let res;
    for (let i = 0; i < 4; i++) {
      const data = { verdict };
      if (kind === 'posts') data.version = (await admin.post(request, id)).version;
      res = await adminCall(request, 'POST', `/api/v1/admin/${kind}/${id}/decision`, { headers: { 'content-type': 'application/json' }, data });
      if (kind !== 'posts' || res.status() !== 409 || (await res.json()).error !== 'version_changed') break;
    }
    expect(res.status(), `admin decision ${verdict}`).toBeLessThan(300);
    return res.json();
  },
  /** Delete a post for good (reads the version first). */
  async remove(request, id) {
    const { version } = await admin.post(request, id);
    const res = await adminCall(request, 'DELETE', `/api/v1/admin/posts/${id}?version=${encodeURIComponent(version)}`);
    expect(res.status(), 'admin delete').toBe(204);
  },
  async stats(request, days = 7) {
    const res = await adminCall(request, 'GET', `/api/v1/admin/stats?days=${days}`);
    expect(res.status(), 'admin stats').toBe(200);
    return res.json();
  },
  headers: adminHeaders,
};

/** Poll intervals for admin reads: slow, because of the rate limit above. */
export const SLOW = [1500, 2000, 3000];

/** What the fake AI was sent so far. */
export async function aiRequests(request) {
  const res = await request.get(`${env.ai}/__requests`);
  return res.json();
}

/** What the fake push service was sent so far. */
export async function pushes(request) {
  const res = await request.get(`${env.push}/__pushes`);
  return res.json();
}
