// In-page mock for /admin/?mock=1. No network calls.
const svg = (bg, label) => 'data:image/svg+xml;utf8,' + encodeURIComponent(
  `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="300"><rect width="400" height="300" fill="${bg}"/>` +
  `<text x="200" y="160" font-size="32" text-anchor="middle" fill="#fff">${label}</text></svg>`);

const now = Date.now();
const ago = (min) => new Date(now - min * 60000).toISOString();

export function mockQueue() {
  return {
    posts: [
      { id: 'p1', moderation: 'held', kind: 'lost', species: 'cat', name: 'Mica', description: 'Siva mačka, nestala kod pijace.',
        created_at: ago(90), photos: [{ id: 'm1', url: svg('#6b7280', 'Mačka 1') }, { id: 'm2', url: svg('#4b5563', 'Mačka 2') }],
        reasons: [{ stage: 'llm', verdict: 'held', reason: 'Slika nije jasna.', created_at: ago(89) }],
        report_count: 2, reports: [{ reason: 'Lažan oglas', created_at: ago(30) }, { reason: 'Spam', created_at: ago(10) }] },
      { id: 'p2', moderation: 'held', kind: 'found', species: 'dog', name: '', description: 'Pronađen pas sa crvenom ogrlicom.',
        created_at: ago(40), photos: [{ id: 'm3', url: svg('#b45309', 'Pas') }],
        reasons: [{ stage: 'deterministic', verdict: 'held', reason: 'Sadrži link.', created_at: ago(39) }], report_count: 0, reports: [] },
    ],
    messages: [{ id: 'msg1', post_id: 'p1', body: 'Videla sam vašu mačku kod škole.', created_at: ago(20) }],
    waiting_for_ai: [
      { id: 'p3', moderation: 'pending', kind: 'lost', species: 'dog', name: 'Reks', description: 'Beli pas, nestao juče.',
        created_at: ago(200), photos: [{ id: 'm4', url: svg('#0f766e', 'Reks') }], reasons: [], report_count: 0, reports: [] },
    ],
  };
}

// Mimics the decision endpoints. Rejects with {status, code} like the real client does.
export async function mockDecide(kind, id, verdict) {
  if (!['approve', 'reject'].includes(verdict)) throw { status: 422 };
  return { id, moderation: verdict === 'approve' ? 'approved' : 'rejected' };
}
