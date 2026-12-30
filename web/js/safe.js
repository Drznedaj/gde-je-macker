// Small pure helpers behind the privacy fixes (story 060). No DOM, no imports, so node:test can load them.

/** Mock flags only work on local hosts; on any other host they are ignored. */
export function isMockHost(hostname) {
  const h = String(hostname ?? '').toLowerCase();
  return h === 'localhost' || h === '127.0.0.1' || h.endsWith('.localhost') || h.endsWith('.test');
}

/** `?mock=1` honoured only on a mock host. */
export const mockEnabled = (search, hostname) => isMockHost(hostname) && new URLSearchParams(search).get('mock') === '1';

/** Manage link shown after posting. Only `?mock=1` is kept, and only in mock mode; never any other query. */
export const manageLinkUrl = (origin, pathname, id, token, mock) =>
  `${origin}${pathname}${mock ? '?mock=1' : ''}#manage=${encodeURIComponent(id)}.${encodeURIComponent(token)}`;

/** Mock demo store (localStorage `gjm.mock`, mock mode only): posts created in the demo with token, chip and messages. */
/** Removes one post's manage token from the device store (a localStorage-like object). */
export function removeSavedToken(storage, key, id) {
  let o;
  try { o = JSON.parse(storage.getItem(key)) ?? {}; } catch { o = {}; }
  delete o[id];
  storage.setItem(key, JSON.stringify(o));
}

export const MOCK_STORE_KEY = 'gjm.mock';

/** Object URLs do not survive a reload, so photos keep their id but lose a blob: url. */
const stripBlob = (p) => ({ ...p, photos: (p.photos ?? []).map((x) => ({ ...x, url: String(x.url ?? '').startsWith('blob:') ? '' : x.url ?? '' })) });

/** @param {{posts:object[], tokens:Map, chips:Map, messages:Map}} s `posts` are only the demo-created posts. */
export function packMockStore({ posts, tokens, chips, messages }) {
  const ids = posts.map((p) => p.id);
  const pick = (m) => Object.fromEntries(ids.filter((id) => m.has(id)).map((id) => [id, m.get(id)]));
  return JSON.stringify({ v: 1, posts: posts.map(stripBlob), tokens: pick(tokens), chips: pick(chips), messages: pick(messages) });
}

/** Tolerates missing or broken data: returns an empty store. */
export function unpackMockStore(raw) {
  const empty = { posts: [], tokens: {}, chips: {}, messages: {} };
  try {
    const o = JSON.parse(raw);
    if (!o || o.v !== 1 || !Array.isArray(o.posts)) return empty;
    return { posts: o.posts.filter((p) => p && typeof p.id === 'string'), tokens: o.tokens ?? {}, chips: o.chips ?? {}, messages: o.messages ?? {} };
  } catch { return empty; }
}

/** Round bbox edges outward to 0.01 degree (about 1 km): west/south down, east/north up. */
export function roundBbox([w, s, e, n]) {
  const down = (x) => +(Math.floor(x * 100 + 1e-7) / 100).toFixed(2);
  const up = (x) => +(Math.ceil(x * 100 - 1e-7) / 100).toFixed(2);
  return [down(w), down(s), up(e), up(n)];
}

/**
 * Decide what to do with a token from a `#manage=id.token` link. The new token is only saved after the
 * server accepts it. `check(id, token)` resolves true when the token works. Returns 'saved' (new token works
 * and was saved), 'kept' (new token failed, a saved token stays), or 'rejected' (new token failed, nothing saved).
 */
export async function acceptLinkToken(id, token, { getSaved, check, save }) {
  let ok = false;
  try { ok = await check(id, token); } catch { ok = false; }
  if (ok) { save(id, token); return 'saved'; }
  return getSaved(id) ? 'kept' : 'rejected';
}

/** Admin photo URL -> path below /api/v1/admin, or null when the URL is not an admin API path. */
export function adminPhotoPath(url) {
  const base = '/api/v1/admin';
  if (typeof url !== 'string' || /%2f/i.test(url)) return null;
  let decoded;
  try { decoded = decodeURIComponent(url); } catch { return null; }
  for (const s of [url, decoded]) {
    if (!s.startsWith(`${base}/`) || s.includes('..') || s.includes('\\') || s.includes('//')) return null;
  }
  return url.slice(base.length);
}
