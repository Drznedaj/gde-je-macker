// Service worker push and click handling (story 056). Runs sw.js in a vm with a fake `self`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const src = readFileSync(new URL('../sw.js', import.meta.url), 'utf8');
const i18n = (l) => JSON.parse(readFileSync(new URL(`../i18n/${l}.json`, import.meta.url), 'utf8'));
const ID = '0f8fad5b-d9cb-469f-a165-70867728950e';

function load(lang = 'sr-Latn', openClients = []) {
  const handlers = {};
  const shown = [];
  const opened = [];
  const self = {
    location: `https://example.org/sw.js?lang=${lang}`,
    registration: { scope: 'https://example.org/', showNotification: async (title, opts) => { shown.push({ title, opts }); } },
    clients: { matchAll: async () => openClients, openWindow: async (u) => { opened.push(u); } },
    addEventListener: (name, fn) => { handlers[name] = fn; },
  };
  vm.runInNewContext(src, { self, URL, atob, indexedDB: {}, fetch: async () => {} });
  const run = async (name, ev) => {
    const waits = [];
    ev.waitUntil = (p) => waits.push(p);
    handlers[name](ev);
    await Promise.all(waits);
  };
  return { run, shown, opened };
}

const pushEvent = (payload) => ({ data: payload === undefined ? null : { json: () => (typeof payload === 'string' ? JSON.parse(payload) : payload) } });

test('alert push shows the server title, a generic body and the post id', async () => {
  const w = load('sr-Latn');
  await w.run('push', pushEvent({ type: 'alert', post_id: ID, title: 'Nestao pas u blizini' }));
  assert.equal(w.shown.length, 1);
  assert.equal(w.shown[0].title, 'Nestao pas u blizini');
  assert.equal(w.shown[0].opts.body, 'Dodirnite da vidite oglas.');
  assert.equal(w.shown[0].opts.data.postId, ID);
  assert.equal(w.shown[0].opts.tag, `alert-${ID}`);
});

test('owner message push keeps the generic notification', async () => {
  const w = load('en');
  await w.run('push', pushEvent({ type: 'new_message', post_id: ID, title: 'x' }));
  assert.equal(w.shown[0].title, 'Gde je Mačker');
  assert.equal(w.shown[0].opts.body, 'New message about your post');
  assert.equal(w.shown[0].opts.tag, 'owner-message');
});

test('unreadable, empty and malformed alert pushes still show something and never trust the post id', async () => {
  for (const ev of [pushEvent(), { data: { json: () => { throw new Error('bad'); } } }, pushEvent({ type: 'alert', post_id: '../x', title: 'T' }), pushEvent({ type: 'alert', post_id: ID, title: '' })]) {
    const w = load('sr-Latn');
    await w.run('push', ev);
    assert.equal(w.shown.length, 1);
    assert.equal(w.shown[0].opts.tag, 'owner-message');
    assert.equal(w.shown[0].opts.data, undefined);
  }
});

test('alert body equals the i18n copy in every language', async () => {
  for (const l of ['en', 'sr-Latn', 'sr-Cyrl']) {
    const w = load(l);
    await w.run('push', pushEvent({ type: 'alert', post_id: ID, title: 'T' }));
    assert.equal(w.shown[0].opts.body, i18n(l)['alerts.notif_body'], l);
  }
});

test('click opens the post in a new window when no tab is open', async () => {
  const w = load();
  let closed = false;
  await w.run('notificationclick', { notification: { close: () => { closed = true; }, data: { postId: ID } } });
  assert.ok(closed);
  assert.deepEqual(w.opened, [`https://example.org/#/p/${ID}`]);
});

test('click focuses an open tab and sends it to the post', async () => {
  const calls = [];
  const tab = { url: 'https://example.org/#/', focus: async () => calls.push('focus'), navigate: async (u) => calls.push(u) };
  const w = load('sr-Latn', [{ url: 'https://other.example/', focus: async () => calls.push('wrong') }, tab]);
  await w.run('notificationclick', { notification: { close() {}, data: { postId: ID } } });
  assert.deepEqual(calls, ['focus', `https://example.org/#/p/${ID}`]);
  assert.deepEqual(w.opened, []);
});

test('click on an owner-message notification opens the site root; a bad id is ignored', async () => {
  for (const data of [undefined, { postId: '"><script>' }]) {
    const w = load();
    await w.run('notificationclick', { notification: { close() {}, data } });
    assert.deepEqual(w.opened, ['https://example.org/']);
  }
});
