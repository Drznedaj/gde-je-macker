// Non-modal bottom sheet with three snap states (peek, half, full) for phones.
// Moved by the grab button (click/Enter/arrows) or by dragging it. Phone Back collapses it.
// On wide screens the sheet is a plain column: no heights are set and the controls are hidden by CSS.
import { appHistory } from './history.js';
const STATES = ['peek', 'half', 'full'];
const FRACTION = { peek: 0.3, half: 0.55 };
const DRAG_PX = 5;

export function initSheet({ sheet, grab, closeBtn, actions, chrome, wide, onChange, peekNeed }) {
  let state = 'peek';
  let layer = null; // the history layer while the list is pulled up (phone only)
  let lastUp = 'half';

  const avail = () => window.innerHeight - actions.offsetHeight;
  // Story 114: the closed height follows the content when peekNeed() says so (at least 30%, at most 50% of the free height).
  const heightOf = (s) => {
    if (s === 'full') return avail() - chrome.offsetHeight - 8;
    const base = avail() * FRACTION[s];
    const need = s === 'peek' && peekNeed ? peekNeed() : 0;
    if (!(need > 0)) return base;
    let h = Math.min(avail() * 0.5, Math.max(base, need));
    // The panel's top edge stays at least 8px below the map's location button (never less than the normal 30%).
    const btn = document.querySelector('.maplibregl-ctrl-geolocate');
    if (btn) {
      const r = btn.getBoundingClientRect();
      if (r.height > 0) h = Math.min(h, avail() - r.bottom - 8);
    }
    return Math.max(base, h);
  };

  function paint(animate = true) {
    sheet.dataset.state = state;
    grab.setAttribute('aria-expanded', String(state !== 'peek'));
    closeBtn.hidden = state !== 'full';
    if (wide.matches) { sheet.style.height = ''; return; }
    sheet.style.transition = animate ? '' : 'none';
    sheet.style.height = `${Math.round(heightOf(state))}px`;
  }

  // Story 098: the pulled-up list is a layer of the one history owner (history.js): Back collapses it, Forward pulls it up again.
  function set(next, { fromPop = false } = {}) {
    if (!STATES.includes(next)) return;
    if (next !== 'peek' && !layer && !fromPop && !wide.matches) {
      const l = appHistory.open({
        onPop: () => { if (layer === l) layer = null; set('peek', { fromPop: true }); },
        onForward: () => { layer = l; set(lastUp, { fromPop: true }); return true; },
      });
      layer = l;
    }
    if (next !== 'peek') lastUp = next;
    if (next === 'peek' && layer && !fromPop) { const l = layer; layer = null; appHistory.close(l); }
    const changed = next !== state;
    state = next;
    paint();
    if (changed) onChange?.(state);
  }

  const cycle = (dir) => {
    const i = STATES.indexOf(state);
    if (dir === 0) set(STATES[(i + 1) % STATES.length]);
    else set(STATES[Math.min(2, Math.max(0, i + dir))]);
  };

  // Dragging the grab button. A press that barely moves is a click and is handled by the click event.
  let drag = null;
  let suppressClick = false;
  grab.addEventListener('pointerdown', (e) => {
    if (wide.matches || e.button > 0) return;
    drag = { y: e.clientY, h: sheet.offsetHeight, moved: false, id: e.pointerId };
    grab.setPointerCapture(e.pointerId);
  });
  grab.addEventListener('pointermove', (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    const dy = drag.y - e.clientY;
    if (!drag.moved && Math.abs(dy) < DRAG_PX) return;
    drag.moved = true;
    const h = Math.min(heightOf('full'), Math.max(heightOf('peek') * 0.7, drag.h + dy));
    sheet.style.transition = 'none';
    sheet.style.height = `${Math.round(h)}px`;
  });
  const end = (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    const d = drag;
    drag = null;
    if (!d.moved) return;
    suppressClick = true;
    setTimeout(() => { suppressClick = false; }, 0);
    const h = sheet.offsetHeight;
    const nearest = STATES.reduce((a, b) => (Math.abs(heightOf(b) - h) < Math.abs(heightOf(a) - h) ? b : a));
    if (nearest === state) paint(); else set(nearest);
  };
  grab.addEventListener('pointerup', end);
  grab.addEventListener('pointercancel', end);

  grab.addEventListener('click', () => { if (!suppressClick) cycle(0); });
  grab.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowUp') { e.preventDefault(); cycle(1); } else if (e.key === 'ArrowDown') { e.preventDefault(); cycle(-1); }
  });
  closeBtn.addEventListener('click', () => { set('peek'); grab.focus(); });

  window.addEventListener('resize', () => paint(false));
  wide.addEventListener('change', () => { if (wide.matches && layer) { const l = layer; layer = null; appHistory.close(l); } paint(false); });
  paint(false);

  return { set, refresh() { if (state === 'peek' && !drag) paint(); }, get state() { return state; } };
}
