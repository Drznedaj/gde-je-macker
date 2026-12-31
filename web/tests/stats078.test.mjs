// Story 078: site statistics client rules and admin tab helpers.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { sourceOf, disabled } from '../js/stats.js';
import { count, countText, percent, stepRows, sourceRows, chartBars, dayLabel, fmtDate, cityTotalText } from '../admin/stats-logic.js';

test('dates are written 30.12.2026. and short ticks 1.12.', () => {
  assert.equal(fmtDate('2026-12-30'), '30.12.2026.');
  assert.equal(fmtDate('2026-01-05'), '05.01.2026.');
  assert.equal(dayLabel('2026-12-01'), '1.12.');
});

test('city total comes from the server and shows its label (never a hidden city)', () => {
  assert.equal(cityTotalText({ city_picked_total: { n: 49, label: '49' } }), '49');
  assert.equal(cityTotalText({ city_picked_total: { n: null, label: '<5' } }), '<5');
  assert.equal(cityTotalText({ city_picked_total: { n: 6, label: '6+' } }), '6+');
  assert.equal(cityTotalText({}), '0');
});

const UA = 'Mozilla/5.0 (iPhone) Safari/604.1';

test('source maps utm_source and referrer host to the fixed list', () => {
  assert.equal(sourceOf('', '', 'x.rs'), 'direct');
  assert.equal(sourceOf('', 'https://x.rs/a', 'x.rs'), 'direct');
  assert.equal(sourceOf('', 'https://www.google.com/search?q=secret', 'x.rs'), 'google');
  assert.equal(sourceOf('', 'https://www.google.rs/', 'x.rs'), 'google');
  assert.equal(sourceOf('', 'https://l.instagram.com/?u=1', 'x.rs'), 'instagram');
  assert.equal(sourceOf('', 'https://m.facebook.com/', 'x.rs'), 'facebook');
  assert.equal(sourceOf('', 'https://evil.example/', 'x.rs'), 'other');
  assert.equal(sourceOf('', 'not a url', 'x.rs'), 'other');
  assert.equal(sourceOf('?utm_source=TikTok', '', 'x.rs'), 'tiktok');
  assert.equal(sourceOf('?utm_source=viber', 'https://google.com/', 'x.rs'), 'viber');
  assert.equal(sourceOf('?utm_source=newsletter', '', 'x.rs'), 'other');
});

test('nothing is sent with GPC, DNT, admin, mock, webdriver or bots', () => {
  const ok = { nav: { userAgent: UA }, path: '/', search: '', hostname: 'gdm.rs' };
  assert.equal(disabled(ok), false);
  assert.equal(disabled({ ...ok, nav: { userAgent: UA, globalPrivacyControl: true } }), true);
  assert.equal(disabled({ ...ok, nav: { userAgent: UA, doNotTrack: '1' } }), true);
  assert.equal(disabled({ ...ok, path: '/admin/' }), true);
  assert.equal(disabled({ ...ok, search: '?mock=1', hostname: 'localhost' }), true);
  assert.equal(disabled({ ...ok, nav: { userAgent: UA, webdriver: true } }), true);
  assert.equal(disabled({ ...ok, nav: { userAgent: 'Googlebot/2.1' } }), true);
  assert.equal(disabled({ ...ok, nav: {} }), true);
});

test('stats.js stores nothing on the device', () => {
  const src = readFileSync(new URL('../js/stats.js', import.meta.url), 'utf8');
  assert.doesNotMatch(src, /localStorage|sessionStorage|document\.cookie|indexedDB/);
});

test('counts, hidden city counts and percentages', () => {
  const ev = { post_started: [{ dim: 'lost', n: 40, label: '40' }], post_step2: [{ dim: 'lost', n: 30, label: '30' }], city_picked: [{ dim: 'x', n: null, label: '<5' }] };
  assert.equal(count(ev, 'post_started', 'lost'), 40);
  assert.equal(count(ev, 'post_started', 'found'), 0);
  assert.equal(count(ev, 'city_picked', 'x'), null);
  assert.equal(countText(ev, 'city_picked', 'x'), '<5');
  assert.equal(percent(30, 40), '75%');
  assert.equal(percent(1, 0), '–');
  assert.equal(percent(null, 5), '–');
  const rows = stepRows(ev, ['post_started', 'post_step2'], { post_started: 'A', post_step2: 'B' }, 'lost');
  assert.deepEqual(rows.map((r) => r.pct), ['100%', '75%']);
});

test('sources are sorted with shares', () => {
  const rows = sourceRows({ source: [{ dim: 'google', n: 1 }, { dim: 'direct', n: 3 }] });
  assert.deepEqual(rows.map((r) => [r.label, r.pct]), [['Direktno', '75%'], ['Google', '25%']]);
});

test('chart bars scale to the largest day and flag restarts', () => {
  const bars = chartBars([{ day: '2026-12-01', visitors: 5, restarted: true }, { day: '2026-12-02', visitors: 10, restarted: false }], 100, 50);
  assert.equal(bars[1].h, 50);
  assert.equal(bars[0].h, 25);
  assert.equal(bars[0].restarted, true);
  assert.deepEqual(chartBars([], 100, 50), []);
});
