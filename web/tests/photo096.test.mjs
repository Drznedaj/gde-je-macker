// Story 096: retry times, stop conditions and the age limit of the picture retry. No browser: fake timers and nodes.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { RETRY_MS, FRESH_MS, isFresh, retryDelay, createRetrier } from '../js/photoretry.js';

test('retry times are 5, 10, 20, 40 s and then stop', () => {
  assert.deepEqual(RETRY_MS, [5000, 10000, 20000, 40000]);
  assert.equal(retryDelay(0), 5000);
  assert.equal(retryDelay(3), 40000);
  assert.equal(retryDelay(4), null);
});

test('only a post younger than 10 minutes is fresh', () => {
  const now = Date.parse('2027-01-01T12:00:00Z');
  const at = (ms) => ({ created_at: new Date(now - ms).toISOString() });
  assert.equal(isFresh(at(1000), now), true);
  assert.equal(isFresh(at(FRESH_MS - 1), now), true);
  assert.equal(isFresh(at(FRESH_MS), now), false);
  assert.equal(isFresh({}, now), false);
  assert.equal(isFresh({ created_at: 'nonsense' }, now), false);
});

function rig({ answers = [], hidden = false } = {}) {
  let clock = Date.parse('2027-01-01T12:00:00Z');
  const timers = new Map();
  let nextId = 1;
  const probes = [];
  const env = {
    now: () => clock,
    setTimeout: (f, ms) => { const id = nextId++; timers.set(id, { f, at: clock + ms }); return id; },
    clearTimeout: (id) => timers.delete(id),
    probe: async (url) => { probes.push(url); return answers.shift() ?? false; },
    hidden: () => hidden,
  };
  const r = createRetrier(env);
  const advance = async () => { // run the next timer
    const [id, t] = [...timers.entries()].sort((a, b) => a[1].at - b[1].at)[0] ?? [];
    if (!t) return false;
    timers.delete(id); clock = t.at; t.f();
    await new Promise((ok) => setImmediate(ok));
    return true;
  };
  return { r, env, timers, probes, advance, setHidden: (h) => { hidden = h; }, set clock(v) { clock = v; }, get clock() { return clock; } };
}
const node = (connected = true) => ({ isConnected: connected });
const young = (w) => ({ created_at: new Date(w.clock - 1000).toISOString() });

test('retries at 5, 10, 20, 40 s, then nothing more', async () => {
  const w = rig();
  w.r.watch('/p1', { post: young(w), node: () => node(), ready: () => assert.fail('not ready') });
  const start = w.clock;
  const seen = [];
  for (let i = 0; i < 8; i++) { if (await w.advance()) seen.push(w.clock - start); }
  assert.deepEqual(seen, [5000, 15000, 35000, 75000]);
  assert.equal(w.probes.length, 4);
  assert.equal(w.timers.size, 0);
  assert.equal(w.r.watch('/p1', { post: young(w), node: () => node(), ready() {} }), false); // used up: never again
});

test('one timer per picture, and every watcher is told when it is ready', async () => {
  const w = rig({ answers: [true] });
  let told = 0;
  const post = young(w);
  w.r.watch('/p2', { post, node: () => node(), ready: () => told++ });
  w.r.watch('/p2', { post, node: () => node(), ready: () => told++ });
  w.r.watch('/p2', { post, node: () => node(), ready: () => told++ });
  assert.equal(w.timers.size, 1);
  await w.advance();
  assert.equal(w.probes.length, 1);
  assert.equal(told, 3);
  assert.equal(w.r.size(), 0);
});

test('stops when the view is closed (node left the page)', async () => {
  const w = rig({ answers: [true] });
  let shown = true;
  w.r.watch('/p3', { post: young(w), node: () => node(shown), ready: () => assert.fail('closed view must not be told') });
  shown = false;
  await w.advance();
  assert.equal(w.probes.length, 0);
  assert.equal(w.timers.size, 0);
  assert.equal(w.r.size(), 0);
});

test('stops when the post gets older than 10 minutes', async () => {
  const w = rig();
  const post = { created_at: new Date(w.clock - FRESH_MS + 6000).toISOString() };
  w.r.watch('/p4', { post, node: () => node(), ready() {} });
  await w.advance(); // at 5 s: still fresh, probe
  await w.advance(); // at 15 s: too old
  assert.equal(w.probes.length, 1);
  assert.equal(w.timers.size, 0);
});

test('an old post is never retried', () => {
  const w = rig();
  const old = { created_at: new Date(w.clock - FRESH_MS - 1).toISOString() };
  assert.equal(w.r.watch('/p5', { post: old, node: () => node(), ready() {} }), false);
  assert.equal(w.timers.size, 0);
});

test('timers stop while the page is hidden and resume (one timer) when visible', async () => {
  const w = rig();
  w.r.watch('/p6', { post: young(w), node: () => node(), ready() {} });
  assert.equal(w.timers.size, 1);
  w.setHidden(true);
  w.r.onHidden();
  assert.equal(w.timers.size, 0);
  w.setHidden(false);
  w.r.onVisible();
  w.r.onVisible();
  assert.equal(w.timers.size, 1);
});
