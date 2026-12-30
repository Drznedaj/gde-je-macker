// Story 071: owner deletes a post (DELETE with manage token) and the saved token is removed.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { removeSavedToken } from '../js/safe.js';

globalThis.location = { search: '', hostname: 'gdemacker.rs' };
const { deletePost, ApiError } = await import('../js/api.js');

test('deletePost sends DELETE with the manage token header', async () => {
  let seen;
  globalThis.fetch = async (url, init) => { seen = { url, init }; return { status: 204 }; };
  await deletePost('a b', 'tok');
  assert.equal(seen.url, '/api/v1/posts/a%20b');
  assert.equal(seen.init.method, 'DELETE');
  assert.equal(seen.init.headers['X-Manage-Token'], 'tok');
});

test('deletePost throws ApiError with the status on 401 and network errors propagate', async () => {
  globalThis.fetch = async () => ({ status: 401 });
  await assert.rejects(deletePost('x', 't'), (e) => e instanceof ApiError && e.status === 401);
  globalThis.fetch = async () => { throw new TypeError('network'); };
  await assert.rejects(deletePost('x', 't'), TypeError);
});

test('removeSavedToken removes only that post', () => {
  const data = { k: JSON.stringify({ p1: 'a', p2: 'b' }) };
  const storage = { getItem: (k) => data[k] ?? null, setItem: (k, v) => { data[k] = v; } };
  removeSavedToken(storage, 'k', 'p1');
  assert.deepEqual(JSON.parse(data.k), { p2: 'b' });
  data.k = 'broken';
  removeSavedToken(storage, 'k', 'p1');
  assert.deepEqual(JSON.parse(data.k), {});
});
