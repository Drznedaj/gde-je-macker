// Story 088: the public link is what people share; the manage link stays private.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { moderationNoteKey, shareText, isForeignManageLink, postShareUrl, manageFailKey } from '../js/sharelink.js';

const LANGS = ['sr-Latn', 'sr-Cyrl', 'en'];
const dict = Object.fromEntries(LANGS.map((l) => [l, JSON.parse(readFileSync(new URL(`../i18n/${l}.json`, import.meta.url), 'utf8'))]));
const KEYS = ['token.warn', 'token.copied', 'token.private_title', 'token.private_warn', 'share.public_link', 'share.pending',
  'share.held', 'manage.private_line', 'manage.view_public', 'manage.to_map', 'manage.gone', 'wiz.published', 'share.title', 'share.open', 'share.copy'];

test('moderation note: only pending and held get one', () => {
  assert.equal(moderationNoteKey({ moderation: 'pending' }), 'share.pending');
  assert.equal(moderationNoteKey({ moderation: 'held' }), 'share.held');
  assert.equal(moderationNoteKey({ moderation: 'approved' }), null);
  assert.equal(moderationNoteKey({}), null);
  assert.equal(moderationNoteKey(undefined), null);
});

test('private-link line only when this link gave the device its token', () => {
  assert.equal(isForeignManageLink(false, 'saved'), true);
  assert.equal(isForeignManageLink(true, 'saved'), false);
  assert.equal(isForeignManageLink(false, 'rejected'), false);
  assert.equal(isForeignManageLink(true, 'kept'), false);
});

test('"deleted or invalid" only for 404/410; other errors keep the generic text', () => {
  assert.equal(manageFailKey({ status: 404 }), 'manage.gone');
  assert.equal(manageFailKey({ status: 410 }), 'manage.gone');
  assert.equal(manageFailKey(null), 'manage.gone');
  assert.equal(manageFailKey(new TypeError('network')), 'err.submit');
  assert.equal(manageFailKey({ status: 500 }), 'err.submit');
  assert.equal(manageFailKey({ status: 500 }, false), 'manage.gone');
});

test('published heading takes focus (tabindex -1) after the screen opens', () => {
  const html = readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  assert.match(html, /class="wz-ok" tabindex="-1"/);
  assert.match(readFileSync(new URL('../js/postform.js', import.meta.url), 'utf8'), /#wz-done \.wz-ok'\);[^]*?\.focus\(\)/);
});

test('share text and public url never carry a manage token', () => {
  const url = postShareUrl('abc', { origin: 'https://gdejemacker.rs', pathname: '/', mock: false });
  assert.equal(shareText('Lost: Mici', url), 'Lost: Mici https://gdejemacker.rs/p/abc');
  assert.ok(!/manage|token/i.test(shareText('Lost: Mici', url)));
  // The post id is all that goes in; a "#manage=" fragment or query is never part of it.
  assert.ok(!/#manage=|\?/.test(url));
});

test('all new texts exist in sr-Latn, sr-Cyrl and en, and the warning says who can delete', () => {
  for (const l of LANGS) for (const k of KEYS) assert.ok(dict[l][k], `${l} ${k}`);
  assert.match(dict['sr-Latn']['token.private_warn'], /obri[sš]e oglas/);
  assert.match(dict['en']['token.copied'], /delete/);
  assert.match(dict['sr-Latn']['token.copied'], /obri[sš]e oglas/);
  assert.match(dict['sr-Cyrl']['token.copied'], /обрише оглас/);
  assert.equal(dict['sr-Latn']['manage.gone'], 'Ovaj oglas je obrisan ili link više ne važi.');
  assert.equal(dict['sr-Latn']['manage.private_line'], 'Ovo je privatni link vlasnika oglasa');
});

test('published screen: public block first, then the private block with lock and warning', () => {
  const html = readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  const share = html.indexOf('id="tk-share"');
  const priv = html.indexOf('class="private-block"');
  assert.ok(share > 0 && priv > share, 'share block comes first in the DOM (screen reader order)');
  assert.match(html, /class="lock"[^>]*aria-hidden="true"/);
  assert.match(html, /data-i18n="token\.private_warn"/);
});
