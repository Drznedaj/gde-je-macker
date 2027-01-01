// Tiny hash router: only `#/p/{id}` is a page. Other fragments (#manage=...) are left to their owners.
// Route values: { id } for a post page, null when the hash is empty (list/map), undefined for "not ours".
// `#/p/{id}/plakat` (story 033) is the printable poster of the same post: { id, poster: true }.
import { appHistory } from './history.js';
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

// Story 098: history.js owns the history (and the only popstate listener). A post or poster page is a 'route' layer there.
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
  appHistory.onSettled(fire); // after every Back/Forward the helper has handled, re-read the address
  fire();
}

const routeLayer = (url) => appHistory.open({ kind: 'route', url, onOpen: fire, onForward: () => true });

/** Opens a post page as a new history entry (so the system back button returns to the list). */
export function openPostRoute(id) {
  routeLayer(postHref(id));
}

/** Opens the poster of a post as a new history entry. */
export function openPosterRoute(id) {
  routeLayer(posterHref(id));
}

/** Poster -> post page: one history step back if we pushed the poster entry ourselves, else replace it (deep link). */
export function closePosterRoute(id) {
  const l = appHistory.find('route');
  if (l?.entry && l.url === posterHref(id)) { appHistory.close(l); return; }
  history.replaceState(history.state, '', postHref(id));
  fire();
}

/** Back to the list: one history step if we pushed the entry ourselves, else clear the fragment (deep link). */
export function closeRoute() {
  const l = appHistory.find('route');
  if (l?.entry) { appHistory.close(l); return; }
  history.replaceState(history.state, '', location.pathname + location.search);
  fire();
}

/** Absolute, shareable URL of a post. Built from the id only: never the query string, never a manage fragment. */
export const shareUrl = (id) => postShareUrl(id, {
  origin: location.origin, pathname: location.pathname, mock: mockEnabled(location.search, location.hostname),
});
