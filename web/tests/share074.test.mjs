// Story 074: share link building and the /p/{id} -> /#/p/{id} redirect target.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { postShareUrl, shareOpenTarget } from '../js/sharelink.js';
import { externalPageUrl, androidIntentUrl, detectInApp } from '../js/inapp.js';

const H = 'gdejemacker.rs';

test('share link is https origin + /p/id', () => {
  assert.equal(postShareUrl('abc-1', { origin: 'https://gdejemacker.rs', pathname: '/' }), 'https://gdejemacker.rs/p/abc-1');
  assert.equal(postShareUrl('a b', { origin: 'https://gdejemacker.rs', pathname: '/x/' }), 'https://gdejemacker.rs/p/a%20b');
});

test('mock mode and plain http keep the old hash link', () => {
  assert.equal(postShareUrl('7', { origin: 'https://gdejemacker.rs', pathname: '/', mock: true }), 'https://gdejemacker.rs/#/p/7');
  assert.equal(postShareUrl('7', { origin: 'http://localhost:8088', pathname: '/' }), 'http://localhost:8088/#/p/7');
});

test('redirect keeps utm_source and does not look at the referrer', () => {
  assert.equal(shareOpenTarget('/p/42', '?utm_source=viber', 'https://www.facebook.com/', H), '/?utm_source=viber#/p/42');
});

test('without utm_source the source comes from the referrer (sourceOf)', () => {
  assert.equal(shareOpenTarget('/p/42', '', 'https://l.facebook.com/l.php?u=x', H), '/?utm_source=facebook#/p/42');
  assert.equal(shareOpenTarget('/p/42', '', 'https://www.google.com/', H), '/?utm_source=google#/p/42');
  assert.equal(shareOpenTarget('/p/42', '', 'https://example.org/', H), '/?utm_source=other#/p/42');
  assert.equal(shareOpenTarget('/p/42', '', '', H), '/?utm_source=direct#/p/42');
  assert.equal(shareOpenTarget('/p/42', '', 'https://gdejemacker.rs/', H), '/?utm_source=direct#/p/42');
});

test('unknown utm_source values fall into other; ?lang= is passed on only when known', () => {
  assert.equal(shareOpenTarget('/p/42', '?utm_source=zzz', '', H), '/?utm_source=other#/p/42');
  assert.equal(shareOpenTarget('/p/42', '?lang=en', '', H), '/?utm_source=direct&lang=en#/p/42');
  assert.equal(shareOpenTarget('/p/42', '?lang=sr-Cyrl&utm_source=viber', '', H), '/?utm_source=viber&lang=sr-Cyrl#/p/42');
  assert.equal(shareOpenTarget('/p/42', '?lang="><x', '', H), '/?utm_source=direct#/p/42');
});

test('only a share page path redirects; ids are checked', () => {
  for (const p of ['/', '/p', '/p/', '/p/1/slika.jpg', '/p/a/b', '/p/%E0%A4%A', '/p/<x>', '/q/1']) assert.equal(shareOpenTarget(p, '', '', H), null, p);
  assert.equal(shareOpenTarget('/p/42/', '', '', H), '/?utm_source=direct#/p/42');
});

test('the redirect target is a normal app URL: in-app "open in browser" links (077) still work', () => {
  const to = new URL(shareOpenTarget('/p/42', '?utm_source=instagram&lang=en', '', H), 'https://gdejemacker.rs');
  assert.equal(to.pathname, '/');
  assert.equal(to.hash, '#/p/42');
  const ext = externalPageUrl('https://gdejemacker.rs', to.pathname, to.search, to.hash, 'en');
  assert.equal(ext, 'https://gdejemacker.rs/?utm_source=instagram&lang=en#/p/42');
  assert.match(androidIntentUrl(ext), /^intent:\/\/gdejemacker\.rs\/\?utm_source=instagram&lang=en&p=42#Intent;/);
  assert.deepEqual(detectInApp('Mozilla/5.0 (iPhone) Mobile/15E148 Instagram 330.0'), { app: 'instagram', os: 'ios' });
});

test('share-open.js is a classic script (no import/export statements) and robots.txt does not block /p/', () => {
  const js = readFileSync(new URL('../js/share-open.js', import.meta.url), 'utf8');
  assert.equal(/^\s*(import|export)\s/m.test(js), false);
  const robots = readFileSync(new URL('../robots.txt', import.meta.url), 'utf8');
  assert.equal(/^\s*Disallow:\s*(\/p|\/)\s*$/m.test(robots), false);
});
