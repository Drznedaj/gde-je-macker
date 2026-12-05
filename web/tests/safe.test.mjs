// Story 060: manage-link token check, bbox rounding, mock host check, admin photo path.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isMockHost, mockEnabled, roundBbox, acceptLinkToken, adminPhotoPath } from '../js/safe.js';

test('mock flag works only on local hosts', () => {
  for (const h of ['localhost', '127.0.0.1', 'app.localhost', 'gdm.test', 'LOCALHOST']) {
    assert.equal(mockEnabled('?mock=1', h), true, h);
  }
  for (const h of ['example.org', 'gdemacker.rs', 'localhost.evil.com', 'evil.test.com', 'notlocalhost', '', undefined]) {
    assert.equal(mockEnabled('?mock=1', h), false, String(h));
    assert.equal(isMockHost(h), false, String(h));
  }
  assert.equal(mockEnabled('', 'localhost'), false);
  assert.equal(mockEnabled('?mock=0', 'localhost'), false);
});

test('roundBbox widens outward to 0.01 degree and keeps at most 2 decimals', () => {
  const near = [20.46731, 44.80217, 20.47784, 44.80999]; // a "near me" box around an exact position
  const r = roundBbox(near);
  assert.deepEqual(r, [20.46, 44.8, 20.48, 44.81]);
  assert.ok(r[0] <= near[0] && r[1] <= near[1] && r[2] >= near[2] && r[3] >= near[3]);
  for (const n of r) assert.ok(!/\.\d{3,}/.test(String(n)), String(n));
  assert.deepEqual(roundBbox([19.1, 42.2, 21.5, 46.1]), [19.1, 42.2, 21.5, 46.1]); // already on the grid
  assert.deepEqual(roundBbox([-0.001, -0.009, 0.001, 0.009]), [-0.01, -0.01, 0.01, 0.01]);
});

test('listPosts sends only rounded coordinates', async () => {
  const stub = (k, v) => Object.defineProperty(globalThis, k, { value: v, configurable: true, writable: true });
  stub('location', { search: '', hash: '', origin: 'https://example.org', pathname: '/', hostname: 'example.org' });
  let url = '';
  stub('fetch', async (u) => { url = String(u); return { ok: true, json: async () => [] }; });
  const { listPosts } = await import('../js/api.js');
  await listPosts({ bbox: [20.46731, 44.80217, 20.47784, 44.80999] });
  const bbox = decodeURIComponent(new URL(url, 'https://example.org').searchParams.get('bbox'));
  assert.equal(bbox, '20.46,44.8,20.48,44.81');
  for (const n of bbox.split(',')) assert.ok((n.split('.')[1] ?? '').length <= 2, n);
});

const ctx = (saved, works) => {
  const store = { ...saved };
  return {
    store,
    getSaved: (id) => store[id],
    check: async (id, token) => { if (!works(id, token)) throw new Error('401'); return true; },
    save: (id, token) => { store[id] = token; },
  };
};

test('a working link token is saved', async () => {
  const c = ctx({}, (id, t) => t === 'good');
  assert.equal(await acceptLinkToken('p1', 'good', c), 'saved');
  assert.equal(c.store.p1, 'good');
});

test('a failing link token never overwrites a saved working token', async () => {
  const c = ctx({ p1: 'good' }, (id, t) => t === 'good');
  assert.equal(await acceptLinkToken('p1', 'x', c), 'kept');
  assert.equal(c.store.p1, 'good');
});

test('a failing link token with nothing saved is rejected and not stored', async () => {
  const c = ctx({}, () => false);
  assert.equal(await acceptLinkToken('p1', 'x', c), 'rejected');
  assert.equal(c.store.p1, undefined);
});

test('a new working token replaces an old one; a check that throws counts as failing', async () => {
  const c = ctx({ p1: 'old' }, (id, t) => t === 'new');
  assert.equal(await acceptLinkToken('p1', 'new', c), 'saved');
  assert.equal(c.store.p1, 'new');
  const bad = { getSaved: () => undefined, check: async () => { throw new Error('net'); }, save: () => assert.fail('saved') };
  assert.equal(await acceptLinkToken('p1', 'z', bad), 'rejected');
});

test('admin photo urls must be /api/v1/admin/ paths', () => {
  assert.equal(adminPhotoPath('/api/v1/admin/photos/abc'), '/photos/abc');
  for (const u of ['https://evil.example/api/v1/admin/photos/a', '/other/admin/photos/a', '/api/v1/admin/../x', '//evil/api/v1/admin/x', '/api/v1/admin', null, undefined,
    '/api/v1/admin/%2e%2e/x', '/api/v1/admin/%2E%2E/x', '/api/v1/admin/photos%2f..%2fx', '/api/v1/admin/photos%2f%2fx',
    '/api/v1/admin/a\\b', '/api/v1/admin/a%5Cb', '/api/v1/admin/%E0%A4%A']) {
    assert.equal(adminPhotoPath(u), null, String(u));
  }
});
