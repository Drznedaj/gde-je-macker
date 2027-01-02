// Pure helpers for the admin page (no DOM), unit-tested in web/tests/admin.test.mjs.

export const UNDO_MS = 5000;

// Delays an action so it can be cancelled. Timer functions are injectable for tests.
export function createUndo({ delay = UNDO_MS, setTimer = setTimeout, clearTimer = clearTimeout } = {}) {
  const pending = new Map();
  return {
    schedule(key, run, onUndo) {
      this.cancel(key);
      const t = setTimer(() => { pending.delete(key); run(); }, delay);
      pending.set(key, { t, onUndo });
    },
    undo(key) {
      const p = pending.get(key);
      if (!p) return false;
      clearTimer(p.t);
      pending.delete(key);
      p.onUndo?.();
      return true;
    },
    cancel(key) {
      const p = pending.get(key);
      if (p) { clearTimer(p.t); pending.delete(key); }
    },
    has: (key) => pending.has(key),
  };
}

// Short Serbian Latin message for an API error status/code.
export function errorMessage(status, code) {
  if (code === 'version_changed') return 'Oglas je u međuvremenu izmenjen.';
  if (status === 409 || code === 'already_decided') return 'Već je odlučeno.';
  if (status === 404) return 'Nije pronađeno.';
  if (status === 422) return 'Neispravan zahtev.';
  if (status === 429) return 'Previše zahteva, sačekaj malo.';
  if (status === 401) return 'Pogrešan token.';
  return 'Greška, pokušaj ponovo.';
}

// Same words as web/i18n/sr-Latn.json (kind.lost, kind.found, species.cat, species.dog).
export const KIND = { lost: 'Izgubljen', found: 'Pronađen' };
export const SPECIES = { cat: 'Mačka', dog: 'Pas' };

// Returns a token without ever prompting twice: no prompt result means no request.
// `read`/`write`/`ask` are injectable for tests (sessionStorage and prompt in the page).
export function createTokenSource({ read, write, clear, ask }) {
  return {
    get() {
      let t = read();
      if (!t) {
        t = ask() || '';
        if (t) write(t);
      }
      return t || '';
    },
    has: () => !!read(),
    reject() { clear(); },
  };
}

// Fetch wrapper logic: with no token the request is not sent at all.
export async function adminRequest(tokens, doFetch, ...args) {
  const t = tokens.get();
  if (!t) throw { status: 401, code: 'no_token', noToken: true };
  const res = await doFetch(t, ...args);
  if (res.status === 401) tokens.reject();
  return res;
}

export const STAGE = { deterministic: 'Pravila', llm: 'AI', report: 'Prijava', human: 'Ručno' };
export const VERDICT = { pending: 'čeka', held: 'zadržano', approved: 'odobreno', rejected: 'odbijeno' };

const UUID = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i;

// Story 105: takes the post id out of any pasted text (public, private or poster link, a bare id, a sentence).
// Only the id leaves this function; the rest of the text, which may hold a manage token, is dropped.
export function extractPostId(text) {
  const m = UUID.exec(String(text ?? ''));
  return m ? m[0].toLowerCase() : null;
}

export const STATUS_WORDS = { active: 'aktivan', expired: 'istekao', reunited: 'pronađen' };
export const MODERATION_WORDS = { pending: 'čeka proveru', approved: 'odobren', held: 'zadržan', rejected: 'odbijen' };

// "Status: aktivan · Provera: odobren" for the card.
export function stateLine(p) {
  const s = p.kept ? 'pronađen, u galeriji' : (STATUS_WORDS[p.status] ?? p.status);
  return `Status: ${s} · Provera: ${MODERATION_WORDS[p.moderation] ?? p.moderation}`;
}

// Why an approved post is still not on its public page (null when it is visible, or when moderation is the reason).
export function whyNotVisible(p) {
  if (p.visible || p.moderation !== 'approved') return null;
  if (p.status === 'expired') return 'Oglas nije vidljiv jer je istekao.';
  if (p.status === 'reunited') return 'Oglas nije vidljiv na javnoj stranici jer je ljubimac pronađen.';
  if (p.report_count > 0) return 'Oglas nije vidljiv dok postoje otvorene prijave.';
  return null;
}

export function cardTitle(p) {
  if (p.kept) return `Pomogli smo da se pronađu: ${p.name || ''}`.trim();
  return `${KIND[p.kind] ?? p.kind}: ${SPECIES[p.species] ?? p.species}${p.name ? ' ' + p.name : ''}`;
}

export const NOT_FOUND_TEXT = 'Oglas ne postoji ili je obrisan.';
export const CHANGED_TEXT = 'Oglas je u međuvremenu izmenjen. Učitan je ponovo, proveri pa odluči.';

export const CHANGED_NOT_LOADED_TEXT = 'Oglas je u međuvremenu izmenjen, ali nije učitan. Pokušaj ponovo.';
export const SENDING_TEXT = 'Šaljem...';
export const SEARCHING_TEXT = 'Tražim...';
export const DELETED_TEXT = 'Oglas je obrisan.';
export const BUTTONS_BACK_MS = 1000;

export const deleteQuestion = (title) =>
  `Obrisati zauvek: ${title}? Oglas, slike, poruke i prijave nestaju i ne mogu se vratiti.`;

// Text for a failed call on a card. Only a 404 may say that the post is gone.
export const cardErrorText = (status, code) => (status === 404 ? NOT_FOUND_TEXT : errorMessage(status, code));

// Buttons of a post card, by where it is shown. Actions: hide (reject), restore (approve), ok (approve, stays), delete.
export function actionsFor(p, section) {
  if (section === 'reported') return ['hide', 'ok'];
  if (section === 'rejected') return ['restore', 'delete'];
  if (section === 'find') {
    if (p.moderation === 'rejected') return ['restore', 'delete'];
    if (p.moderation !== 'approved') return ['restore', 'hide', 'delete'];
    return p.report_count > 0 ? ['hide', 'ok', 'delete'] : ['hide', 'delete'];
  }
  return ['restore', 'hide']; // held and waiting lists
}
