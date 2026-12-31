// Pure helpers for the Statistika tab (no DOM), unit-tested in web/tests/stats078.test.mjs.

export const DAYS = [7, 30, 90];

export const SOURCE_LABEL = { direct: 'Direktno', google: 'Google', instagram: 'Instagram', facebook: 'Facebook', tiktok: 'TikTok', viber: 'Viber', other: 'Drugo' };
export const USE_LABEL = {
  post_opened: 'Otvoreni oglasi', filter_used: 'Korišćeni filteri', city_picked: 'Izabrani gradovi',
  post_shared: 'Podeljeni oglasi', poster_opened: 'Otvoreni plakati', message_sent: 'Poslate poruke',
};
export const STEP_LABEL = { post_started: 'Početo', post_step2: 'Korak 2', post_step3: 'Korak 3', post_published: 'Objavljeno', post_failed: 'Neuspelo' };
export const ALERT_LABEL = { alert_dialog_opened: 'Otvoren prozor', alert_on: 'Uključeno', alert_off: 'Isključeno', alert_blocked: 'Blokirao pregledač', alert_unsupported: 'Nije podržano' };
export const KIND_LABEL = { lost: 'Izgubljeni', found: 'Pronađeni' };

/** Total of one event and dimension: a number, or null when the server hides it ("<5"). */
export function count(events, name, dim = '') {
  const row = (events?.[name] ?? []).find((r) => r.dim === dim);
  if (!row) return 0;
  return row.n ?? null;
}

/** Text of a count: the server label when hidden, else the number. */
export function countText(events, name, dim = '') {
  const row = (events?.[name] ?? []).find((r) => r.dim === dim);
  return row ? String(row.label ?? row.n ?? 0) : '0';
}

/** Share of `base` as text like "42%", or "–" when it cannot be computed. */
export function percent(n, base) {
  if (typeof n !== 'number' || typeof base !== 'number' || base <= 0) return '–';
  return `${Math.round((n / base) * 100)}%`;
}

/** Rows { label, n, pct } for a list of event names measured against the first one. */
export function stepRows(events, names, labels, dim = '') {
  const base = count(events, names[0], dim);
  return names.map((name) => {
    const n = count(events, name, dim);
    return { label: labels[name] ?? name, n: n ?? 0, pct: percent(n, base) };
  });
}

/** Sources sorted by count, with share of all counted sources. */
export function sourceRows(events) {
  const rows = (events?.source ?? []).map((r) => ({ label: SOURCE_LABEL[r.dim] ?? r.dim, n: r.n ?? 0 }));
  const sum = rows.reduce((a, r) => a + r.n, 0);
  return rows.sort((a, b) => b.n - a.n).map((r) => ({ ...r, pct: percent(r.n, sum) }));
}

/** Chart geometry: bars scaled to the largest day. Returns [{ day, visitors, x, y, w, h, restarted }]. */
export function chartBars(daily, width, height) {
  const list = daily ?? [];
  if (!list.length) return [];
  const max = Math.max(1, ...list.map((d) => d.visitors));
  const slot = width / list.length;
  const w = Math.max(1, slot * 0.8);
  return list.map((d, i) => {
    const h = Math.round((d.visitors / max) * height);
    return { day: d.day, visitors: d.visitors, x: +(i * slot + (slot - w) / 2).toFixed(2), y: height - h, w: +w.toFixed(2), h, restarted: !!d.restarted };
  });
}

export const dayLabel = (iso) => String(iso).split('-').reverse().slice(0, 2).map(Number).join('.') + '.';

/** "2026-12-30" -> "30.12.2026." (the Serbian form used in text and tables). */
export const fmtDate = (iso) => String(iso).split('-').reverse().join('.') + '.';

/** Parts of the totals sentence after the bold number. {date} parts are shown with fmtDate, which already ends the sentence with a full stop. */
export const totalsParts = (opens, from, to) => [` posetilaca (zbir dnevnih posetilaca), ${opens} otvaranja stranice, od `, { date: from }, ' do ', { date: to }];

/** Dates joined with ", " as parts; the last date's own full stop ends the sentence. */
export const dateListParts = (days) => days.flatMap((x, i) => (i ? [', ', { date: x }] : [{ date: x }]));

/** Serbian Latin name of a city id from the app's city list (data/cities.json); an unknown id is returned as it is. */
export const cityName = (id, list) => (Array.isArray(list) ? list.find((c) => c.id === id)?.name : null) ?? id;

/** Text of the city total from the server: "<5", "N+" or the number; "0" when the server sent none. */
export const cityTotalText = (d) => (d?.city_picked_total ? String(d.city_picked_total.label ?? d.city_picked_total.n ?? 0) : '0');
