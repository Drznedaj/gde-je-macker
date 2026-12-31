// Tiny hash router: only `#/p/{id}` is a page. Other fragments (#manage=...) are left to their owners.
// Route values: { id } for a post page, null when the hash is empty (list/map), undefined for "not ours".
// `#/p/{id}/plakat` (story 033) is the printable poster of the same post: { id, poster: true }.
import { postFromSearch } from './inapp.js';
import { postShareUrl } from './sharelink.js';
import { mockEnabled } from './safe.js';
const POST = /^#\/p\/([^/?#]+)(\/plakat)?$/;

export const postHref = (id) => `#/p/${encodeURIComponent(id)}`;
export const posterHref = (id) => `${postHref(id)}/plakat`;

export function parseRoute(hash) {
  const m = POST.exec(hash);
  if (m) {
    try { return m[2] ? { id: decodeURIComponent(m[1]), poster: true } : { id: decodeURIComponent(m[1]) }; } catch { return undefined; }
  }
  return hash === '' || hash === '#' ? null : undefined;
}

// history.state survives a reload, so mark our entries with a per-load id: after a reload "back" must not leave the site.
const SESSION = Math.random().toString(36).slice(2);
let handler = () => {};
let last = '\0';

function fire() {
  if (location.hash === last) return;
  last = location.hash;
  const r = parseRoute(location.hash);
  if (r !== undefined) {
    handler(r);
    window.dispatchEvent(new Event('gjm:route')); // story 091: lets the location flow see "back at the home"
  }
}

export function initRouter(onRoute) {
  handler = onRoute;
  // Story 077: `?p=<id>` (from the Android "open in browser" intent link) becomes #/p/<id>.
  const to = postFromSearch(location.pathname, location.search, location.hash);
  if (to) history.replaceState(null, '', to);
  window.addEventListener('hashchange', fire);
  window.addEventListener('popstate', fire);
  fire();
}

/** Opens a post page as a new history entry (so the system back button returns to the list). */
export function openPostRoute(id) {
  history.pushState({ app: SESSION }, '', postHref(id));
  fire();
}

/** Opens the poster of a post as a new history entry. */
export function openPosterRoute(id) {
  history.pushState({ app: SESSION }, '', posterHref(id));
  fire();
}

/** Poster -> post page: one history step back if we pushed the poster entry ourselves, else replace it (deep link). */
export function closePosterRoute(id) {
  if (history.state?.app === SESSION) { history.back(); return; }
  history.replaceState(null, '', postHref(id));
  fire();
}

/** Back to the list: one history step if we pushed the entry ourselves, else clear the fragment (deep link). */
export function closeRoute() {
  if (history.state?.app === SESSION) { history.back(); return; }
  history.replaceState(null, '', location.pathname + location.search);
  fire();
}

/** Absolute, shareable URL of a post. Built from the id only: never the query string, never a manage fragment. */
export const shareUrl = (id) => postShareUrl(id, {
  origin: location.origin, pathname: location.pathname, mock: mockEnabled(location.search, location.hostname),
});
