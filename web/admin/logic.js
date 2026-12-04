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

export const STAGE = { rules: 'Pravila', ai: 'AI', human: 'Ručno', report: 'Prijava' };
export const VERDICT = { approve: 'odobreno', reject: 'odbijeno', hold: 'zadržano', pass: 'u redu' };
