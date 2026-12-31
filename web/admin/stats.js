// Statistika tab: anonymous daily totals (story 078). DOM calls only, no library, no inline script or style.
import { DAYS, USE_LABEL, STEP_LABEL, ALERT_LABEL, KIND_LABEL, countText, stepRows, sourceRows, chartBars, dayLabel, fmtDate, cityTotalText, totalsParts, dateListParts, cityName } from './stats-logic.js';

// The app's own city list (web/data/cities.json), loaded once; [] if it cannot be read (ids are then shown as they are).
let cityNames = [];
const citiesLoaded = fetch(new URL('../data/cities.json', import.meta.url)).then((r) => r.json()).then((l) => { cityNames = l; }, () => {});
const parts = (ps) => ps.map((x) => (typeof x === 'string' ? x : dateSpan(x.date)));

const NS = 'http://www.w3.org/2000/svg';
const W = 600;
const H = 160;

const dateSpan = (iso) => el('span', 'nowrap', fmtDate(iso));
const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
};
const svg = (tag, attrs = {}) => {
  const e = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  return e;
};

function table(caption, head, rows) {
  const t = el('table', 'stat-table');
  t.append(el('caption', null, caption));
  const tr = el('tr');
  for (const h of head) tr.append(Object.assign(el('th', null, h), { scope: 'col' }));
  const thead = el('thead');
  thead.append(tr);
  t.append(thead);
  const body = el('tbody');
  for (const r of rows) {
    const row = el('tr');
    r.forEach((c, i) => row.append(i === 0 ? Object.assign(el('th', null, c), { scope: 'row' }) : el('td', null, c)));
    body.append(row);
  }
  t.append(body);
  return t;
}

function chart(daily) {
  const box = el('figure', 'stat-chart');
  const s = svg('svg', { viewBox: `0 0 ${W} ${H + 20}`, role: 'img', class: 'stat-svg' });
  s.setAttribute('aria-label', 'Posetioci po danima');
  s.append(svg('line', { x1: 0, y1: H + 0.5, x2: W, y2: H + 0.5, class: 'stat-axis' }));
  const bars = chartBars(daily, W, H);
  const every = Math.max(1, Math.ceil(bars.length / 8));
  bars.forEach((b, i) => {
    const r = svg('rect', { x: b.x, y: b.y, width: b.w, height: Math.max(b.h, b.visitors ? 1 : 0), class: b.restarted ? 'stat-bar restarted' : 'stat-bar' });
    r.append(Object.assign(svg('title'), { textContent: `${fmtDate(b.day)} ${b.visitors}${b.restarted ? ' (restart)' : ''}` }));
    s.append(r);
    if (i % every === 0) {
      const edge = i === 0 ? 'start' : i === bars.length - 1 ? 'end' : 'middle'; // keep the first and last date inside the box
      const tx = svg('text', { x: edge === 'start' ? 2 : edge === 'end' ? W - 2 : b.x + b.w / 2, y: H + 15, 'text-anchor': edge, class: 'stat-tick' });
      tx.textContent = dayLabel(b.day);
      s.append(tx);
    }
  });
  box.append(s);
  const cap = el('figcaption', 'meta', 'Posetioci po danima. Narandžasti stubići su dani sa restartom servera: neke osobe su možda izbrojane dvaput.');
  box.append(cap);
  return box;
}

function render(box, d) {
  const sum = d.visitors_sum ?? 0;
  const opens = (d.daily ?? []).reduce((a, x) => a + x.page_opens, 0);
  const kids = [];
  const totals = el('p', 'stat-total');
  totals.append(el('strong', null, String(sum)), ...parts(totalsParts(opens, d.from, d.to)));
  kids.push(totals);
  kids.push(el('p', 'meta', 'Zbir dnevnih posetilaca nije broj različitih osoba: ista osoba koja dođe dva dana računa se dvaput. Broj različitih osoba za nedelju ili mesec se ne prati namerno.'));
  if (d.restarted_days?.length) {
    const p = el('p', 'meta', 'Dani sa restartom servera (mogući duplikati): ');
    p.append(...parts(dateListParts(d.restarted_days)));
    kids.push(p);
  }
  kids.push(chart(d.daily));
  const det = el('details', 'stat-days');
  det.append(el('summary', null, 'Tabela po danima'));
  det.append(table('Posetioci po danima', ['Dan', 'Posetioci', 'Otvaranja stranice', 'Restart'],
    (d.daily ?? []).map((x) => [fmtDate(x.day), String(x.visitors), String(x.page_opens), x.restarted ? 'da' : 'ne'])));
  kids.push(det);

  const ev = d.events ?? {};
  kids.push(el('h3', null, 'Odakle dolaze'));
  kids.push(table('Izvori', ['Izvor', 'Broj', 'Udeo'], sourceRows(ev).map((r) => [r.label, String(r.n), r.pct])));

  kids.push(el('h3', null, 'Korišćenje'));
  kids.push(table('Korišćenje', ['Radnja', 'Broj'], Object.entries(USE_LABEL).map(([k, l]) => [l, k === 'city_picked' ? cityTotalText(d) : countText(ev, k)])));
  const cities = (ev.city_picked ?? []).slice().sort((a, b) => (b.n ?? 0) - (a.n ?? 0));
  if (cities.length) kids.push(table('Izabrani gradovi (1 do 4 se prikazuje kao "<5")', ['Grad', 'Broj'], cities.map((c) => [cityName(c.dim, cityNames), c.label ?? String(c.n)])));

  for (const kind of ['lost', 'found']) {
    kids.push(el('h3', null, `Objavljivanje: ${KIND_LABEL[kind].toLowerCase()}`));
    kids.push(table(`Koraci objavljivanja (${KIND_LABEL[kind].toLowerCase()})`, ['Korak', 'Broj', 'Od početih'],
      stepRows(ev, Object.keys(STEP_LABEL), STEP_LABEL, kind).map((r) => [r.label, String(r.n), r.pct])));
  }

  kids.push(el('h3', null, 'Obaveštenja'));
  kids.push(table('Koraci obaveštenja', ['Korak', 'Broj', 'Od otvorenih prozora'],
    stepRows(ev, Object.keys(ALERT_LABEL), ALERT_LABEL).map((r) => [r.label, String(r.n), r.pct])));

  const ex = d.existing;
  if (ex) {
    kids.push(el('h3', null, 'Trenutno stanje'));
    kids.push(table('Iz postojećih podataka', ['Podatak', 'Broj'], [
      ['Aktivne prijave za obaveštenja', String(ex.active_alert_registrations)], ['Aktivni oglasi', String(ex.active_posts)],
      ['Oglasi na pregledu', String(ex.posts_waiting_for_review)], ['Ukupno pronađenih', String(ex.reunited_total)],
    ]));
  }
  box.replaceChildren(...kids);
}

/** Mounts the tab. `ctx`: { box, select, csvBtn, api(path) -> Response, mockStats(days), mock, setStatus, errorMessage }. Returns { load }. */
export function mountStats(ctx) {
  const days = () => (DAYS.includes(+ctx.select.value) ? +ctx.select.value : 30);

  async function load() {
    ctx.setStatus('');
    try {
      const d = ctx.mock ? ctx.mockStats(days()) : await (await ctx.api(`/stats?days=${days()}`)).json();
      await citiesLoaded;
      render(ctx.box, d);
    } catch (e) {
      if (e.noToken) { ctx.setStatus('Unesi token (dugme Osveži).'); return; }
      ctx.setStatus(ctx.errorMessage(e.status, e.code));
    }
  }

  async function exportCsv() {
    ctx.setStatus('');
    try {
      let blob;
      if (ctx.mock) blob = new Blob(['day,event,dim,count\n'], { type: 'text/csv' });
      else blob = await (await ctx.api(`/stats.csv?days=${days()}`)).blob(); // the token travels in a header, so no plain link
      const url = URL.createObjectURL(blob);
      const a = el('a');
      a.href = url;
      a.download = `statistika-${days()}-dana.csv`;
      document.body.append(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (e) {
      ctx.setStatus(ctx.errorMessage(e.status, e.code));
    }
  }

  ctx.select.addEventListener('change', load);
  ctx.csvBtn.addEventListener('click', exportCsv);
  return { load };
}
