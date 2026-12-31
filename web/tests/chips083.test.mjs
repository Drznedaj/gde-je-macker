// Story 083: chips change only themselves; no kind chip on shows both kinds.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { chipsFromParams, toggleChip, apiKind, chipSpecies, listKinds } from '../js/chips.js';

const P = (s) => new URLSearchParams(s);

test('defaults: Nestali on, nothing else', () => {
  assert.deepEqual(chipsFromParams(P('')), { lost: true, found: false, dog: false, cat: false, days7: false });
});

test('URL params still seed the chips', () => {
  assert.deepEqual(chipsFromParams(P('kind=found&species=dog&days=7')), { lost: false, found: true, dog: true, cat: false, days7: true });
  assert.equal(chipsFromParams(P('kind=lost')).found, false);
});

test('tapping a chip changes only that chip, in every combination', () => {
  const keys = ['lost', 'found', 'dog', 'cat', 'days7'];
  for (let m = 0; m < 32; m++) {
    const chips = Object.fromEntries(keys.map((k, i) => [k, !!(m & (1 << i))]));
    for (const k of keys) {
      const next = toggleChip(chips, k);
      for (const o of keys) assert.equal(next[o], o === k ? !chips[o] : chips[o]);
    }
  }
});

test('turning the only kind chip off leaves both off', () => {
  const next = toggleChip(chipsFromParams(P('')), 'lost');
  assert.equal(next.lost, false);
  assert.equal(next.found, false);
});

test('all off shows all: request and list agree', () => {
  const off = { lost: false, found: false, dog: false, cat: false, days7: false };
  assert.equal(apiKind(off), undefined);
  assert.equal(chipSpecies(off), undefined);
  assert.deepEqual(listKinds(off), ['lost', 'found']);
  assert.deepEqual(listKinds({ ...off, lost: true, found: true }), ['lost', 'found']);
  assert.deepEqual(listKinds({ ...off, found: true }), ['found']);
  assert.deepEqual(listKinds({ ...off, lost: true }), ['lost']);
});
