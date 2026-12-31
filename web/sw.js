// Minimal service worker: shows a generic notification for owner message pushes (the push carries no text),
// and keeps the alerts registration alive when the browser rotates the push subscription.
const TEXT = {
  en: ['Gde je Mačker', 'New message about your post'],
  'sr-Latn': ['Gde je Mačker', 'Nova poruka o vašem oglasu'],
  'sr-Cyrl': ['Где је Мачкер', 'Нова порука о вашем огласу'],
};
// Story 056: alert pushes carry {type: 'alert', post_id, title}. The title comes from the server in the device's
// language; the body is this generic line (kept equal to i18n alerts.notif_body by a test).
const ALERT_BODY = {
  en: 'Tap to see the post.',
  'sr-Latn': 'Dodirnite da vidite oglas.',
  'sr-Cyrl': 'Додирните да видите оглас.',
};
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const pushData = (e) => { try { return e.data?.json() ?? null; } catch { return null; } };
self.addEventListener('push', (e) => {
  const lang = new URL(self.location).searchParams.get('lang');
  const d = pushData(e);
  if (d?.type === 'alert' && UUID.test(d.post_id ?? '') && typeof d.title === 'string' && d.title) {
    // One notification per post. Every push must show something (Safari revokes permission otherwise).
    e.waitUntil(self.registration.showNotification(d.title.slice(0, 120), {
      body: ALERT_BODY[lang] ?? ALERT_BODY['sr-Latn'],
      tag: `alert-${d.post_id}`,
      data: { postId: d.post_id },
    }));
    return;
  }
  const [title, body] = TEXT[lang] ?? TEXT['sr-Latn'];
  e.waitUntil(self.registration.showNotification(title, { body, tag: 'owner-message' }));
});
self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const id = e.notification.data?.postId;
  const url = self.registration.scope + (UUID.test(id ?? '') ? `#/p/${id}` : '');
  e.waitUntil((async () => {
    // Focus an open tab and send it to the post; otherwise open a new window.
    const open = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    const tab = open.find((c) => c.url.startsWith(self.registration.scope));
    if (tab) {
      try { await tab.focus(); await tab.navigate(url); return; } catch { /* fall through to a new window */ }
    }
    await self.clients.openWindow(url);
  })());
});

// Story 042, 094. The page mirrors {areas: [{cell, radius_m}], species, lang, key} (no pin, no label, no coordinates) to
// IndexedDB 'gjm'/'kv'/'alerts'. An older mirror {cell, ...} becomes one place of 2 km.
const API = '/api/v1';
const readAlerts = () => new Promise((ok) => {
  const r = indexedDB.open('gjm', 1);
  r.onupgradeneeded = () => r.result.createObjectStore('kv');
  r.onerror = () => ok(null);
  r.onsuccess = () => {
    const g = r.result.transaction('kv').objectStore('kv').get('alerts');
    g.onsuccess = () => ok(g.result ?? null);
    g.onerror = () => ok(null);
  };
});
const keyBytes = (s) => {
  const raw = atob(s.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(s.length / 4) * 4, '='));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
};
const post = (method, body) => fetch(`${API}/alerts/subscriptions`, { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

async function resubscribe(e) {
  const s = await readAlerts();
  const areas = Array.isArray(s?.areas) && s.areas.length ? s.areas.slice(0, 5) : s?.cell ? [{ cell: s.cell, radius_m: 2000 }] : [];
  if (!areas.length || !s.key) return; // alerts are off
  const sub = await self.registration.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: e.oldSubscription?.options?.applicationServerKey ?? keyBytes(s.key),
  });
  const j = sub.toJSON();
  const body = { transport: 'webpush', endpoint: j.endpoint, p256dh: j.keys.p256dh, auth: j.keys.auth, areas, lang: s.lang }; // all places every time: the list replaces the stored places
  if (s.species === 'dog' || s.species === 'cat') body.species_filter = [s.species];
  await post('POST', body);
  if (e.oldSubscription?.endpoint && e.oldSubscription.endpoint !== j.endpoint) await post('DELETE', { endpoint: e.oldSubscription.endpoint }).catch(() => {});
}
self.addEventListener('pushsubscriptionchange', (e) => e.waitUntil(resubscribe(e).catch(() => {})));
