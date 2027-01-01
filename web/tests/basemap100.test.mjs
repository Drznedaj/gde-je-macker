// Story 100: the English map shows street names in Latin letters.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { labelExpr, translit } from '../js/basemap.js';

// Smallest evaluator for the subset labelExpr produces: coalesce, get, to-string, match.
function ev(e, props) {
  if (!Array.isArray(e)) return e;
  const [op, ...a] = e;
  if (op === 'get') return props[a[0]] ?? null;
  if (op === 'to-string') { const v = ev(a[0], props); return v == null ? '' : String(v); }
  if (op === 'coalesce') { for (const x of a) { const v = ev(x, props); if (v != null) return v; } return null; }
  if (op === 'match') {
    const input = ev(a[0], props);
    const arms = a.slice(1, -1);
    for (let i = 0; i < arms.length; i += 2) {
      const labels = Array.isArray(arms[i]) ? arms[i] : [arms[i]];
      if (labels.includes(input)) return ev(arms[i + 1], props);
    }
    return ev(a[a.length - 1], props);
  }
  throw new Error(`op ${op}`);
}
const table = new Map([['Немањина', translit('Немањина')]]);

test('100: en uses name:en when it exists', () => {
  assert.equal(ev(labelExpr('en', table), { name: 'Немањина', 'name:en': 'Nemanjina Street' }), 'Nemanjina Street');
});

test('100: en with only a Cyrillic name shows the same Latin name as sr-Latn', () => {
  const p = { name: 'Немањина', 'name:sr': 'Немањина' };
  assert.equal(ev(labelExpr('en', table), p), 'Nemanjina');
  assert.equal(ev(labelExpr('en', table), p), ev(labelExpr('sr-Latn', table), p));
});

test('100: en uses name:sr-Latn / name:sr_Latn when present', () => {
  assert.equal(ev(labelExpr('en', table), { name: 'Немањина', 'name:sr-Latn': 'Nemanjina ul.' }), 'Nemanjina ul.');
  assert.equal(ev(labelExpr('en', table), { name: 'Немањина', 'name:sr_Latn': 'Nemanjina ul.' }), 'Nemanjina ul.');
});

test('100: outside Serbia en keeps the sr-Latn behaviour (name passes through)', () => {
  const p = { name: 'Bécsi út' };
  assert.equal(ev(labelExpr('en', table), p), 'Bécsi út');
  assert.equal(ev(labelExpr('en', table), p), ev(labelExpr('sr-Latn', table), p));
});

test('100: sr-Latn and sr-Cyrl are unchanged', () => {
  assert.deepEqual(labelExpr('sr-Cyrl'), ['coalesce', ['get', 'name:sr'], ['get', 'name']]);
  assert.equal(ev(labelExpr('sr-Latn', table), { name: 'Немањина', 'name:en': 'Nemanjina Street' }), 'Nemanjina');
  assert.equal(ev(labelExpr('sr-Cyrl', table), { name: 'Немањина', 'name:sr': 'Немањина' }), 'Немањина');
});
