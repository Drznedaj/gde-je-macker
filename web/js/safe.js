// Small pure helpers behind the privacy fixes (story 060). No DOM, no imports, so node:test can load them.

/** Mock flags only work on local hosts; on any other host they are ignored. */
export function isMockHost(hostname) {
  const h = String(hostname ?? '').toLowerCase();
  return h === 'localhost' || h === '127.0.0.1' || h.endsWith('.localhost') || h.endsWith('.test');
}

/** `?mock=1` honoured only on a mock host. */
export const mockEnabled = (search, hostname) => isMockHost(hostname) && new URLSearchParams(search).get('mock') === '1';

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
