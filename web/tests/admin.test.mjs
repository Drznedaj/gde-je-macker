import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { adminRequest, createTokenSource, createUndo, errorMessage, KIND, SPECIES, extractPostId, stateLine, whyNotVisible, cardTitle, actionsFor } from '../admin/logic.js';
import { mockQueue, mockDecide, mockPost, mockPostDecide, mockPostDelete } from '../admin/mock.js';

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

test('cancelled token prompt sends no request and is not retried silently', async () => {
  let store = null; let asks = 0; let fetches = 0;
  const tokens = createTokenSource({ read: () => store, write: (t) => { store = t; }, clear: () => { store = null; }, ask: () => { asks++; return null; } });
  await assert.rejects(adminRequest(tokens, async () => { fetches++; return { status: 200 }; }), (e) => e.noToken === true);
  assert.equal(fetches, 0);
  assert.equal(asks, 1);
  assert.equal(tokens.has(), false);
});

test('a wrong token (401) is forgotten, a good one is kept', async () => {
  let store = null;
  const tokens = createTokenSource({ read: () => store, write: (t) => { store = t; }, clear: () => { store = null; }, ask: () => 'abc' });
  const res = await adminRequest(tokens, async (t) => { assert.equal(t, 'abc'); return { status: 401 }; });
  assert.equal(res.status, 401);
  assert.equal(store, null);
  await adminRequest(tokens, async () => ({ status: 200 }));
  assert.equal(store, 'abc');
});

test('kind and species are Serbian Latin and match the app i18n file', () => {
  const sr = JSON.parse(readFileSync(new URL('../i18n/sr-Latn.json', import.meta.url), 'utf8'));
  for (const k of ['lost', 'found']) assert.equal(KIND[k], sr[`kind.${k}`]);
  for (const k of ['cat', 'dog']) assert.equal(SPECIES[k], sr[`species.${k}`]);
});

test('counts follow visible cards, including undo', () => {
  const src = readFileSync(new URL('../admin/admin.js', import.meta.url), 'utf8');
  assert.match(src, /:not\(\[hidden\]\)/);
  const decide = src.slice(src.indexOf('function decide('), src.indexOf('async function load()'));
  assert.ok((decide.match(/recount\(\)/g) || []).length >= 4); // hide, undo, success, failure/removal
});

test('mock decision returns the new state', async () => {
  assert.deepEqual(await mockDecide('post', 'p1', 'approve'), { id: 'p1', moderation: 'approved' });
  await assert.rejects(mockDecide('post', 'p1', 'x'));
});

// ---- Story 105: find, hide, restore, delete ----
const ID = '3f2b8c1e-9a4d-4e6f-8b7a-1c2d3e4f5a6b';

test('105: the id is taken out of every kind of pasted text', () => {
  for (const t of [
    ID, ID.toUpperCase(), `https://gdejemacker.rs/p/${ID}`, `https://gdejemacker.rs/#/p/${ID}`, `https://gdejemacker.rs/#/p/${ID}/plakat`,
    `  vidi ovaj oglas ${ID}, hvala!  `,
  ]) assert.equal(extractPostId(t), ID);
});

test('105: a pasted private link gives only the id, never the token', () => {
  const token = 'Zk3Xq9-secretTOKENvalue_123';
  const out = extractPostId(`Moj privatni link: https://gdejemacker.rs/#manage=${ID}.${token}`);
  assert.equal(out, ID);
  assert.ok(!out.includes(token));
  assert.equal(extractPostId('nema ničega'), null);
  assert.equal(extractPostId(''), null);
  assert.equal(extractPostId(null), null);
});

test('105: the find code sends only the id and empties the field', () => {
  const src = readFileSync(new URL('../admin/admin.js', import.meta.url), 'utf8');
  const find = src.slice(src.indexOf('async function find()'), src.indexOf("$('find-btn')"));
  assert.match(find, /extractPostId\(input\.value\)/);
  assert.match(find, /input\.value = ''/);
  assert.ok(find.indexOf("input.value = ''") < find.indexOf('fetchPost'));
  assert.ok(!/localStorage|sessionStorage|history\.|location\./.test(find));
});

test('105: the card says status and moderation in words, and why a restored post is not visible', () => {
  const base = { status: 'active', kept: false, moderation: 'approved', visible: true, report_count: 0 };
  assert.equal(stateLine(base), 'Status: aktivan · Provera: odobren');
  assert.match(stateLine({ ...base, status: 'expired', moderation: 'rejected' }), /istekao.*odbijen/);
  assert.equal(whyNotVisible(base), null);
  assert.match(whyNotVisible({ ...base, visible: false, status: 'expired' }), /istekao/);
  assert.match(whyNotVisible({ ...base, visible: false, status: 'reunited' }), /pronađen/);
  assert.equal(whyNotVisible({ ...base, visible: false, moderation: 'held' }), null);
});

test('105: a kept post is titled "Pomogli smo da se pronađu"', () => {
  assert.equal(cardTitle({ kept: true, name: 'Maza', kind: '', species: '' }), 'Pomogli smo da se pronađu: Maza');
  assert.equal(cardTitle({ kept: false, kind: 'lost', species: 'cat', name: 'Mica' }), 'Izgubljen: Mačka Mica');
});

test('105: buttons per list', () => {
  const p = { moderation: 'approved', report_count: 1 };
  assert.deepEqual(actionsFor(p, 'reported'), ['hide', 'ok']);
  assert.deepEqual(actionsFor(p, 'rejected'), ['restore', 'delete']);
  assert.deepEqual(actionsFor(p, 'held'), ['restore', 'hide']);
  assert.deepEqual(actionsFor({ moderation: 'rejected' }, 'find'), ['restore', 'delete']);
  assert.deepEqual(actionsFor({ moderation: 'approved', report_count: 0 }, 'find'), ['hide', 'delete']);
});

test('105: a version is needed, and an old one is refused (mock)', async () => {
  const id = '00000000-0000-4000-8000-000000000004';
  const p = await mockPost(id);
  await assert.rejects(mockPostDecide(id, 'reject', ''), (e) => e.status === 422);
  await assert.rejects(mockPostDecide(id, 'reject', 'old'), (e) => e.status === 409 && e.code === 'version_changed');
  const done = await mockPostDecide(id, 'reject', p.version);
  assert.equal(done.moderation, 'rejected');
  await assert.rejects(mockPostDelete(id, p.version), (e) => e.status === 409);
  await mockPostDelete(id, done.version);
  await assert.rejects(mockPost(id), (e) => e.status === 404);
});

test('105: user text is only set with textContent', () => {
  const src = readFileSync(new URL('../admin/admin.js', import.meta.url), 'utf8');
  assert.ok(!/innerHTML|insertAdjacentHTML|outerHTML/.test(src));
});

import { deleteQuestion, cardErrorText, NOT_FOUND_TEXT } from '../admin/logic.js';

test('story 105 fix 1: delete question names the post; only 404 says the post is gone', () => {
  assert.equal(deleteQuestion('Pas Reks'), 'Obrisati zauvek: Pas Reks? Oglas, slike, poruke i prijave nestaju i ne mogu se vratiti.');
  assert.equal(cardErrorText(404), NOT_FOUND_TEXT);
  assert.notEqual(cardErrorText(429), NOT_FOUND_TEXT);
  assert.equal(cardErrorText(429), 'Previše zahteva, sačekaj malo.');
});
