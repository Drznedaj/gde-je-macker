// API client for docs/api/openapi.yaml. `?mock=1` (or localStorage mock=1) serves fixtures instead.
import { API_BASE } from './config.js';

const params = new URLSearchParams(location.search);
export const MOCK = params.get('mock') === '1';

let fixtureCache;
async function fixtures() {
  if (!fixtureCache) {
    const res = await fetch(new URL('../fixtures/posts.json', import.meta.url));
    const raw = await res.json();
    const now = Date.now();
    // Fixtures use days_ago so they never go stale.
    fixtureCache = raw.map(({ days_ago, reunited_days_ago, ...p }) => {
      const seen = new Date(now - days_ago * 864e5).toISOString();
      const out = { ...p, last_seen_at: seen, created_at: seen, expires_at: new Date(now + (30 - days_ago) * 864e5).toISOString() };
      if (reunited_days_ago != null) out.reunited_at = new Date(now - reunited_days_ago * 864e5).toISOString();
      return out;
    });
  }
  return fixtureCache;
}

const cmp = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

/** @param {{bbox:number[], kind?:string, species?:string, sinceDays?:number, limit?:number}} q */
export async function listPosts({ bbox, kind, species, sinceDays, limit = 200 }, signal) {
  const since = sinceDays ? new Date(Date.now() - sinceDays * 864e5) : null;
  if (MOCK) {
    const [w, s, e, n] = bbox;
    return (await fixtures())
      .filter((p) => p.status === 'active')
      .filter((p) => p.last_seen_point.lon >= w && p.last_seen_point.lon <= e && p.last_seen_point.lat >= s && p.last_seen_point.lat <= n)
      .filter((p) => !kind || p.kind === kind)
      .filter((p) => !species || p.species === species)
      .filter((p) => !since || new Date(p.created_at) > since)
      // Same order as the API: last_seen_at DESC, created_at DESC, id DESC.
      .sort((a, b) => cmp(b.last_seen_at, a.last_seen_at) || cmp(b.created_at, a.created_at) || cmp(b.id, a.id))
      .slice(0, limit);
  }
  const qs = new URLSearchParams({ bbox: bbox.join(','), limit: String(limit) });
  if (kind) qs.set('kind', kind);
  if (species) qs.set('species', species);
  if (since) qs.set('since', since.toISOString());
  const res = await fetch(`${API_BASE}/posts?${qs}`, { signal });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

/** With a manage token the owner response also carries `keep_after_reunion` (missing = false). */
export async function getPost(id, token) {
  if (MOCK) {
    const p = (await fixtures()).find((x) => x.id === id);
    if (!p) return p;
    const { keep_after_reunion, ...pub } = p;
    return token && mockTokens.get(id) === token ? p : pub;
  }
  const res = await fetch(`${API_BASE}/posts/${encodeURIComponent(id)}`, token ? { headers: { 'X-Manage-Token': token } } : undefined);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

export async function reportPost(id, reason) {
  if (MOCK) return true;
  const res = await fetch(`${API_BASE}/posts/${encodeURIComponent(id)}/report`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ reason }),
  });
  if (res.status !== 202) throw new Error(`HTTP ${res.status}`);
  return true;
}

// ---- Create / manage (token goes in the X-Manage-Token header; never logged) ----
export class ApiError extends Error {
  constructor(status, retryAfter) { super(`HTTP ${status}`); this.status = status; this.retryAfter = retryAfter; }
}

/** Retry-After header (seconds) -> number of seconds, default 5, clamped to 1..60. */
export function parseRetryAfter(value) {
  const n = Number.parseInt(value ?? '', 10);
  return Number.isFinite(n) && n > 0 ? Math.min(n, 60) : 5;
}
let mock503Left = Number(params.get('mock503')) || 0; // mock only: ?mock=1&mock503=2 fails the first 2 uploads with 503, Retry-After 1

const mockPhotos = new Map(); // photo id -> object URL (mock only)
// post id -> token (mock only). Fixed "mock-token" for post 1; 3 = nameless; 13 = reunited 20 days ago; 14 = reunited and kept.
const mockTokens = new Map(['01', '03', '13', '14'].map((n) => [`00000000-0000-4000-8000-0000000000${n}`, 'mock-token']));
const ago = (min) => new Date(Date.now() - min * 6e4).toISOString();
// Mock messages for post 1: open  /?mock=1#manage=00000000-0000-4000-8000-000000000001.mock-token
const mockMessages = new Map([['00000000-0000-4000-8000-000000000001', [
  { id: 'a0000000-0000-4000-8000-000000000001', body: 'Mislim da sam ga videla kod pijace, oko 8 uvece. Zove me na 064 111 2222.', created_at: ago(20), read_at: null },
  { id: 'a0000000-0000-4000-8000-000000000002', body: 'Videli smo psa slicnog opisa u parku.', created_at: ago(300), read_at: null },
  { id: 'a0000000-0000-4000-8000-000000000003', body: 'Hope you find him soon!', created_at: ago(2000), read_at: ago(1500) },
  { id: 'a0000000-0000-4000-8000-000000000004', body: 'Sinoc sam cula lavez iz dvorista iza skole.', created_at: ago(4000), read_at: ago(3900) },
]]]);
const mockPush = new Set();
const mockReported = new Set();
const post = (id) => encodeURIComponent(id);
const jsonReq = (token, body, method = 'POST') => ({
  method,
  headers: { 'Content-Type': 'application/json', ...(token ? { 'X-Manage-Token': token } : {}) },
  body: body === undefined ? undefined : JSON.stringify(body),
});

async function mockManage(id, token) {
  const p = (await fixtures()).find((x) => x.id === id);
  if (!p) throw new ApiError(404);
  if (mockTokens.get(id) !== token) throw new ApiError(401);
  return p;
}

/** @param {Blob} blob already downscaled */
export async function uploadPhoto(blob) {
  if (MOCK) {
    if (mock503Left > 0) { mock503Left--; throw new ApiError(503, 1); }
    const id = crypto.randomUUID();
    const url = URL.createObjectURL(blob);
    mockPhotos.set(id, url);
    return { id, url };
  }
  const fd = new FormData();
  fd.append('file', blob, 'photo.jpg');
  const res = await fetch(`${API_BASE}/photos`, { method: 'POST', body: fd });
  if (res.status !== 201) throw new ApiError(res.status, res.status === 503 ? parseRetryAfter(res.headers.get('Retry-After')) : undefined);
  return res.json();
}

/** Returns the created post including manage_token (shown once). */
export async function createPost(body) {
  if (MOCK) {
    const { photo_ids, ...rest } = body;
    const now = Date.now();
    const p = { ...rest, id: crypto.randomUUID(), radius_m: 1000, status: 'active',
      photos: (photo_ids ?? []).map((id) => ({ id, url: mockPhotos.get(id) ?? '' })),
      created_at: new Date(now).toISOString(), expires_at: new Date(now + 30 * 864e5).toISOString() };
    (await fixtures()).push(p);
    const manage_token = [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join('');
    mockTokens.set(p.id, manage_token);
    return { ...p, manage_token };
  }
  const res = await fetch(`${API_BASE}/posts`, jsonReq(null, body));
  if (res.status !== 201) throw new ApiError(res.status);
  return res.json();
}

/** Only description, contact and photo_ids are editable. */
export async function updatePost(id, token, patch) {
  if (MOCK) {
    const p = await mockManage(id, token);
    const { photo_ids, ...rest } = patch;
    Object.assign(p, rest);
    if (photo_ids) p.photos = photo_ids.map((pid) => p.photos.find((x) => x.id === pid) ?? { id: pid, url: mockPhotos.get(pid) ?? '' });
    return;
  }
  const res = await fetch(`${API_BASE}/posts/${post(id)}`, jsonReq(token, patch, 'PATCH'));
  if (!res.ok) throw new ApiError(res.status);
}

export async function renewPost(id, token) {
  if (MOCK) {
    (await mockManage(id, token)).expires_at = new Date(Date.now() + 30 * 864e5).toISOString();
    return;
  }
  const res = await fetch(`${API_BASE}/posts/${post(id)}/renew`, jsonReq(token));
  if (!res.ok) throw new ApiError(res.status);
}

let mockKept; // mock only: reunited posts kept by the owner ({id, name, photo})
async function keptFixtures() {
  mockKept ??= await (await fetch(new URL('../fixtures/reunited.json', import.meta.url))).json();
  return mockKept;
}

/** `keep`: opt-in to keep name + first photo. 422 = post has no name, 409 = more than 14 days since reunite. */
export async function reunitePost(id, token, keep = false) {
  keep = keep === true;
  if (MOCK) {
    const p = await mockManage(id, token);
    if (keep && !p.name) throw new ApiError(422);
    if (keep && p.status === 'reunited' && p.reunited_at && Date.now() - new Date(p.reunited_at) > 14 * 864e5) throw new ApiError(409);
    if (p.status !== 'reunited') p.reunited_at = new Date().toISOString();
    p.status = 'reunited';
    p.keep_after_reunion = keep;
    if (keep) (await keptFixtures()).unshift({ id: p.id, name: p.name, photo: p.photos?.[0]?.url ?? '' });
    return { status: 'reunited', keep };
  }
  const res = await fetch(`${API_BASE}/posts/${post(id)}/reunite`, jsonReq(token, { keep }));
  if (!res.ok) throw new ApiError(res.status);
  return res.json();
}

/** Kept reunited posts, newest first: [{id, name, photo}]. */
export async function listReunited({ limit = 24, offset = 0 } = {}) {
  if (MOCK) return (await keptFixtures()).filter((k) => !k.moderation || k.moderation === 'approved').slice(offset, offset + limit);
  const res = await fetch(`${API_BASE}/reunited?${new URLSearchParams({ limit: String(limit), offset: String(offset) })}`);
  if (!res.ok) throw new ApiError(res.status);
  return res.json();
}

// ---- Private messages (ADR 0003). Mock triggers: body containing "#422" -> 422, "#429" -> 429, "#404" -> 404. ----
export async function sendMessage(id, body) {
  if (MOCK) {
    if (body.includes('#422')) throw new ApiError(422);
    if (body.includes('#429')) throw new ApiError(429);
    if (body.includes('#404')) throw new ApiError(404);
    const m = { id: crypto.randomUUID(), body, created_at: new Date().toISOString(), read_at: null };
    mockMessages.set(id, [m, ...(mockMessages.get(id) ?? [])]);
    return { id: m.id, created_at: m.created_at };
  }
  const res = await fetch(`${API_BASE}/posts/${post(id)}/messages`, jsonReq(null, { body }));
  if (res.status !== 201) throw new ApiError(res.status);
  return res.json();
}

/** Newest first. `read_at` is the state before this request. */
export async function listMessages(id, token) {
  if (MOCK) {
    await mockManage(id, token);
    const list = (mockMessages.get(id) ?? []).map((m) => ({ ...m }));
    for (const m of mockMessages.get(id) ?? []) m.read_at ??= new Date().toISOString();
    return list;
  }
  const res = await fetch(`${API_BASE}/posts/${post(id)}/messages`, jsonReq(token, undefined, 'GET'));
  if (!res.ok) throw new ApiError(res.status);
  return res.json();
}

export async function deleteMessage(id, mid, token) {
  if (MOCK) {
    await mockManage(id, token);
    const list = mockMessages.get(id) ?? [];
    if (!list.some((m) => m.id === mid)) throw new ApiError(404);
    mockMessages.set(id, list.filter((m) => m.id !== mid));
    return;
  }
  const res = await fetch(`${API_BASE}/posts/${post(id)}/messages/${encodeURIComponent(mid)}`, jsonReq(token, undefined, 'DELETE'));
  if (res.status !== 204) throw new ApiError(res.status);
}

/** Hides the message from the owner and holds it for moderation. Idempotent. */
export async function reportMessage(id, mid, token) {
  if (MOCK) {
    await mockManage(id, token);
    const list = mockMessages.get(id) ?? [];
    if (list.some((m) => m.id === mid)) mockMessages.set(id, list.filter((m) => m.id !== mid));
    else if (!mockReported.has(mid)) throw new ApiError(404);
    mockReported.add(mid);
    return;
  }
  const res = await fetch(`${API_BASE}/posts/${post(id)}/messages/${encodeURIComponent(mid)}/report`, jsonReq(token, undefined, 'POST'));
  if (res.status !== 204) throw new ApiError(res.status);
}

/** @param {{transport:'webpush', endpoint:string, p256dh:string, auth:string}} sub */
export async function setOwnerPush(id, token, sub) {
  if (MOCK) { await mockManage(id, token); mockPush.add(id); return; }
  const res = await fetch(`${API_BASE}/posts/${post(id)}/owner-push`, jsonReq(token, sub, 'PUT'));
  if (res.status !== 204) throw new ApiError(res.status);
}

export async function clearOwnerPush(id, token) {
  if (MOCK) { await mockManage(id, token); mockPush.delete(id); return; }
  const res = await fetch(`${API_BASE}/posts/${post(id)}/owner-push`, jsonReq(token, undefined, 'DELETE'));
  if (res.status !== 204) throw new ApiError(res.status);
}
