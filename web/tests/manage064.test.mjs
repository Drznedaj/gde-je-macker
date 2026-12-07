// Story 064: manage link keeps ?mock=1 only in mock mode; mock demo store round-trips.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { manageLinkUrl, packMockStore, unpackMockStore } from '../js/safe.js';

test('manage link keeps only ?mock=1, and only in mock mode', () => {
  assert.equal(manageLinkUrl('http://localhost:8090', '/', 'id1', 'tok', true), 'http://localhost:8090/?mock=1#manage=id1.tok');
  assert.equal(manageLinkUrl('https://gdemacker.rs', '/', 'id1', 'tok', false), 'https://gdemacker.rs/#manage=id1.tok');
  // Never any other query: the function takes no search string at all.
  assert.ok(!manageLinkUrl('https://x.rs', '/app', 'a b', 'c/d', false).includes('?'));
  assert.equal(manageLinkUrl('http://localhost', '/', 'a b', 'c/d', true), 'http://localhost/?mock=1#manage=a%20b.c%2Fd');
});

test('mock store round-trips a created post with token, chip and messages', () => {
  const post = { id: 'p1', name: 'Rex', photos: [{ id: 'f1', url: 'blob:http://x/1' }, { id: 'f2', url: '/img/a.jpg' }] };
  const raw = packMockStore({
    posts: [post],
    tokens: new Map([['p1', 'tk'], ['other', 'zz']]),
    chips: new Map([['p1', '123456789012345']]),
    messages: new Map([['p1', [{ id: 'm1', body: 'hi' }]], ['other', [{ id: 'm2' }]]]),
  });
  const s = unpackMockStore(raw);
  assert.equal(s.posts.length, 1);
  assert.equal(s.posts[0].name, 'Rex');
  assert.deepEqual(s.posts[0].photos, [{ id: 'f1', url: '' }, { id: 'f2', url: '/img/a.jpg' }]);
  assert.deepEqual(s.tokens, { p1: 'tk' });
  assert.deepEqual(s.chips, { p1: '123456789012345' });
  assert.deepEqual(s.messages, { p1: [{ id: 'm1', body: 'hi' }] });
});

test('mock store tolerates broken data', () => {
  for (const raw of [null, '', 'nope', '{}', '{"v":2,"posts":[]}', '{"v":1,"posts":5}']) {
    assert.deepEqual(unpackMockStore(raw), { posts: [], tokens: {}, chips: {}, messages: {} });
  }
});
