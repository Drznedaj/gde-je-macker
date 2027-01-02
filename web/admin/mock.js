// In-page mock for /admin/?mock=1. No network calls.
const svg = (bg, label) => 'data:image/svg+xml;utf8,' + encodeURIComponent(
  `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="300"><rect width="400" height="300" fill="${bg}"/>` +
  `<text x="200" y="160" font-size="32" text-anchor="middle" fill="#fff">${label}</text></svg>`);

const now = Date.now();
const ago = (min) => new Date(now - min * 60000).toISOString();

// Story 105: posts are kept in a small store so find, hide, restore and delete work in ?mock=1.
const uid = (n) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`;
const store = new Map();
const base = { status: 'active', kept: false, visible: false, version: 'v1', photos: [], reasons: [], report_count: 0, reports: [] };
const remember = (p) => { const full = { ...base, ...p }; full.visible = full.moderation === 'approved' && full.status === 'active' && !full.report_count; store.set(full.id, full); return full; };
const copy = (p) => JSON.parse(JSON.stringify(p));

export function mockQueue() {
  if (!store.size) seed();
  const all = [...store.values()].map(copy);
  const byAge = (a, b) => a.created_at < b.created_at ? 1 : -1;
  return {
    posts: all.filter((p) => p.moderation === 'held'),
    reported: all.filter((p) => p.moderation === 'approved' && p.status === 'active' && p.report_count > 0),
    rejected: all.filter((p) => p.moderation === 'rejected').sort(byAge),
    messages: [{ id: 'msg1', post_id: uid(1), body: 'Videla sam vašu mačku kod škole.', created_at: ago(20) }],
    waiting_for_ai: all.filter((p) => p.moderation === 'pending'),
  };
}

export async function mockPost(id) {
  if (!store.size) seed();
  const p = store.get(id);
  if (!p) throw { status: 404 };
  return copy(p);
}

export async function mockPostDecide(id, verdict, version) {
  if (!['approve', 'reject'].includes(verdict)) throw { status: 422 };
  const p = store.get(id);
  if (!p) throw { status: 404 };
  if (!version) throw { status: 422 };
  if (version !== p.version) throw { status: 409, code: 'version_changed' };
  p.moderation = verdict === 'approve' ? 'approved' : 'rejected';
  p.report_count = 0; p.reports = [];
  p.visible = p.moderation === 'approved' && p.status === 'active';
  p.version = `v${Number(p.version.slice(1)) + 1}`;
  return copy(p);
}

export async function mockPostDelete(id, version) {
  const p = store.get(id);
  if (!p) throw { status: 404 };
  if (version !== p.version) throw { status: 409, code: 'version_changed' };
  store.delete(id);
}

function seed() {
  const list = [
      { id: uid(1), moderation: 'held', kind: 'lost', species: 'cat', name: 'Mica', description: 'Siva mačka, nestala kod pijace.',
        created_at: ago(90), photos: [{ id: 'm1', url: svg('#6b7280', 'Mačka 1') }, { id: 'm2', url: svg('#4b5563', 'Mačka 2') }],
        reasons: [{ stage: 'llm', verdict: 'held', reason: 'Slika nije jasna.', created_at: ago(89) }],
        report_count: 2, reports: [{ reason: 'Lažan oglas', created_at: ago(30) }, { reason: 'Spam', created_at: ago(10) }] },
      { id: uid(2), moderation: 'held', kind: 'found', species: 'dog', name: '', description: 'Pronađen pas sa crvenom ogrlicom.',
        created_at: ago(40), photos: [{ id: 'm3', url: svg('#b45309', 'Pas') }],
        reasons: [{ stage: 'deterministic', verdict: 'held', reason: 'Sadrži link.', created_at: ago(39) }] },
      { id: uid(3), moderation: 'pending', kind: 'lost', species: 'dog', name: 'Reks', description: 'Beli pas, nestao juče.',
        created_at: ago(200), photos: [{ id: 'm4', url: svg('#0f766e', 'Reks') }] },
      { id: uid(4), moderation: 'approved', kind: 'lost', species: 'cat', name: 'Cira', description: 'Crna mačka.',
        created_at: ago(500), photos: [{ id: 'm5', url: svg('#1f2937', 'Cira') }],
        report_count: 1, reports: [{ reason: 'Ovo je <b>lažno</b>', created_at: ago(15) }] },
      { id: uid(5), moderation: 'rejected', kind: 'found', species: 'cat', name: '', description: 'Odbijen oglas.',
        created_at: ago(900), photos: [], reasons: [{ stage: 'human', verdict: 'rejected', reason: '', created_at: ago(800) }] },
      { id: uid(6), moderation: 'approved', status: 'reunited', kept: true, kind: '', species: '', name: 'Maza', description: '',
        created_at: ago(5000), photos: [{ id: 'm6', url: svg('#7c3aed', 'Maza') }] },
  ];
  for (const p of list) remember(p);
}

// Mimics the decision endpoints. Rejects with {status, code} like the real client does.
export async function mockDecide(kind, id, verdict) {
  if (!['approve', 'reject'].includes(verdict)) throw { status: 422 };
  return { id, moderation: verdict === 'approve' ? 'approved' : 'rejected' };
}

// Fake statistics shaped like GET /admin/stats (mock mode only).
export function mockStats(days) {
  const daily = Array.from({ length: days }, (_, i) => {
    const d = new Date(Date.UTC(2026, 11, 30) - (days - 1 - i) * 86400000).toISOString().slice(0, 10);
    const v = 20 + ((i * 7) % 23);
    return { day: d, visitors: v, page_opens: v * 2, restarted: i === 3 };
  });
  const row = (dim, n) => ({ dim, n, label: String(n) });
  const by = (name, a, b) => ({ [name]: [row("lost", a), row("found", b)] });
  return {
    days, from: daily[0].day, to: daily[days - 1].day, daily, visitors_sum: daily.reduce((s, x) => s + x.visitors, 0),
    restarted_days: [daily[3].day],
    city_picked_total: { dim: "", n: 60, label: "60" }, // 30 + 12 + 7 + the hidden cities (11), as the server sums them
    events: {
      source: [row("direct", 120), row("google", 80), row("facebook", 40), row("viber", 12)],
      post_opened: [row("", 300)], filter_used: [row("", 50)], post_shared: [row("", 20)], poster_opened: [row("", 8)], message_sent: [row("", 5)],
      city_picked: [row("beograd", 30), row("novi-sad", 12), row("nis", 7), { dim: "kragujevac", n: null, label: "<5" }, { dim: "subotica", n: null, label: "<5" }],
      ...by("post_started", 40, 10), ...by("post_step2", 30, 8), ...by("post_step3", 24, 7), ...by("post_published", 20, 6), ...by("post_failed", 2, 0),
      alert_dialog_opened: [row("", 60)], alert_on: [row("", 25)], alert_off: [row("", 3)], alert_blocked: [row("", 6)], alert_unsupported: [row("", 9)],
    },
    existing: { active_alert_registrations: 25, active_posts: 14, posts_waiting_for_review: 1, reunited_total: 7 },
  };
}
