// Story 077: detect the built-in browser of Instagram, Facebook/Messenger, TikTok (and Android WebViews).
// Pure functions only, so they can be unit-tested in node. No network, no storage.

/**
 * @param {string} ua navigator.userAgent
 * @param {boolean} [standalone] true when the site runs from the Home Screen (never a built-in browser)
 * @returns {{app: string, os: 'ios'|'android'|'other'} | null}
 */
export function detectInApp(ua, standalone = false) {
  if (standalone || typeof ua !== 'string' || !ua) return null;
  const os = /Android/i.test(ua) ? 'android' : /iPhone|iPad|iPod/.test(ua) ? 'ios' : 'other';
  let app = null;
  if (/\bInstagram\b/.test(ua)) app = 'instagram';
  else if (/musical_ly|Bytedance|\bTikTok/i.test(ua)) app = 'tiktok';
  else if (/\bFBAN\/|\bFBAV\/|\bFB_IAB\b|\bFBIOS\b/.test(ua)) app = 'facebook';
  else if (/\bMessenger\b|\bMessengerLite\b|\bFBMD\//.test(ua)) app = 'facebook';
  else if (os === 'android' && /; wv\)/.test(ua)) app = 'webview';
  return app ? { app, os } : null;
}

/** Page URL for another browser: same path, query (so utm_source stays) and post/language; never a manage token. */
export function externalPageUrl(origin, pathname, search, hash, lang) {
  const q = new URLSearchParams(search);
  q.delete('inapp');
  if (lang) q.set('lang', lang);
  const qs = q.toString();
  const h = /^#\/p\/[^/]+(\/plakat)?$/.test(hash || '') ? hash : ''; // only a post route; #manage=... is dropped
  return `${origin}${pathname}${qs ? `?${qs}` : ''}${h}`;
}

/** Android `intent:` link that opens the page in the default browser, falling back to the https page. */
export function androidIntentUrl(httpsUrl) {
  const u = new URL(httpsUrl);
  // An intent URI cannot carry a #fragment, so the post travels as ?p=<id>; the router turns it back into #/p/<id>.
  const post = /^#\/p\/([^/]+)$/.exec(u.hash);
  if (post) {
    try { u.searchParams.set('p', decodeURIComponent(post[1])); } catch { /* malformed %-escape: plain page URL, no post id */ }
  }
  const rest = `${u.host}${u.pathname}${u.search}`;
  return `intent://${rest}#Intent;scheme=${u.protocol.replace(':', '')};action=android.intent.action.VIEW;S.browser_fallback_url=${encodeURIComponent(httpsUrl)};end`;
}
