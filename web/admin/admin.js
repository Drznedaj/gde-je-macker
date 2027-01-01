import { adminRequest, createTokenSource, createUndo, errorMessage, KIND, SPECIES, STAGE, VERDICT } from './logic.js';

import { mockEnabled, adminPhotoPath } from '../js/safe.js';
import { mountStats } from './stats.js';
import { appHistory } from '../js/history.js';

const MOCK = mockEnabled(location.search, location.hostname);
const API = '/api/v1/admin';
const KEY = 'gjm-admin-token';
const $ = (id) => document.getElementById(id);
const undo = createUndo();
const blobs = new Map(); // photo id -> blob URL
let mock = null;

const tokens = createTokenSource({
  read: () => sessionStorage.getItem(KEY),
  write: (t) => sessionStorage.setItem(KEY, t),
  clear: () => sessionStorage.removeItem(KEY),
  ask: () => prompt('Admin token'),
});

// No token (prompt cancelled) means no request, so nothing counts toward the server lockout.
async function api(method, path, body) {
  const res = await adminRequest(tokens, (t) => fetch(API + path, {
    method,
    headers: { 'X-Admin-Token': t, ...(body ? { 'Content-Type': 'application/json' } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  }));
  if (!res.ok) {
    const j = await res.json().catch(() => ({}));
    throw { status: res.status, code: typeof j.error === 'string' ? j.error : j.error?.code ?? j.code };
  }
  return res;
}

const setStatus = (t) => { $('status').textContent = t; };
const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
};
const fmt = (iso) => new Date(iso).toLocaleString('sr-Latn');

// Lazy photo loading: fetch with the token header only when the image scrolls into view.
const io = new IntersectionObserver((entries) => {
  for (const en of entries) {
    if (!en.isIntersecting) continue;
    io.unobserve(en.target);
    loadPhoto(en.target);
  }
}, { rootMargin: '200px' });

async function loadPhoto(img) {
  const { pid, url } = img.dataset;
  try {
    if (MOCK) { img.src = url; return; }
    if (!tokens.has()) { img.alt = 'Slika nije dostupna'; return; } // never prompt or send per photo
    const path = adminPhotoPath(url);
    if (!path) { img.alt = 'Slika nije dostupna'; return; }
    const res = await api('GET', path);
    const u = URL.createObjectURL(await res.blob());
    if (!img.isConnected) { URL.revokeObjectURL(u); return; }
    blobs.set(pid, u);
    img.src = u;
  } catch { img.alt = 'Slika nije dostupna'; }
}

function release(card) {
  for (const img of card.querySelectorAll('img[data-pid]')) {
    io.unobserve(img);
    const u = blobs.get(img.dataset.pid);
    if (u) { URL.revokeObjectURL(u); blobs.delete(img.dataset.pid); }
  }
}

function photos(list) {
  const box = el('div', 'photos');
  for (const p of list ?? []) {
    const img = el('img');
    img.alt = '';
    img.dataset.pid = p.id;
    img.dataset.url = p.url;
    box.append(img);
    io.observe(img);
  }
  return box;
}

function list(cls, items, fmtItem) {
  if (!items?.length) return null;
  const ul = el('ul', cls);
  for (const i of items) ul.append(el('li', null, fmtItem(i)));
  return ul;
}

function buttons(kind, item, card) {
  const row = el('div', 'actions');
  for (const [verdict, label, cls] of [['approve', 'Odobri', 'approve'], ['reject', 'Odbij', 'reject']]) {
    const b = el('button', cls, label);
    b.type = 'button';
    b.addEventListener('click', () => decide(kind, item.id, verdict, card));
    row.append(b);
  }
  return row;
}

function postCard(p) {
  const c = el('article', 'card');
  c.append(el('h3', null, `${KIND[p.kind] ?? p.kind}: ${SPECIES[p.species] ?? p.species}${p.name ? ' ' + p.name : ''}`));
  c.append(el('p', 'meta', fmt(p.created_at)));
  c.append(el('p', null, p.description));
  c.append(photos(p.photos));
  const r = list('reasons', p.reasons, (x) => `${STAGE[x.stage] ?? x.stage} (${VERDICT[x.verdict] ?? x.verdict}): ${x.reason}`);
  if (r) c.append(r);
  if (p.report_count) {
    c.append(el('span', 'badge', `Prijave: ${p.report_count}`));
    c.append(list('reports', p.reports, (x) => x.reason));
  }
  c.append(buttons('posts', p, c));
  return c;
}

function messageCard(m) {
  const c = el('article', 'card');
  c.append(el('p', 'meta', `Poruka za oglas ${m.post_id} · ${fmt(m.created_at)}`));
  c.append(el('p', null, m.body));
  c.append(buttons('messages', m, c));
  return c;
}

function fill(id, items, make, countId) {
  const box = $(id);
  for (const c of box.querySelectorAll('.card')) release(c);
  box.replaceChildren(...items.map(make));
  if (!items.length) box.append(el('p', 'empty', 'Nema stavki.'));
  recount();
}

// Section counts follow what is visible: a card hidden while its undo toast is open
// does not count, and it counts again if the decision is undone.
function recount() {
  for (const [id, countId] of [['posts', 'n-posts'], ['messages', 'n-messages'], ['waiting', 'n-waiting']]) {
    $(countId).textContent = `(${$(id).querySelectorAll('.card:not([hidden])').length})`;
  }
}

function showEmpty(box) {
  if (!box.querySelector('.card') && !box.querySelector('.empty')) box.append(el('p', 'empty', 'Nema stavki.'));
}

function toast(text, onUndo) {
  $('toast-text').textContent = text;
  $('toast').hidden = false;
  $('toast-undo').onclick = onUndo;
}

function decide(kind, id, verdict, card) {
  const key = `${kind}:${id}`;
  card.hidden = true;
  recount();
  toast(verdict === 'approve' ? 'Odobreno' : 'Odbijeno', () => {
    undo.undo(key); // its onUndo below shows the card and recounts
  });
  undo.schedule(key, async () => {
    $('toast').hidden = true;
    try {
      if (MOCK) await mock.mockDecide(kind === 'posts' ? 'post' : 'message', id, verdict);
      else await api('POST', `/${kind === 'posts' ? 'posts' : 'messages'}/${encodeURIComponent(id)}/decision`, { verdict });
      release(card);
      const box = card.parentElement;
      card.remove();
      if (box) showEmpty(box);
      recount();
    } catch (e) {
      card.hidden = false;
      recount();
      setStatus(errorMessage(e.status, e.code));
      if (e.status === 401 && !e.noToken) load();
      if (e.status === 409 || e.status === 404) { release(card); card.remove(); recount(); }
    }
  }, () => { card.hidden = false; $('toast').hidden = true; recount(); });
}

async function load() {
  setStatus('');
  try {
    let q;
    if (MOCK) {
      mock ??= await import('./mock.js');
      q = mock.mockQueue();
    } else {
      q = await (await api('GET', '/queue')).json();
    }
    fill('posts', q.posts ?? [], postCard, 'n-posts');
    fill('messages', q.messages ?? [], messageCard, 'n-messages');
    fill('waiting', q.waiting_for_ai ?? [], postCard, 'n-waiting');
  } catch (e) {
    if (e.noToken) { setStatus('Unesi token (dugme Osveži).'); return; }
    setStatus(errorMessage(e.status, e.code));
    if (e.status === 401) load(); // the stored token was dropped, so this asks again
  }
}

// Statistika tab: same token and login as the queue.
const stats = mountStats({
  box: $('stat-body'), select: $('stat-days'), csvBtn: $('stat-csv'), mock: MOCK,
  api: (p) => api('GET', p), mockStats: (d) => mock.mockStats(d), setStatus, errorMessage,
});
let tab = 'queue';
function showTab(name) {
  tab = name;
  $('view-queue').hidden = name !== 'queue';
  $('view-stats').hidden = name !== 'stats';
  $('tab-queue').setAttribute('aria-pressed', String(name === 'queue'));
  $('tab-stats').setAttribute('aria-pressed', String(name === 'stats'));
  (name === 'stats' ? stats.load : load)();
}
// Story 098: the Statistika tab is one history step above the queue (Back returns to the queue, Forward to the stats).
let statsLayer = null;
$('tab-queue').addEventListener('click', () => {
  if (statsLayer) { const l = statsLayer; statsLayer = null; appHistory.close(l); }
  showTab('queue');
});
$('tab-stats').addEventListener('click', () => {
  if (tab !== 'stats' && !statsLayer) {
    const l = appHistory.open({
      onPop: ({ direct }) => { if (statsLayer === l) statsLayer = null; if (!direct) showTab('queue'); },
      onForward: () => { statsLayer = l; showTab('stats'); return true; },
    });
    statsLayer = l;
  }
  showTab('stats');
});
$('refresh').addEventListener('click', () => (tab === 'stats' ? stats.load() : load()));
if (MOCK) mock = await import('./mock.js');
load();
