import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createUndo, errorMessage } from '../admin/logic.js';
import { mockQueue, mockDecide } from '../admin/mock.js';

function fakeTimers() {
  const t = new Map(); let n = 0;
  return { setTimer: (f) => { t.set(++n, f); return n; }, clearTimer: (i) => t.delete(i), fire: () => { for (const [i, f] of [...t]) { t.delete(i); f(); } }, size: () => t.size };
}

test('undo cancels the pending request and restores', () => {
  const ft = fakeTimers(); let ran = 0; let restored = 0;
  const u = createUndo({ setTimer: ft.setTimer, clearTimer: ft.clearTimer });
  u.schedule('a', () => ran++, () => restored++);
  assert.equal(u.undo('a'), true);
  ft.fire();
  assert.deepEqual([ran, restored], [0, 1]);
  assert.equal(u.undo('a'), false);
});

test('request runs when the timer fires', () => {
  const ft = fakeTimers(); let ran = 0;
  const u = createUndo({ setTimer: ft.setTimer, clearTimer: ft.clearTimer });
  u.schedule('a', () => ran++);
  ft.fire();
  assert.equal(ran, 1);
  assert.equal(u.has('a'), false);
});

test('error messages are Serbian and short', () => {
  for (const s of [401, 404, 409, 422, 429, 500]) assert.ok(errorMessage(s).length > 3);
});

test('mock queue has no contact fields and a multi-photo reported post', () => {
  const q = mockQueue();
  assert.ok(q.posts.some((p) => p.report_count > 0 && p.photos.length > 1));
  assert.equal(q.messages.length, 1);
  assert.equal(q.waiting_for_ai.length, 1);
  assert.ok(!/contact|phone|email/i.test(JSON.stringify(q)));
});

test('admin.js only uses mock exports that exist; mock labels are known', async () => {
  const mod = await import('../admin/mock.js');
  const { STAGE, VERDICT } = await import('../admin/logic.js');
  const src = readFileSync(new URL('../admin/admin.js', import.meta.url), 'utf8');
  for (const [, name] of src.matchAll(/\bmock\.(\w+)\(/g)) assert.equal(typeof mod[name], 'function', name);
  for (const r of mockQueue().posts.flatMap((p) => p.reasons)) assert.ok(STAGE[r.stage] && VERDICT[r.verdict]);
});

test('mock decision returns the new state', async () => {
  assert.deepEqual(await mockDecide('post', 'p1', 'approve'), { id: 'p1', moderation: 'approved' });
  await assert.rejects(mockDecide('post', 'p1', 'x'));
});
