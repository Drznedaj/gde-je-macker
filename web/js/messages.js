// Private messages (ADR 0003): finder form, owner inbox in the manage view, owner Web Push opt-in.
// The manage token is only sent in the X-Manage-Token header by api.js.
import { VAPID_PUBLIC_KEY } from './config.js';
import { MOCK, ApiError, sendMessage, listMessages, deleteMessage, reportMessage, setOwnerPush, clearOwnerPush } from './api.js';
import { t, getLang } from './i18n.js';

const el = (tag, props = {}, ...kids) => {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids.filter((k) => k != null));
  return e;
};
export const MESSAGE_MAX = 500;
const PUSH_KEY = 'gjm.push'; // post ids with notifications on (device only)
const pushOn = () => { try { return JSON.parse(localStorage.getItem(PUSH_KEY)) ?? []; } catch { return []; } };
const setPushOn = (id, on) => {
  const s = new Set(pushOn());
  if (on) s.add(id); else s.delete(id);
  localStorage.setItem(PUSH_KEY, JSON.stringify([...s]));
};
const locale = () => (getLang() === 'en' ? 'en-GB' : getLang() === 'sr-Cyrl' ? 'sr-Cyrl-RS' : 'sr-Latn-RS');
const fmtTime = (iso) => new Date(iso).toLocaleString(locale(), { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

/** "Show contact" button + revealed value. Returns a node, or null when the post has no contact. */
export function contactBlock(p, uid) {
  if (!p.contact) return null;
  const out = el('span', { id: `${uid}-contact`, hidden: true, tabIndex: -1 }, p.contact);
  const btn = el('button', { type: 'button' }, t('contact.show'));
  btn.setAttribute('aria-controls', out.id);
  btn.addEventListener('click', () => {
    out.hidden = false;
    btn.hidden = true;
    out.focus();
  });
  return el('span', {}, btn, out);
}

/** Finder form: "Message the owner". */
export function messageForm(p) {
  const id = `m-${p.id.slice(-4)}`;
  const area = el('textarea', { id: `${id}-body`, rows: 4, maxLength: MESSAGE_MAX, required: true });
  area.setAttribute('aria-describedby', `${id}-note ${id}-count`);
  const count = el('small', { id: `${id}-count`, className: 'counter' });
  const upd = () => { count.textContent = t('msg.counter', { n: area.value.length, max: MESSAGE_MAX }); };
  upd();
  area.addEventListener('input', upd);
  const status = el('p', { role: 'status', className: 'msg-status' });
  const send = el('button', { type: 'submit', className: 'primary' }, t('msg.send'));
  // Chip claim check: found posts only. The reply never says whether the number matched.
  const chip = p.kind === 'found' ? el('input', { id: `${id}-chip`, inputMode: 'numeric', autocomplete: 'off', maxLength: 30 }) : null;
  if (chip) chip.setAttribute('aria-describedby', `${id}-chip-note`);
  const form = el('form', { className: 'msg-form' },
    el('h3', {}, t('msg.title')),
    el('label', { htmlFor: area.id }, t('msg.label')), area,
    count,
    el('small', { id: `${id}-note` }, t('msg.note')),
    chip ? el('label', { htmlFor: chip.id }, t('msg.chip_label')) : null, chip,
    chip ? el('small', { id: `${id}-chip-note` }, t('msg.chip_note')) : null,
    el('div', { className: 'row' }, send), status);
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const body = area.value.trim();
    if (!body || body.length > MESSAGE_MAX) { status.className = 'msg-status err'; status.textContent = t('msg.err_422'); return; }
    const num = chip ? chip.value.replace(/\s+/g, '') : '';
    if (num && !/^\d{15}$/.test(num)) { status.className = 'msg-status err'; status.textContent = t('msg.err_chip_422'); return; }
    send.disabled = true;
    try {
      await sendMessage(p.id, body, num || undefined);
      area.value = '';
      if (chip) chip.value = '';
      upd();
      status.className = 'msg-status ok';
      status.textContent = t('msg.sent');
    } catch (err) {
      const s = err instanceof ApiError ? err.status : 0;
      status.className = 'msg-status err';
      status.textContent = t(s === 422 ? (num ? 'msg.err_chip_422' : 'msg.err_422') : s === 429 ? (num ? 'msg.err_chip_429' : 'msg.err_429') : s === 404 ? 'msg.err_404' : 'msg.err_generic');
    } finally { send.disabled = false; }
  });
  return form;
}

// ---- owner side ----
const b64ToBytes = (s) => {
  const raw = atob(s.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(s.length / 4) * 4, '='));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
};
const bytesToB64 = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');

/** Mock-only: `&push=1` pretends push works so the opt-in flow can be exercised without a browser push service. */
const mockPush = MOCK && new URLSearchParams(location.search).get('push') === '1';
const pushSupported = () => mockPush || (!!VAPID_PUBLIC_KEY && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window);

async function subscribe() {
  if (mockPush) return { transport: 'webpush', endpoint: 'https://push.example/mock', p256dh: 'mock', auth: 'mock' };
  if (await Notification.requestPermission() !== 'granted') throw new Error('denied');
  const reg = await navigator.serviceWorker.register(`sw.js?lang=${encodeURIComponent(getLang())}`);
  await navigator.serviceWorker.ready;
  const sub = (await reg.pushManager.getSubscription())
    ?? await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64ToBytes(VAPID_PUBLIC_KEY) });
  return { transport: 'webpush', endpoint: sub.endpoint, p256dh: bytesToB64(sub.getKey('p256dh')), auth: bytesToB64(sub.getKey('auth')) };
}

async function unsubscribe() {
  if (mockPush) return;
  const reg = await navigator.serviceWorker.getRegistration();
  await (await reg?.pushManager.getSubscription())?.unsubscribe();
}

/** Inbox + notification toggle for the manage dialog. `onBadToken` is called on 401. */
export function ownerInbox(postId, token, onBadToken) {
  const list = el('ul', { className: 'msgs' });
  const status = el('p', { role: 'status' });
  const note = el('p', {});
  const toggle = el('button', { type: 'button' });
  const root = el('section', { className: 'inbox' },
    el('h3', {}, t('inbox.title')), list, status, note, toggle);

  const fail = (err, key = 'msg.err_generic') => {
    if (err instanceof ApiError && err.status === 401) { onBadToken(); return; }
    status.textContent = t(key);
  };
  const renderNote = () => {
    const on = pushSupported() && pushOn().includes(postId);
    note.textContent = on ? t('push.on') : `${pushSupported() ? t('push.off') : t('push.unavailable')} ${t('push.check_back')}`;
    toggle.hidden = !pushSupported();
    toggle.textContent = on ? t('push.disable') : t('push.enable');
  };
  const render = (msgs) => {
    if (!msgs.length) { list.replaceChildren(el('li', { className: 'empty' }, t('inbox.empty'))); return; }
    list.replaceChildren(...msgs.map((m) => {
      const del = el('button', { type: 'button' }, t('msg.delete'));
      del.setAttribute('aria-label', t('msg.delete_n', { time: fmtTime(m.created_at) }));
      del.addEventListener('click', async () => {
        if (!confirm(t('msg.delete_confirm'))) return;
        try { await deleteMessage(postId, m.id, token); render(msgs.filter((x) => x.id !== m.id)); status.textContent = t('msg.deleted'); }
        catch (err) { fail(err, 'msg.err_delete'); }
      });
      const rep = el('button', { type: 'button', className: 'report' }, t('msg.report'));
      rep.setAttribute('aria-label', t('msg.report_n', { time: fmtTime(m.created_at) }));
      rep.addEventListener('click', async () => {
        if (!confirm(t('msg.report_confirm'))) return;
        try { await reportMessage(postId, m.id, token); render(msgs.filter((x) => x.id !== m.id)); status.textContent = t('msg.reported'); }
        catch (err) { fail(err, 'msg.err_report'); }
      });
      return el('li', { className: m.read_at ? '' : 'unread' },
        el('small', {}, fmtTime(m.created_at), m.read_at ? '' : ` · ${t('msg.new')}`),
        m.chip_verified ? el('p', { className: 'chip-verified' }, el('b', {}, t('chip.verified'))) : null,
        el('p', {}, m.body), el('div', { className: 'row' }, del, rep));
    }));
  };
  toggle.addEventListener('click', async () => {
    toggle.disabled = true;
    try {
      if (pushOn().includes(postId)) {
        await clearOwnerPush(postId, token); // only this post's registration
        setPushOn(postId, false);
        if (!pushOn().length) await unsubscribe(); // browser subscription stays while another post uses it
        status.textContent = t('push.disabled');
      }
      else { await setOwnerPush(postId, token, await subscribe()); setPushOn(postId, true); status.textContent = t('push.enabled'); }
    } catch (err) {
      if (err instanceof ApiError) fail(err, 'push.err');
      else status.textContent = t(globalThis.Notification?.permission === 'denied' ? 'push.denied' : 'push.err');
    } finally { toggle.disabled = false; renderNote(); }
  });
  renderNote();
  listMessages(postId, token).then(render, (err) => { list.replaceChildren(); fail(err, 'inbox.err'); });
  return root;
}
