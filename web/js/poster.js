// Printable A4 poster (story 033) at #/p/{id}/plakat.
// The QR code holds the public post URL only (shareUrl: origin + path + #/p/{id}); never a manage token or query string.
// Contact is printed only when the post itself shows one. All drawing happens on the device: no QR web service.
import qrcode from '../vendor/qrcode/qrcode.mjs';
import { BRAND } from './config.js';
import { glyph, placeIndex } from './markers.js';
import { areaName, cityList, loadCities } from './location.js';
import { t, getLang, formatDate } from './i18n.js';
import { shareUrl } from './router.js';

const SVG = 'http://www.w3.org/2000/svg';
const el = (tag, props = {}, ...kids) => {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids.filter((k) => k != null));
  return e;
};

// Headline by status and species only (dogs "pas", cats "mačka" whatever the sex; the sex goes in the details line).
export function headline(p) {
  const base = `poster.h.${p.kind}.${p.species}`;
  for (const k of [base, `poster.h.${p.kind}`]) {
    const s = t(k);
    if (s !== k) return s;
  }
  return t('kind.' + p.kind);
}

/** SVG QR code (black on white, 4 module quiet zone) for `text`. */
export function qrSvg(text) {
  const qr = qrcode(0, 'M');
  qr.addData(text);
  qr.make();
  const n = qr.getModuleCount();
  const q = 4;
  let d = '';
  for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) if (qr.isDark(r, c)) d += `M${c + q} ${r + q}h1v1h-1z`;
  const s = document.createElementNS(SVG, 'svg');
  s.setAttribute('viewBox', `0 0 ${n + 2 * q} ${n + 2 * q}`);
  s.setAttribute('class', 'poster-qr');
  s.setAttribute('shape-rendering', 'crispEdges');
  s.setAttribute('role', 'img');
  s.setAttribute('aria-label', t('poster.qr_label'));
  s.innerHTML = `<rect width="100%" height="100%" fill="#FFFFFF"/><path d="${d}" fill="#000000"/>`;
  return s;
}

function photo(p) {
  const box = el('div', { className: 'poster-photo' });
  const url = p.photos?.[0]?.url;
  const fallback = () => {
    box.classList.add('none');
    const g = glyph(p.species);
    g.setAttribute('class', 'poster-glyph');
    box.replaceChildren(g);
  };
  if (!url) { fallback(); return box; }
  const img = el('img', { alt: '', loading: 'eager', draggable: false });
  img.addEventListener('error', fallback, { once: true });
  img.src = url;
  box.append(img);
  return box;
}

/** ctx: { getMap(), find(id) -> post | Promise<post|undefined>, onClose(id) }. Returns { open(id), hide() }. */
export function initPoster(ctx) {
  let css = null;
  const ensureCss = () => {
    if (css) return;
    css = el('link', { rel: 'stylesheet', href: new URL('../css/print.css', import.meta.url).href });
    css.addEventListener('load', () => fit());
    document.head.append(css);
  };
  const page = el('section', { className: 'poster-page', hidden: true, tabIndex: -1 });
  document.body.append(page);
  let current = null;
  let ticket = 0;
  let sheet = null;

  // On a phone the A4 sheet (794 px) is scaled down to the screen; print resets it (see print.css).
  const fit = () => {
    if (!sheet || page.hidden) return;
    sheet.style.zoom = String(Math.min(1, (page.clientWidth - 24) / 794));
  };
  window.addEventListener('resize', fit);
  // Also re-fit when the container itself changes size (stylesheet applying late, rotation); disconnected in hide().
  const ro = typeof ResizeObserver === 'function' ? new ResizeObserver(() => fit()) : null;

  function paint(p) {
    const lost = p.kind === 'lost';
    const map = ctx.getMap();
    const area = areaName(p.last_seen_point, cityList(), map ? placeIndex(map, getLang()) : [], getLang()) || t('post.area_unknown');
    const url = shareUrl(p.id);

    const back = el('button', { type: 'button', className: 'poster-back' }, t('poster.back'));
    back.addEventListener('click', () => ctx.onClose(p.id));
    const print = el('button', { type: 'button', className: 'poster-print primary' }, t('poster.print'));
    print.addEventListener('click', () => window.print());
    const bar = el('div', { className: 'poster-bar' }, back, print);

    const h = el('h2', { className: `poster-h ${p.kind}`, tabIndex: -1 }, headline(p));
    const sexWord = p.sex === 'male' || p.sex === 'female' ? t('poster.sex.' + p.sex) : null;
    const sub = [t('species.' + p.species), p.breed, sexWord].filter(Boolean).join(' · ');
    const body = el('div', { className: 'poster-info' },
      p.name ? el('p', { className: 'poster-name' }, p.name) : null,
      sub ? el('p', { className: 'poster-sub' }, sub) : null,
      el('p', { className: 'poster-where' },
        el('span', { className: 'poster-k' }, t(lost ? 'poster.where_lost' : 'poster.where_found')),
        ` ${area}, ${formatDate(p.last_seen_at)}`),
      p.description ? el('p', { className: 'poster-desc' }, p.description) : null);

    const contact = p.contact
      ? el('div', { className: 'poster-contact' }, el('span', { className: 'poster-k' }, t('poster.contact')), el('strong', {}, p.contact))
      : null;
    const scan = el('div', { className: 'poster-scan' }, qrSvg(url), el('p', {}, t('poster.scan')));
    const name = BRAND.appName[getLang()] ?? BRAND.appName.en;

    sheet = el('article', { className: 'poster-sheet' }, h, photo(p), body,
      el('div', { className: 'poster-bottom' }, contact ?? el('div'), scan),
      el('p', { className: 'poster-foot' }, `${name} · ${t('poster.foot')}`));
    page.replaceChildren(bar, el('div', { className: 'poster-stage' }, sheet));
    page.hidden = false;
    document.body.classList.add('poster-open');
    document.title = `${headline(p)}${p.name ? ' ' + p.name : ''}`;
    fit();
    ro?.disconnect();
    ro?.observe(page);
    return h;
  }

  async function open(id) {
    ensureCss();
    const mine = ++ticket;
    let p;
    try { p = await ctx.find(id); } catch { p = null; }
    await loadCities();
    if (mine !== ticket) return;
    if (!p) { ctx.onClose(id); return; }
    current = p;
    paint(p).focus({ preventScroll: true });
  }

  function hide() {
    ticket++;
    if (page.hidden) return;
    current = null;
    sheet = null;
    ro?.disconnect();
    page.hidden = true;
    page.replaceChildren();
    document.body.classList.remove('poster-open');
    document.title = BRAND.appName[getLang()] ?? BRAND.appName.en;
  }

  document.addEventListener('langchange', () => { if (current && !page.hidden) paint(current); });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && !page.hidden) { e.stopImmediatePropagation(); ctx.onClose(current?.id); }
  });
  return { open, hide, isOpen: () => !page.hidden };
}
