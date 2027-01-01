// Story 098: the ONE owner of the browser history (see docs/adr/0015-one-history-owner.md).
// Every window or step ("layer") that the visitor opens with a tap gets one history entry, and every way of closing it
// (Back, X, "Zatvori", Escape, a finished action) goes through here, so no dead entry is left behind.
// Nothing private is stored: an entry's state holds only this load's random id and two small counters.
// router.js, sheet.js and the windows never listen to `popstate` themselves; they register a layer and get callbacks.
//
// A layer: { kind: 'window' | 'route', entry, onPop({direct}), onForward(), url }.
//  - onPop runs when Back (or a close of a lower layer) removes the layer. Returning `false` vetoes a Back (the
//    "published" screen asks for a second Back); the helper then goes forward again and the layer stays.
//  - onForward runs when Forward wants the layer back; it re-opens it WITHOUT pushing. Returning `false` refuses (a step
//    whose fields are wrong): the helper goes back again. A layer without onForward is never re-opened.
//  - entry:false is a layer for something opened without a tap (a link, `?new=lost`): it adds no entry, so the first Back
//    still leads to where the person came from (story 091).
// A traversal (back/forward/go) is asynchronous, so while one is in flight every open/close waits in a queue.

const noop = () => {};
const inert = { state: null, pushState: noop, replaceState: noop, back: noop, go: noop };

export function createHistory(env = {}) {
  const history = env.history ?? inert;
  const listen = env.addEventListener ?? noop;
  const later = env.setTimeout ?? setTimeout;
  const unlater = env.clearTimeout ?? clearTimeout;
  const SESSION = env.session ?? Math.random().toString(36).slice(2);
  const stack = [];
  const settled = [];
  let forward = [];
  let queue = [];
  let busy = false;
  let timer = null;
  let nextId = 1;
  let started = false;

  const entries = () => stack.reduce((n, l) => n + (l.entry ? 1 : 0), 0);
  const mine = () => {
    const s = history.state;
    return s && s.gjm === SESSION && Number.isInteger(s.d) ? s : null;
  };
  // trailing run of window entries (a route entry has its own address, so it is not counted): used after a reload
  const windowRun = () => {
    let n = 0;
    for (let i = stack.length - 1; i >= 0; i--) {
      if (!stack[i].entry) continue;
      if (stack[i].kind !== 'window') break;
      n++;
    }
    return n;
  };

  function flush() {
    while (!busy && queue.length) queue.shift()();
  }
  const run = (fn) => { if (busy) queue.push(fn); else fn(); };
  function travel(n) {
    if (!n) return;
    busy = true;
    if (timer) unlater(timer);
    timer = later(() => { timer = null; busy = false; flush(); }, 600); // no popstate came (nothing to go to): do not stay stuck
    if (n === -1) history.back(); else history.go(n);
  }

  function attach(layer) {
    stack.push(layer);
    layer.open = true;
    layer.depth = entries();
    if (!layer.entry) { layer.onOpen?.(); return; }
    forward = []; // a new entry throws the browser's forward entries away
    const state = { gjm: SESSION, d: layer.depth, w: windowRun() };
    if (layer.url === undefined) history.pushState(state, ''); else history.pushState(state, '', layer.url);
    layer.onOpen?.();
  }

  function detach(layer) {
    const i = stack.indexOf(layer);
    if (i < 0) return;
    const removed = stack.splice(i);
    const n = removed.reduce((k, l) => k + (l.entry ? 1 : 0), 0);
    const topEntry = [...removed].reverse().find((l) => l.entry);
    for (let k = removed.length - 1; k >= 0; k--) {
      const l = removed[k];
      l.open = false;
      l.dead = true; // closed by a tap, not by Back: Forward must not bring it back
      if (k > 0) l.onPop?.({ direct: true });
    }
    const s = mine();
    if (n > 0 && topEntry && s && s.d === topEntry.depth) travel(-n);
  }

  function popTo(d) {
    while (stack.length && stack[stack.length - 1].depth > d) {
      const l = stack.pop();
      l.open = false;
      if (l.onPop?.({ direct: false }) === false) { // vetoed: stay on this layer
        stack.push(l);
        l.open = true;
        travel(l.depth - d);
        return;
      }
      if (l.entry && !l.dead && l.onForward) forward.push(l);
    }
  }

  function forwardTo(d) {
    let cur = entries();
    while (cur < d) {
      const i = forward.findIndex((l) => l.depth === cur + 1);
      if (i < 0) break; // an entry we cannot bring back (closed by a tap, published, another load): go back
      const [l] = forward.splice(i, 1);
      stack.push(l);
      l.open = true;
      if (l.onForward() === false) {
        stack.pop();
        l.open = false;
        forward.push(l);
        break;
      }
      cur = entries();
    }
    if (cur < d) travel(cur - d);
  }

  function onPopState() {
    busy = false;
    if (timer) { unlater(timer); timer = null; }
    const s = mine();
    const d = s ? s.d : 0;
    const cur = entries();
    if (d < cur) popTo(d); else if (d > cur) forwardTo(d);
    for (const fn of settled) fn();
    flush();
  }

  return {
    SESSION,
    /** Starts listening (once). After a reload the entry can still carry the window marks of the old load: step below them. */
    init() {
      if (started) return;
      started = true;
      listen('popstate', onPopState);
      const s = history.state;
      if (s && s.gjm && s.gjm !== SESSION && Number.isInteger(s.w) && s.w > 0) travel(-s.w);
    },
    open(opts = {}) {
      const layer = {
        id: nextId++, kind: opts.kind ?? 'window', entry: opts.entry !== false, url: opts.url,
        onPop: opts.onPop, onForward: opts.onForward, onOpen: opts.onOpen, open: false, dead: false, depth: 0,
      };
      run(() => attach(layer));
      return layer;
    },
    /** Closes a layer (and the ones above it). One history step per entry; a layer that is already gone is ignored. */
    close(layer) { if (layer) run(() => detach(layer)); },
    /** The top-most layer of a kind (or any kind), or null. */
    find(kind) {
      for (let i = stack.length - 1; i >= 0; i--) if (!kind || stack[i].kind === kind) return stack[i];
      return null;
    },
    isTop(layer) { return stack[stack.length - 1] === layer; },
    /** Called after every popstate has been handled (the router re-reads the address here). */
    onSettled(fn) { settled.push(fn); },
    get depth() { return entries(); },
    get size() { return stack.length; },
  };
}

export const appHistory = typeof window === 'undefined' ? createHistory() : createHistory({
  history: window.history,
  addEventListener: (type, fn) => window.addEventListener(type, fn),
});
appHistory.init();

/**
 * Ties a <dialog> to a layer: the layer opens now (one entry unless `entry` is false), Back closes the dialog, and any other
 * way of closing it (X, Escape, a finished action) closes the layer, which takes the entry with it.
 * `reopen` shows the dialog again on Forward (no push); it may return false to refuse.
 */
export function trackDialog(dlg, { reopen, entry = true, h = appHistory } = {}) {
  let layer = null;
  // A close event is delivered late. When Forward has already re-opened the dialog, a late event from the earlier close must not use
  // up the listener that is waiting for the next real close, so it is put back.
  const onClose = () => { if (!dlg.open) h.close(layer); else watch(); };
  const watch = () => dlg.addEventListener('close', onClose, { once: true });
  watch();
  layer = h.open({
    kind: 'window', entry, onPop: () => dlg.close(),
    onForward: reopen ? () => { if (reopen() === false) return false; watch(); return true; } : undefined,
  });
  dlg._layer = layer;
  return layer;
}

/** Closes a dialog and its layer in one go (for code that opens something else right after). */
export function closeDialog(dlg, h = appHistory) {
  const layer = dlg._layer;
  dlg.close();
  if (layer) h.close(layer);
}
