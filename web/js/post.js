// Post page (story 031): full page at #/p/{id}. Mobile: covers the screen. Desktop: left column, map stays visible.
// Shows no raw coordinates and never the microchip number (the API does not send it).
import { MAP } from './config.js';
import { track } from './stats.js';
import { reportPost } from './api.js';
import { manageButton } from './postform.js';
import { messageForm } from './messages.js';
import { photoNode, relTime, distanceKm, fmtDistance } from './markers.js';
import { t, getLang, formatDate } from './i18n.js';
import { origin, areaName, cityList, loadCities } from './location.js';
import { attachSmallLabels } from './basemap.js';
import { shareUrl, posterHref, openPosterRoute } from './router.js';

const SVG = 'http://www.w3.org/2000/svg';
const ICONS = {
  back: '<path d="m15 18-6-6 6-6"/>',
  share: '<path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><path d="m16 6-4-4-4 4"/><path d="M12 2v13"/>',
  check: '<path d="M20 6 9 17l-5-5"/>',
  pin: '<path d="M20 10c0 6-8 12-8 12s-8-6-8-12a8 8 0 0 1 16 0Z"/><circle cx="12" cy="10" r="3"/>',
};
const icon = (name) => {
  const s = document.createElementNS(SVG, 'svg');
  s.setAttribute('viewBox', '0 0 24 24');
  s.setAttribute('class', 'icon');
  s.setAttribute('aria-hidden', 'true');
  s.setAttribute('fill', 'none');
  s.setAttribute('stroke', 'currentColor');
  s.setAttribute('stroke-width', '2');
  s.setAttribute('stroke-linecap', 'round');
  s.setAttribute('stroke-linejoin', 'round');
  s.innerHTML = ICONS[name];
  return s;
};
const el = (tag, props = {}, ...kids) => {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids.filter((k) => k != null));
  return e;
};
const iconBtn = (cls, name, labelKey) => {
  const b = el('button', { type: 'button', className: `pp-btn ${cls}` }, icon(name));
  b.setAttribute('aria-label', t(labelKey));
  return b;
};
const isMobile = () => /Android|iPhone|iPad|iPod/i.test(navigator.userAgent);
const SEX = { male: 'sub.male', female: 'sub.female' };

const photoAlt = (p) => t('photo.alt', { kind: t('kind.' + p.kind), species: t('species.' + p.species), date: formatDate(p.last_seen_at) });

// Full-width scroll-snap strip: touch swipe is native; arrows for pointer and keyboard; "1 / 4" counter.
function hero(p) {
  const list = p.photos ?? [];
  const n = list.length;
  const wrap = el('div', { className: 'pp-hero' });
  if (!n) {
    const none = photoNode(p, 'pp-nophoto');
    none.setAttribute('role', 'img');
    none.setAttribute('aria-label', t('no_photo'));
    wrap.append(none);
    return wrap;
  }
  const strip = el('div', { className: 'pp-photos', tabIndex: 0 },
    ...list.map((ph, i) => el('img', { src: ph.url, alt: `${photoAlt(p)} (${i + 1}/${n})`, loading: i ? 'lazy' : 'eager', draggable: false })));
  strip.setAttribute('role', 'region');
  strip.setAttribute('aria-label', t('gallery.label'));
  wrap.append(strip);
  if (n < 2) return wrap;
  const counter = el('span', { className: 'pp-counter', textContent: `1 / ${n}` });
  const index = () => Math.min(n - 1, Math.max(0, Math.round(strip.scrollLeft / (strip.clientWidth || 1))));
  strip.addEventListener('scroll', () => { counter.textContent = `${index() + 1} / ${n}`; }, { passive: true });
  const go = (d) => strip.scrollTo({ left: (index() + d) * strip.clientWidth, behavior: 'smooth' });
  strip.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowRight') { e.preventDefault(); go(1); } else if (e.key === 'ArrowLeft') { e.preventDefault(); go(-1); }
  });
  const nav = (cls, name, key, d) => {
    const b = iconBtn(`pp-nav ${cls}`, name, key);
    b.addEventListener('click', () => go(d));
    return b;
  };
  wrap.append(counter, nav('prev', 'back', 'gallery.prev', -1), nav('next', 'back', 'gallery.next', 1));
  return wrap;
}

// Non-interactive mini map with the (already ~100 m rounded) pin. Falls back to a plain block when there is no basemap/WebGL.
function miniMap(p, map) {
  const box = el('div', { className: 'pp-mini' });
  box.setAttribute('aria-hidden', 'true');
  const pt = p.last_seen_point;
  const pin = el('span', { className: `pin ${p.kind}` }, photoNode(p, 'pin-photo'));
  if (p.kind === 'found') pin.append(el('span', { className: 'pin-check' }, icon('check')));
  const wrap = el('div', { className: 'pin-wrap' }, pin);
  let mini = null;
  // start() must run after the box is in the page: a map created in a detached box has size 0 and centres the pin wrongly.
  const start = () => {
    try {
      if (!map || !globalThis.maplibregl) throw new Error('no map');
      const st = map.getStyle(); // the list's own pin source/layers are left out
      const style = { ...st, layers: st.layers.filter((l) => l.source !== 'posts'), sources: Object.fromEntries(Object.entries(st.sources).filter(([k]) => k !== 'posts')) };
      mini = new maplibregl.Map({
        container: box, style, center: [pt.lon, pt.lat], zoom: 14, interactive: false,
        attributionControl: { compact: true, customAttribution: MAP.attribution },
      });
      attachSmallLabels(mini, getLang);
      new maplibregl.Marker({ element: wrap, anchor: 'center' }).setLngLat([pt.lon, pt.lat]).addTo(mini);
    } catch {
      mini = null;
      box.classList.add('plain');
      box.replaceChildren(wrap);
    }
  };
  return { box, start, destroy: () => { try { mini?.remove(); } catch { /* already gone */ } } };
}

function shareMenu(p, url) {
  const title = `${t('kind.' + p.kind)}: ${p.name || t('species.' + p.species)}`;
  const text = encodeURIComponent(`${title} ${url}`);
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
  dlg.addEventListener('close', () => dlg.remove());
  dlg.append(el('h2', { id: 'sh-title' }, t('share.title')),
    ...(isMobile() ? [link(`viber://forward?text=${text}`, t('share.viber'))] : []),
    link(`https://wa.me/?text=${text}`, t('share.whatsapp')),
    link(`https://www.facebook.com/sharer/sharer.php?u=${encodeURIComponent(url)}`, t('share.facebook')),
    copy, status, el('div', { className: 'row' }, close));
  document.body.append(dlg);
  dlg.showModal();
}

async function share(p) {
  track('post_shared');
  const url = shareUrl(p.id);
  const title = `${t('kind.' + p.kind)}: ${p.name || t('species.' + p.species)}`;
  if (navigator.share) {
    try { await navigator.share({ title, url }); return; } catch (err) { if (err?.name === 'AbortError') return; }
  }
  shareMenu(p, url);
}

/**
 * ctx: { getMap(), find(id) -> post | Promise<post|undefined>, onClose() }.
 * Returns { open(id), hide() }. The page element is created once and re-rendered on open and on language change.
 */
export function initPostPage(ctx) {
  const page = el('section', { className: 'post-page', hidden: true, tabIndex: -1 });
  page.setAttribute('aria-label', t('post.page'));
  document.body.append(page);
  let current = null; // the post being shown
  let mini = null;
  let ticket = 0;

  const clear = () => { mini?.destroy(); mini = null; page.replaceChildren(); };

  function paint(p) {
    clear();
    const map = ctx.getMap();
    const back = iconBtn('pp-back', 'back', 'post.back');
    back.addEventListener('click', () => ctx.onClose());
    const shareBtn = iconBtn('pp-share', 'share', 'share.open');
    shareBtn.addEventListener('click', () => share(p));
    const top = el('div', { className: 'pp-top' }, back, shareBtn);

    const sub = [t('species.' + p.species), p.breed, SEX[p.sex] ? t(SEX[p.sex]) : ''].filter(Boolean).join(' · ');
    const heading = el('h2', { className: 'pp-name', tabIndex: -1 }, p.name || t('unnamed'));
    const head = el('div', { className: 'pp-head' },
      el('span', { className: `tag ${p.kind}` }, t('kind.' + p.kind)), heading,
      el('p', { className: 'pp-sub' }, sub),
      el('p', { className: 'pp-chipped' }, `${t('chipped')}: ${t('chipped.' + (p.chipped ?? 'unknown'))}`));

    // "Last seen" card: area name is the nearest city, never coordinates.
    const pt = p.last_seen_point;
    const area = areaName(pt, cityList(), getLang()) || t('post.area_unknown');
    const from = origin();
    const when = [relTime(p.last_seen_at, getLang()), from ? fmtDistance(distanceKm(from, pt), getLang()) : ''].filter(Boolean).join(' · ');
    mini = miniMap(p, map);
    const card = el('section', { className: 'pp-card' }, mini.box,
      el('div', { className: 'pp-card-text' },
        el('h3', {}, t('post.last_seen_title')),
        el('p', { className: 'pp-area' }, icon('pin'), area),
        el('p', { className: 'pp-when' }, when)));

    const facts = [['neutered', p.neutered], ['goes_outside', p.goes_outside]].filter(([, v]) => v === 'yes' || v === 'no');
    const dl = facts.length ? el('dl', { className: 'pp-facts' }, ...facts.flatMap(([k, v]) => [el('dt', {}, t(k)), el('dd', {}, t(v))])) : null;
    const desc = p.description ? el('section', { className: 'pp-desc' }, el('h3', {}, t('description')), el('p', {}, p.description)) : null;

    // Messages: the existing finder form, revealed by the bottom bar.
    const msg = el('div', { className: 'pp-msg', id: 'pp-msg', hidden: true }, messageForm(p));
    const reason = el('textarea', { rows: 3, maxLength: 500, id: 'r-reason' });
    const note = el('p', { role: 'status' });
    const form = el('form', { hidden: true }, el('label', { htmlFor: 'r-reason' }, t('report.reason')), reason,
      el('div', { className: 'row' }, el('button', { type: 'submit' }, t('report.send'))), note);
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      if (!reason.value.trim()) return;
      try { await reportPost(p.id, reason.value.trim()); note.textContent = t('report.thanks'); } catch { note.textContent = t('report.error'); }
    });
    const reportBtn = el('button', { type: 'button', className: 'pp-link' }, t('report'));
    reportBtn.addEventListener('click', () => { form.hidden = false; reason.focus(); });
    const more = el('div', { className: 'row pp-more' }, reportBtn, manageButton(p.id));

    // Bottom bar
    const saw = el('button', { type: 'button', className: 'primary pp-saw' }, t('post.saw'));
    saw.setAttribute('aria-controls', 'pp-msg');
    saw.setAttribute('aria-expanded', 'false');
    saw.addEventListener('click', () => {
      msg.hidden = !msg.hidden;
      saw.setAttribute('aria-expanded', String(!msg.hidden));
      if (!msg.hidden) { msg.scrollIntoView({ block: 'center', behavior: 'smooth' }); msg.querySelector('textarea')?.focus({ preventScroll: true }); }
    });
    const bar = el('div', { className: 'pp-bar' });
    const buttons = el('div', { className: 'pp-bar-row' }, saw);
    if (p.contact) {
      const out = el('p', { className: 'pp-contact', id: 'pp-contact', hidden: true, tabIndex: -1 }, p.contact);
      const cb = el('button', { type: 'button', className: 'pp-contact-btn' }, t('contact.show'));
      cb.setAttribute('aria-controls', 'pp-contact');
      cb.addEventListener('click', () => { out.hidden = false; cb.hidden = true; out.focus(); });
      bar.append(out);
      buttons.append(cb);
    }
    // Real link (works without JS handlers, e.g. open in new tab); a plain click adds one history entry so back returns here.
    const posterLink = el('a', { className: 'pp-poster', href: posterHref(p.id) }, t('post.poster'));
    posterLink.addEventListener('click', (e) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      openPosterRoute(p.id);
    });
    buttons.append(posterLink);
    bar.append(buttons);

    page.append(el('div', { className: 'pp-scroll' }, top, hero(p),
      el('div', { className: 'pp-body' }, head, card, dl, desc, msg, more, form)), bar);
    page.hidden = false;
    page.setAttribute('aria-label', t('post.page'));
    mini.start();
    return heading;
  }

  async function open(id) {
    const mine = ++ticket;
    page.hidden = false;
    let p;
    try { p = await ctx.find(id); } catch { p = null; }
    await loadCities();
    if (mine !== ticket) return null;
    if (!p) {
      clear();
      const back = el('button', { type: 'button' }, t('post.back'));
      back.addEventListener('click', () => ctx.onClose());
      page.append(el('div', { className: 'pp-gone' }, el('p', { role: 'alert' }, t('post.gone')), back));
      return null;
    }
    current = p;
    paint(p).focus({ preventScroll: true });
    return p;
  }

  function hide() {
    ticket++;
    current = null;
    clear();
    page.hidden = true;
  }

  document.addEventListener('langchange', () => { if (current && !page.hidden) paint(current); });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && !page.hidden && !document.body.classList.contains('poster-open') && !document.querySelector('dialog[open]')) ctx.onClose();
  });
  return { open, hide };
}
