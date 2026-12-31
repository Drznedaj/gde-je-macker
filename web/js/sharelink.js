// Story 074: pure helpers for the server share pages (/p/{id}). No DOM, no network, no storage.
import { sourceOf } from './stats.js';

const ID = /^[\w-]{1,64}$/;
const LANGS = ['sr-Latn', 'sr-Cyrl', 'en'];

/**
 * Link people share for a post. On a real https origin it is the server page `https://host/p/{id}` (link previews work);
 * in mock mode or on a plain-http dev server there is no share page, so the old `#/p/{id}` link stays.
 * Built from the id only: never the query string, never a manage fragment.
 */
export function postShareUrl(id, { origin, pathname, mock = false }) {
  const key = encodeURIComponent(id);
  if (!mock && /^https:\/\//.test(origin)) return `${origin}/p/${key}`;
  return `${origin}${pathname}#/p/${key}`;
}

/**
 * Story 088: note shown next to the public link while the post is not yet visible to everybody.
 * Reads only the `moderation` value an owner response may carry ('pending' or 'held'); anything else: no note.
 */
export function moderationNoteKey(p) {
  if (p?.moderation === 'pending') return 'share.pending';
  if (p?.moderation === 'held') return 'share.held';
  return null;
}

/** Text handed to the system share sheet or a messenger: title and the public link only, never a token. */
export function shareText(title, url) {
  return `${title} ${url}`;
}

/**
 * Text key for a manage view that could not load. "Deleted or link invalid" only for 404/410 (or a missing token);
 * a network or server error keeps the generic error text. `err` is what getPost threw (null when it returned nothing).
 */
export function manageFailKey(err, hasToken = true) {
  if (!hasToken) return 'manage.gone';
  const s = err?.status;
  if (err == null || s === 404 || s === 410) return 'manage.gone';
  return 'err.submit';
}

/**
 * Story 088 fix 2: text key when a manage link's token was rejected and none was saved. Only an answer from the server
 * (401/404/410) says "deleted or no longer valid"; offline or 5xx keeps a "try again" text.
 */
export function rejectedLinkKey(err) {
  const s = err?.status;
  return s === 401 || s === 404 || s === 410 ? 'manage.gone' : 'manage.link_retry';
}

/** The private-link line is shown when this link brought the token to a device that had none before. */
export const isForeignManageLink = (hadSavedToken, linkResult) => !hadSavedToken && linkResult === 'saved';

/**
 * Where /p/{id} sends the visitor: `/?utm_source=<source>[&lang=<lang>]#/p/{id}`, or null when the path is not a share page.
 * `utm_source` from the link wins; otherwise the source comes from the referrer (the app's own sourceOf), so the
 * app counts the visit exactly once, from this parameter (the referrer of the redirected page is our own host).
 */
export function shareOpenTarget(pathname, search, referrer, hostname) {
  const m = /^\/p\/([^/]+)\/?$/.exec(pathname || '');
  if (!m) return null;
  let id;
  try { id = decodeURIComponent(m[1]); } catch { return null; }
  if (!ID.test(id)) return null;
  const q = new URLSearchParams();
  q.set('utm_source', sourceOf(search, referrer, hostname));
  const lang = new URLSearchParams(search).get('lang');
  if (LANGS.includes(lang)) q.set('lang', lang);
  return `/?${q.toString()}#/p/${encodeURIComponent(id)}`;
}
