// Web Push for the browser tests (Chromium only).
// Headless Chrome cannot register with a real push service, so only PushManager.subscribe is replaced in the page: it
// hands out a subscription we made here (a P-256 key pair and an auth secret, endpoint on the allowed host fcm.googleapis.com).
// The server then really encrypts and sends to that endpoint, which its test build routes to the fake push service,
// where we read the message, decrypt it with our key, and deliver it to the REAL service worker over the DevTools protocol.
import crypto from 'node:crypto';
import { pushes } from './api.mjs';
import { expect, env } from './test.mjs';

const b64u = (buf) => Buffer.from(buf).toString('base64url');

export function newSubscription(tag = Math.random().toString(36).slice(2, 10)) {
  const ecdh = crypto.createECDH('prime256v1');
  ecdh.generateKeys();
  const auth = crypto.randomBytes(16);
  const path = `/fcm/send/e2e-${tag}`;
  return { path, endpoint: `https://fcm.googleapis.com${path}`, p256dh: b64u(ecdh.getPublicKey()), auth: b64u(auth), ecdh, authBytes: auth };
}

/** What the server sends to /alerts/subscriptions and owner-push for this subscription. */
export const subBody = (s) => ({ transport: 'webpush', endpoint: s.endpoint, p256dh: s.p256dh, auth: s.auth });

/** Makes `PushManager.subscribe` / `getSubscription` in every page of this context return `s`. Grants notifications. */
export async function installFakePush(context, s) {
  await context.grantPermissions(['notifications'], { origin: env.base });
  await context.addInitScript((sub) => {
    const bytes = (b64) => Uint8Array.from(atob(b64.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0)).buffer;
    const fake = {
      endpoint: sub.endpoint,
      options: {},
      getKey: (n) => bytes(n === 'p256dh' ? sub.p256dh : sub.auth),
      toJSON: () => ({ endpoint: sub.endpoint, keys: { p256dh: sub.p256dh, auth: sub.auth } }),
      unsubscribe: async () => { window.__fakeSub = null; return true; },
    };
    window.__fakeSub = null;
    PushManager.prototype.subscribe = async function () { window.__fakeSub = fake; return fake; };
    PushManager.prototype.getSubscription = async function () { return window.__fakeSub; };
  }, { endpoint: s.endpoint, p256dh: s.p256dh, auth: s.auth });
}

/** RFC 8291 (aes128gcm) decryption of a message the server sent to subscription `s`. */
export function decrypt(s, bodyB64) {
  const body = Buffer.from(bodyB64, 'base64');
  const salt = body.subarray(0, 16);
  const idLen = body[20];
  const asPub = body.subarray(21, 21 + idLen);
  const cipher = body.subarray(21 + idLen);
  const secret = s.ecdh.computeSecret(asPub);
  const uaPub = s.ecdh.getPublicKey();
  const info = Buffer.concat([Buffer.from('WebPush: info\0'), uaPub, asPub]);
  const prk = Buffer.from(crypto.hkdfSync('sha256', secret, s.authBytes, info, 32));
  const cek = Buffer.from(crypto.hkdfSync('sha256', prk, salt, Buffer.from('Content-Encoding: aes128gcm\0'), 16));
  const nonce = Buffer.from(crypto.hkdfSync('sha256', prk, salt, Buffer.from('Content-Encoding: nonce\0'), 12));
  const d = crypto.createDecipheriv('aes-128-gcm', cek, nonce);
  d.setAuthTag(cipher.subarray(cipher.length - 16));
  const plain = Buffer.concat([d.update(cipher.subarray(0, cipher.length - 16)), d.final()]);
  let end = plain.length - 1;
  while (end > 0 && plain[end] === 0) end--; // padding: the delimiter 0x02, then zeros
  return plain.subarray(0, end).toString('utf8');
}

/** The messages the fake push service got for subscription `s`, decrypted (oldest first). */
export async function received(request, s) {
  const all = (await pushes(request)).filter((p) => p.path === s.path);
  return all.map((p) => ({ ...p, text: decrypt(s, p.body) }));
}

/** Waits until `n` messages for `s` have arrived, and returns them. */
export async function waitForPushes(request, s, n, timeout = 30_000) {
  let got = [];
  await expect.poll(async () => (got = await received(request, s)).length, { timeout, message: `expected ${n} push message(s)` }).toBeGreaterThanOrEqual(n);
  return got;
}

/** Hands a push message to the page's real service worker (DevTools protocol), as the push service would. */
export async function deliverToServiceWorker(context, page, text) {
  const cdp = await context.newCDPSession(page);
  const regs = new Map();
  cdp.on('ServiceWorker.workerRegistrationUpdated', ({ registrations }) => { for (const r of registrations) regs.set(r.registrationId, r); });
  await cdp.send('ServiceWorker.enable');
  await expect.poll(() => regs.size, { timeout: 10_000, message: 'no service worker registration' }).toBeGreaterThan(0);
  const origin = new URL(env.base).origin;
  const [registrationId] = [...regs.keys()];
  const deliver = () => cdp.send('ServiceWorker.deliverPushMessage', { origin, registrationId, data: text });
  await deliver();
  cdp.redeliver = deliver; // a service worker that was still starting may drop the first one (seen once on a slow CI machine)
  return cdp;
}

/** The notifications the service worker is showing: [{title, body, tag}]. */
export async function shownNotifications(page) {
  return page.evaluate(async () => {
    const reg = await navigator.serviceWorker.ready;
    return (await reg.getNotifications()).map((n) => ({ title: n.title, body: n.body, tag: n.tag }));
  });
}
