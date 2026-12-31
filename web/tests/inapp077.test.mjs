// Story 077: built-in browser detection and the links that leave it.
// User agent strings are the formats documented in public UA lists (user-agents.net, whatmyuseragent.com,
// Meta's FBAN/FBAV tokens, TikTok's musical_ly/BytedanceWebview tokens).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { detectInApp, externalPageUrl, androidIntentUrl } from '../js/inapp.js';

const IOS = 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148';
const AND = 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko)';
const AND_WV = 'Mozilla/5.0 (Linux; Android 14; Pixel 8; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/125.0.6422.165 Mobile Safari/537.36';

const IN = {
  'Instagram iOS': [`${IOS} Instagram 330.0.5.30.108 (iPhone14,5; iOS 17_5; en_US; en; scale=3.00; 1170x2532; 575021730)`, 'instagram', 'ios'],
  'Instagram Android': [`${AND_WV} Instagram 330.0.0.38.99 Android (34/14; 420dpi; 1080x2400; Google/google; Pixel 8; shiba; shiba; en_US; 575021730)`, 'instagram', 'android'],
  'Facebook iOS': [`${IOS} [FBAN/FBIOS;FBAV/450.0.0.38.108;FBBV/565107391;FBDV/iPhone14,5;FBMD/iPhone;FBSN/iOS;FBSV/17.5;FBSS/3;FBID/phone;FBLC/en_US;FBOP/5]`, 'facebook', 'ios'],
  'Facebook Android': [`${AND_WV} [FB_IAB/FB4A;FBAV/450.0.0.38.108;]`, 'facebook', 'android'],
  'Messenger iOS': [`${IOS} [FBAN/MessengerForiOS;FBAV/440.0.0.30.113;FBBV/560000000;FBDV/iPhone14,5;FBMD/iPhone;FBSN/iOS;FBSV/17.5]`, 'facebook', 'ios'],
  'TikTok iOS': [`${IOS} musical_ly_34.0.0 JsSdk/2.0 NetType/WIFI Channel/App Store ByteLocale/en Region/US`, 'tiktok', 'ios'],
  'TikTok Android': [`${AND_WV} musical_ly_2023405030 JsSdk/1.0 NetType/WIFI Channel/googleplay AppName/musical_ly app_version/34.5.3 BytedanceWebview/d8a21c6`, 'tiktok', 'android'],
  'Android WebView': [AND_WV, 'webview', 'android'],
};
for (const [name, [ua, app, os]] of Object.entries(IN)) {
  test(`detects ${name}`, () => assert.deepEqual(detectInApp(ua), { app, os }));
}

const NORMAL = {
  'Chrome Android': 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.6422.165 Mobile Safari/537.36',
  'Samsung Internet': 'Mozilla/5.0 (Linux; Android 14; SAMSUNG SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/24.0 Chrome/117.0.0.0 Mobile Safari/537.36',
  'Firefox Android': 'Mozilla/5.0 (Android 14; Mobile; rv:126.0) Gecko/126.0 Firefox/126.0',
  'Safari iOS': `${IOS} Version/17.5 Safari/604.1`,
  'Chrome iOS': `${IOS} CriOS/125.0.6422.80 Mobile/15E148 Safari/604.1`,
  'Firefox iOS': `${IOS} FxiOS/126.0 Mobile/15E148 Safari/605.1.15`,
  'Safari macOS': 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15',
  'Chrome desktop': 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36',
  'Android without wv': AND,
};
for (const [name, ua] of Object.entries(NORMAL)) {
  test(`never matches ${name}`, () => assert.equal(detectInApp(ua), null));
}

test('the site on the Home Screen is never a built-in browser', () => {
  assert.equal(detectInApp(IN['Instagram iOS'][0], true), null);
  assert.equal(detectInApp(AND_WV, true), null);
});

test('empty or odd input is not matched', () => {
  for (const v of ['', undefined, null, 42]) assert.equal(detectInApp(v), null);
});

test('external page url keeps utm_source, language and the post, never a token', () => {
  const u = externalPageUrl('https://gdejemacker.rs', '/', '?utm_source=instagram&inapp=ios', '#/p/abc-1', 'sr-Latn');
  assert.equal(u, 'https://gdejemacker.rs/?utm_source=instagram&lang=sr-Latn#/p/abc-1');
  const m = externalPageUrl('https://gdejemacker.rs', '/', '', '#manage=id.secret', 'en');
  assert.equal(m, 'https://gdejemacker.rs/?lang=en');
  assert.ok(!m.includes('secret'));
});

test('android intent link survives a malformed post id', () => {
  const https = 'https://gdejemacker.rs/?lang=en#/p/%E0';
  let i;
  assert.doesNotThrow(() => { i = androidIntentUrl(https); });
  assert.ok(i.startsWith('intent://gdejemacker.rs/?lang=en#Intent;'));
  assert.ok(!i.includes('&p='));
});

test('android intent link has an https fallback and carries the post as ?p=', () => {
  const https = 'https://gdejemacker.rs/?utm_source=instagram&lang=en#/p/abc-1';
  const i = androidIntentUrl(https);
  assert.ok(i.startsWith('intent://gdejemacker.rs/?utm_source=instagram&lang=en&p=abc-1#Intent;scheme=https;'));
  assert.ok(i.includes(`S.browser_fallback_url=${encodeURIComponent(https)}`));
  assert.ok(i.endsWith(';end'));
});
