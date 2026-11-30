// Minimal service worker: shows a generic notification for owner message pushes (the push carries no text).
const TEXT = {
  en: ['Gde je Mačker', 'New message about your post'],
  'sr-Latn': ['Gde je Mačker', 'Nova poruka o vašem oglasu'],
  'sr-Cyrl': ['Где је Мачкер', 'Нова порука о вашем огласу'],
};
self.addEventListener('push', (e) => {
  const lang = new URL(self.location).searchParams.get('lang');
  const [title, body] = TEXT[lang] ?? TEXT['sr-Latn'];
  e.waitUntil(self.registration.showNotification(title, { body, tag: 'owner-message' }));
});
self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  e.waitUntil(self.clients.openWindow(self.registration.scope));
});
