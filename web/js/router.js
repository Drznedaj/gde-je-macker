// Tiny hash router: only `#/p/{id}` is a page. Other fragments (#manage=...) are left to their owners.
// Route values: { id } for a post page, null when the hash is empty (list/map), undefined for "not ours".
const POST = /^#\/p\/([^/?#]+)$/;

export const postHref = (id) => `#/p/${encodeURIComponent(id)}`;

export function parseRoute(hash) {
  const m = POST.exec(hash);
  if (m) {
    try { return { id: decodeURIComponent(m[1]) }; } catch { return undefined; }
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
  if (r !== undefined) handler(r);
}

export function initRouter(onRoute) {
  handler = onRoute;
  window.addEventListener('hashchange', fire);
  window.addEventListener('popstate', fire);
  fire();
}

/** Opens a post page as a new history entry (so the system back button returns to the list). */
export function openPostRoute(id) {
  history.pushState({ app: SESSION }, '', postHref(id));
  fire();
}

/** Back to the list: one history step if we pushed the entry ourselves, else clear the fragment (deep link). */
export function closeRoute() {
  if (history.state?.app === SESSION) { history.back(); return; }
  history.replaceState(null, '', location.pathname + location.search);
  fire();
}

/** Absolute, shareable URL of a post. Built from the id only: never the query string, never a manage fragment. */
export const shareUrl = (id) => `${location.origin}${location.pathname}${postHref(id)}`;
