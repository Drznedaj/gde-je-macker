// Story 088: sharing the PUBLIC link of a post (/p/{id}). Used by the post page, the "published" screen and the manage view.
// Never touches a manage token: the URL comes from the id only (router.shareUrl).
import { track } from './stats.js';
import { t } from './i18n.js';
import { trackDialog } from './history.js';
import { shareUrl } from './router.js';
import { moderationNoteKey, shareText } from './sharelink.js';

const el = (tag, props = {}, ...kids) => {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids.filter((k) => k != null));
  return e;
};
const isMobile = () => /Android|iPhone|iPad|iPod/i.test(navigator.userAgent);
const titleOf = (p) => `${t('kind.' + p.kind)}: ${p.name || t('species.' + p.species)}`;

function shareMenu(p, url) {
  const text = encodeURIComponent(shareText(titleOf(p), url));
  const dlg = el('dialog', { className: 'share-dlg' });
  dlg.setAttribute('aria-labelledby', 'sh-title');
  const link = (href, label) => el('a', { href, className: 'share-item', target: '_blank', rel: 'noopener noreferrer' }, label);
  const copy = el('button', { type: 'button', className: 'share-item' }, t('share.copy'));
  const status = el('p', { role: 'status', className: 'share-status' });
  copy.addEventListener('click', async () => {
    try { await navigator.clipboard.writeText(url); status.textContent = t('share.copied'); } catch {
      const tmp = el('input', { value: url, readOnly: true });
      dlg.append(tmp); tmp.select();
      status.textContent = document.execCommand?.('copy') ? t('share.copied') : t('share.copy_err');
      tmp.remove();
    }
  });
  const close = el('button', { type: 'button' }, t('close'));
  close.addEventListener('click', () => dlg.close());
  dlg.addEventListener('close', () => { if (!dlg.open) dlg.remove(); });
  dlg.append(el('h2', { id: 'sh-title' }, t('share.title')),
    ...(isMobile() ? [link(`viber://forward?text=${text}`, t('share.viber'))] : []),
    link(`https://wa.me/?text=${text}`, t('share.whatsapp')),
    link(`https://www.facebook.com/sharer/sharer.php?u=${encodeURIComponent(url)}`, t('share.facebook')),
    copy, status, el('div', { className: 'row' }, close));
  document.body.append(dlg);
  dlg.showModal();
  // Story 098: one history entry per tap; Forward shows the same menu again.
  trackDialog(dlg, { reopen: () => { if (!dlg.isConnected) document.body.append(dlg); dlg.showModal(); } });
}

/** System share sheet when there is one, otherwise the share menu. */
export async function sharePost(p) {
  track('post_shared');
  const url = shareUrl(p.id);
  if (navigator.share) {
    try { await navigator.share({ title: titleOf(p), url }); return; } catch (err) { if (err?.name === 'AbortError') return; }
  }
  shareMenu(p, url);
}

/**
 * "Share the post" block: heading, the public link (read-only), Share and Copy buttons, and a note while the post
 * waits for the check. `headingTag` keeps the heading level right inside a dialog or a page.
 */
export function shareBlock(p, headingTag = 'h3', { alwaysNote = false } = {}) {
  const url = shareUrl(p.id);
  const hid = `sb-${p.id}-h`;
  const input = el('input', { id: `sb-${p.id}-url`, readOnly: true, value: url });
  const status = el('p', { role: 'status', className: 'share-status' });
  const shareBtn = el('button', { type: 'button', className: 'primary' }, t('share.open'));
  shareBtn.addEventListener('click', () => sharePost(p));
  const copyBtn = el('button', { type: 'button' }, t('share.copy'));
  copyBtn.addEventListener('click', async () => {
    try { await navigator.clipboard.writeText(url); status.textContent = t('share.copied'); } catch {
      input.select();
      status.textContent = document.execCommand?.('copy') ? t('share.copied') : t('share.copy_err');
    }
  });
  const noteKey = alwaysNote ? 'share.after_check' : moderationNoteKey(p); // publish screen: always true, no API field needed
  const box = el('section', { className: 'share-block' },
    el(headingTag, { id: hid }, t('share.title')),
    el('label', { htmlFor: input.id }, t('share.public_link')), input,
    ...(noteKey ? [el('p', { className: 'share-note' }, t(noteKey))] : []),
    el('div', { className: 'row' }, shareBtn, copyBtn), status);
  box.setAttribute('aria-labelledby', hid);
  return box;
}
