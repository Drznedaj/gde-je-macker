// Story 096: a new post is public before its picture is approved (the picture answers 404 for about 5 to 15 s).
// Until then the drawing is shown; for a young post the picture is tried again by itself a few times, then never again.
// One timer per picture url, however many places (list row, pin, post page) show it. Nothing here is stored.

export const RETRY_MS = [5000, 10000, 20000, 40000];
export const FRESH_MS = 10 * 60 * 1000;

/** A post younger than 10 minutes may still wait for its picture. Unknown or future dates count as fresh only if valid. */
export function isFresh(post, now = Date.now()) {
  const at = Date.parse(post?.created_at ?? '');
  if (!Number.isFinite(at)) return false;
  return now - at < FRESH_MS;
}

/** Wait before retry number `attempt` (0-based), or null when the retries are used up. */
export const retryDelay = (attempt) => (attempt >= 0 && attempt < RETRY_MS.length ? RETRY_MS[attempt] : null);

/**
 * env: { now, setTimeout, clearTimeout, probe(url) -> Promise<boolean>, hidden() }
 * watch(url, {post, node, ready}): `node()` returns the element now shown (the drawing); `ready()` is called once
 * when the picture can be loaded. A watcher is dropped when its node left the page, its post is no longer fresh,
 * or the retries ran out. Timers stop while the page is hidden and continue when it is visible again.
 */
export function createRetrier(env) {
  const entries = new Map(); // url -> { attempt, timer, subs:Set, busy, done }

  const live = (s) => s.node()?.isConnected && isFresh(s.post, env.now());
  const prune = (e) => { for (const s of [...e.subs]) if (!live(s)) e.subs.delete(s); return e.subs.size; };
  const drop = (url, e) => { env.clearTimeout(e.timer); e.timer = null; if (entries.get(url) === e) entries.delete(url); };

  function schedule(url, e) {
    if (e.timer || e.busy || e.done || env.hidden()) return;
    const wait = retryDelay(e.attempt);
    if (wait == null) { e.done = true; e.subs.clear(); return; }
    e.timer = env.setTimeout(() => tick(url, e), wait);
  }

  async function tick(url, e) {
    e.timer = null;
    if (!prune(e)) return drop(url, e);
    if (env.hidden()) return; // resumed by onVisible()
    e.busy = true;
    let ok = false;
    try { ok = await env.probe(url); } catch { ok = false; }
    e.busy = false;
    e.attempt += 1;
    if (!prune(e)) return drop(url, e);
    if (ok) {
      const subs = [...e.subs];
      entries.delete(url);
      for (const s of subs) s.ready();
      return;
    }
    schedule(url, e);
  }

  return {
    watch(url, sub) {
      if (!url || !isFresh(sub.post, env.now())) return false;
      let e = entries.get(url);
      if (!e) { e = { attempt: 0, timer: null, subs: new Set(), busy: false, done: false }; entries.set(url, e); }
      if (e.done) return false;
      e.subs.add(sub);
      schedule(url, e);
      return true;
    },
    /** Page hidden: stop every timer (attempt counters stay). */
    onHidden() { for (const e of entries.values()) { env.clearTimeout(e.timer); e.timer = null; } },
    /** Page visible again: one timer per url that still has watchers. */
    onVisible() { for (const [url, e] of [...entries]) { if (!prune(e)) drop(url, e); else schedule(url, e); } },
    size: () => entries.size,
  };
}

const probeImage = (url) => new Promise((resolve) => {
  const i = new Image();
  i.onload = () => resolve(true);
  i.onerror = () => resolve(false);
  i.src = url;
});

let shared;
/** The one retrier of the page (created on first use, browser only). */
export function retrier() {
  if (shared) return shared;
  shared = createRetrier({
    now: () => Date.now(),
    setTimeout: (f, ms) => setTimeout(f, ms),
    clearTimeout: (id) => clearTimeout(id),
    probe: probeImage,
    hidden: () => document.hidden,
  });
  document.addEventListener('visibilitychange', () => (document.hidden ? shared.onHidden() : shared.onVisible()));
  return shared;
}
