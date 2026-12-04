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
export const VERDICT = { held: 'zadržano', approved: 'odobreno', rejected: 'odbijeno' };
