// Story 098: one owner of the browser history. No browser: a fake session history and fake dialogs.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHistory, trackDialog, closeDialog } from '../js/history.js';

const tick = () => new Promise((r) => setTimeout(r, 0));

/** A session history that behaves like the browser's: pushState cuts the forward entries, go() is asynchronous. */
function world(session = 's1', first = { state: null, url: '/' }) {
  const entries = [first];
  let idx = 0;
  const listeners = [];
  const history = {
    get state() { return entries[idx].state; },
    get length() { return entries.length; },
    pushState(state, _t, url) { entries.splice(idx + 1); entries.push({ state, url: url ?? entries[idx].url }); idx++; },
    replaceState(state, _t, url) { entries[idx] = { state, url: url ?? entries[idx].url }; },
    back() { this.go(-1); },
    go(n) {
      const to = idx + n;
      if (to < 0 || to >= entries.length) return; // nothing to go to: no event
      setTimeout(() => { idx = to; listeners.forEach((f) => f()); }, 0);
    },
  };
  const h = createHistory({
    history, session, addEventListener: (_t, f) => listeners.push(f), setTimeout: () => 0, clearTimeout: () => {},
  });
  h.init();
  return { h, entries, history, get idx() { return idx; }, userBack: async () => { history.go(-1); await tick(); }, userForward: async () => { history.go(1); await tick(); } };
}

const win = (log, name, extra = {}) => ({
  onPop: (o) => { log.push(`pop:${name}${o?.direct ? ':direct' : ''}`); return extra.veto?.(); },
  onForward: () => { log.push(`fwd:${name}`); return extra.refuse?.() === true ? false : true; },
});

test('a tap adds one entry; Back closes it; Forward opens it again', async () => {
  const w = world();
  const log = [];
  w.h.open(win(log, 'a'));
  assert.equal(w.idx, 1);
  await w.userBack();
  assert.deepEqual(log, ['pop:a']);
  assert.equal(w.h.size, 0);
  await w.userForward();
  assert.deepEqual(log, ['pop:a', 'fwd:a']);
  assert.equal(w.h.size, 1);
  assert.equal(w.idx, 1);
});

test('closing with X takes the entry with it: no dead entry, Back does not reopen, Forward does not reopen', async () => {
  const w = world();
  const log = [];
  const a = w.h.open(win(log, 'a'));
  w.h.close(a);
  await tick();
  assert.equal(w.idx, 0);
  assert.equal(w.h.size, 0);
  await w.userForward();
  await tick(); // the helper steps back off the dead entry
  assert.equal(w.idx, 0, 'a layer closed by a tap is not brought back');
  assert.deepEqual(log, []);
  w.h.close(a); // closing twice is harmless
  await tick();
  assert.equal(w.idx, 0);
});

test('nested: list pulled up, post, share: three Backs in order, then nothing of ours is left', async () => {
  const w = world();
  const log = [];
  w.h.open(win(log, 'sheet'));
  w.h.open({ kind: 'route', url: '#/p/x', onForward: () => true });
  w.h.open(win(log, 'share'));
  assert.equal(w.idx, 3);
  await w.userBack();
  await w.userBack();
  assert.equal(w.h.size, 1);
  await w.userBack();
  assert.equal(w.h.size, 0);
  assert.equal(w.idx, 0);
  assert.deepEqual(log, ['pop:share', 'pop:sheet']);
});

test('closing a lower layer closes the ones above it in one step', async () => {
  const w = world();
  const log = [];
  const a = w.h.open(win(log, 'a'));
  w.h.open(win(log, 'b'));
  w.h.close(a);
  await tick();
  assert.equal(w.idx, 0);
  assert.equal(w.h.size, 0);
  assert.deepEqual(log, ['pop:b:direct']);
});

test('a close followed at once by an open waits for the traversal (no entry lands on the wrong place)', async () => {
  const w = world();
  const a = w.h.open(win([], 'a'));
  w.h.close(a);
  const b = w.h.open({ kind: 'route', url: '#/p/y' });
  assert.equal(w.idx, 1, 'the push is held back until Back has finished');
  await tick();
  assert.equal(w.idx, 1);
  assert.equal(w.h.find('route'), b);
  assert.equal(w.entries[1].url, '#/p/y');
  assert.equal(w.h.size, 1);
});

test('a veto keeps the layer and stays on its entry (the published screen); the second Back leaves', async () => {
  const w = world();
  const log = [];
  let tries = 0;
  w.h.open(win(log, 'form'));
  w.h.open({ onPop: () => { tries++; return tries === 1 ? false : undefined; } });
  await w.userBack();
  await tick(); // the helper goes forward again
  assert.equal(w.idx, 2, 'first Back: still on the screen');
  assert.equal(w.h.size, 2);
  await w.userBack();
  assert.equal(w.h.size, 1);
  assert.equal(w.idx, 1);
});

test('Forward can be refused (a step with wrong fields) and the helper steps back again', async () => {
  const w = world();
  let refuse = false;
  w.h.open(win([], 'form'));
  w.h.open(win([], 'step2', { refuse: () => refuse }));
  await w.userBack();
  assert.equal(w.idx, 1);
  refuse = true;
  await w.userForward();
  await tick();
  assert.equal(w.idx, 1, 'refused: back on step 1');
  assert.equal(w.h.size, 1);
  refuse = false;
  await w.userForward();
  assert.equal(w.idx, 2);
  assert.equal(w.h.size, 2);
});

test('a layer without an entry (opened by a link) adds nothing and its close does not touch the history', async () => {
  const w = world();
  const log = [];
  const a = w.h.open({ ...win(log, 'a'), entry: false });
  assert.equal(w.idx, 0);
  assert.equal(w.h.depth, 0);
  const b = w.h.open(win(log, 'b')); // a step inside it does get an entry
  assert.equal(w.idx, 1);
  await w.userBack();
  assert.deepEqual(log, ['pop:b']);
  assert.equal(w.h.size, 1, 'the linked window is still open after Back from its step');
  w.h.close(a);
  await tick();
  assert.equal(w.idx, 0);
  assert.equal(w.h.size, 0);
  assert.ok(b);
});

test('a finished action that closes a window with steps takes all its entries in one traversal', async () => {
  const w = world();
  const form = w.h.open(win([], 'form'));
  w.h.open(win([], 'step2'));
  w.h.open(win([], 'step3'));
  assert.equal(w.idx, 3);
  w.h.close(form);
  await tick();
  assert.equal(w.idx, 0);
  assert.equal(w.h.size, 0);
});

test('after a reload the entry carries window marks of the old load: the helper steps below them', async () => {
  const w = world('old');
  w.h.open(win([], 'a'));
  w.h.open(win([], 'b'));
  assert.equal(w.history.state.w, 2);
  // the page is loaded again on the same session history: same entries, a new session id, no layers
  const went = [];
  const spy = { get state() { return w.history.state; }, go: (n) => went.push(n), back: () => went.push(-1), pushState() {}, replaceState() {} };
  const again = createHistory({ history: spy, session: 'new', addEventListener: () => {}, setTimeout: () => 0, clearTimeout: () => {} });
  again.init();
  assert.deepEqual(went, [-2]);
  assert.equal(again.size, 0);
});

test('a reload on a route entry (no window marks) does not move', () => {
  const w = world('old');
  w.h.open({ kind: 'route', url: '#/p/q', onForward: () => true });
  const went = [];
  const spy = { get state() { return w.history.state; }, go: (n) => went.push(n), back: () => went.push(-1), pushState() {}, replaceState() {} };
  createHistory({ history: spy, session: 'new', addEventListener: () => {}, setTimeout: () => 0, clearTimeout: () => {} }).init();
  assert.deepEqual(went, []);
});

test('nothing private goes into the entry: only this load\'s id and two counters, and the address is untouched', () => {
  const w = world();
  w.h.open(win([], 'alerts'));
  w.h.open(win([], 'pin step'));
  const s = w.history.state;
  assert.deepEqual(Object.keys(s).sort(), ['d', 'gjm', 'w']);
  assert.equal(typeof s.gjm, 'string');
  assert.equal(Number.isInteger(s.d) && Number.isInteger(s.w), true);
  assert.equal(w.entries[2].url, '/');
});

test('a route layer keeps its address in the entry and Forward brings it back; onSettled runs after each popstate', async () => {
  const w = world();
  let settled = 0;
  w.h.onSettled(() => { settled++; });
  w.h.open({ kind: 'route', url: '#/p/abc', onForward: () => true });
  assert.equal(w.entries[1].url, '#/p/abc');
  await w.userBack();
  assert.equal(settled, 1);
  await w.userForward();
  assert.equal(settled, 2);
  assert.equal(w.h.find('route').url, '#/p/abc');
  assert.equal(w.history.state.w, 0, 'a route is not a window mark');
});

test('a new open throws the forward entries away', async () => {
  const w = world();
  const log = [];
  w.h.open(win(log, 'a'));
  await w.userBack();
  w.h.open(win(log, 'b'));
  await w.userBack();
  await w.userForward();
  assert.deepEqual(log, ['pop:a', 'pop:b', 'fwd:b']);
});

// ---- dialogs ----
function fakeDialog() {
  const fns = [];
  const d = {
    open: false, _layer: null,
    addEventListener(t, f) { if (!fns.includes(f)) fns.push(f); },
    showModal() { d.open = true; },
    close() { if (!d.open) return; d.open = false; setTimeout(() => fns.splice(0).forEach((f) => f()), 0); }, // 'close' event is asynchronous
  };
  return d;
}

test('dialog: Back closes it; X / Escape (the close event) closes the layer and its entry; Forward shows it again', async () => {
  const w = world();
  const d = fakeDialog();
  d.showModal();
  trackDialog(d, { h: w.h, reopen: () => d.showModal() });
  assert.equal(w.idx, 1);
  await w.userBack();
  await tick();
  assert.equal(d.open, false);
  assert.equal(w.idx, 0);
  await w.userForward();
  assert.equal(d.open, true);
  assert.equal(w.idx, 1);
  d.close(); // X
  await tick();
  await tick();
  assert.equal(w.idx, 0, 'no dead entry is left');
  assert.equal(w.h.size, 0);
  await w.userForward();
  assert.equal(d.open, false, 'Forward after X does not reopen it');
});

test('published screen: first Back stays, second Back really closes the dialog and takes every entry', async () => {
  const w = world();
  const d = fakeDialog();
  d.showModal();
  trackDialog(d, { h: w.h });
  const s2 = w.h.open(win([], 'step2'));
  const s3 = w.h.open(win([], 'step3'));
  assert.equal(w.idx, 3);
  let warned = false;
  s3.dead = true; s2.dead = true; d._layer.dead = true;
  s3.onPop = ({ direct }) => {
    if (direct) return undefined;
    if (!warned) { warned = true; return false; }
    setTimeout(() => closeDialog(d, w.h), 0); // what postform.js does
    return undefined;
  };
  await w.userBack();
  await tick();
  assert.equal(d.open, true);
  assert.equal(w.idx, 3, 'first Back: stays');
  await w.userBack();
  await tick();
  await tick();
  await tick();
  assert.equal(d.open, false, 'second Back: the dialog is closed');
  assert.equal(w.idx, 0);
  assert.equal(w.h.size, 0);
  await w.userForward();
  await tick();
  assert.equal(d.open, false, 'Forward never brings the form back');
});

test('dialog: closeDialog closes the layer at once, so the next open lands on the right entry', async () => {
  const w = world();
  const d = fakeDialog();
  d.showModal();
  trackDialog(d, { h: w.h });
  closeDialog(d, w.h);
  w.h.open({ kind: 'route', url: '#/p/z' });
  await tick();
  await tick();
  assert.equal(w.idx, 1);
  assert.equal(w.entries[1].url, '#/p/z');
  assert.equal(w.h.size, 1);
});

test('dialog opened by a link (entry false): Back from the page is the browser\'s, X adds no traversal', async () => {
  const w = world();
  const d = fakeDialog();
  d.showModal();
  trackDialog(d, { h: w.h, entry: false });
  assert.equal(w.idx, 0);
  d.close();
  await tick();
  await tick();
  assert.equal(w.idx, 0);
  assert.equal(w.h.size, 0);
});
