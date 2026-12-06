// Story 063: the post form takes its kind from the bottom action buttons and does not ask again.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const stub = (k, v) => Object.defineProperty(globalThis, k, { value: v, configurable: true, writable: true });
stub('location', { search: '', hash: '', origin: 'http://localhost', pathname: '/' });
stub('localStorage', { getItem: () => null, setItem() {}, removeItem() {} });
const { presetKind, wizardTitle } = await import('../js/postform.js');

const fakeForm = () => {
  const radios = { lost: { checked: true }, found: { checked: false } };
  return {
    radios,
    querySelector(sel) {
      const m = /value=(\w+)\]/.exec(sel);
      return m && radios[m[1]] ? radios[m[1]] : null;
    },
  };
};

test('presetKind follows the tapped button, in both directions', () => {
  const f = fakeForm();
  assert.equal(presetKind(f, 'found'), true);
  assert.equal(f.radios.found.checked, true);
  presetKind(f, 'lost');
  assert.equal(f.radios.lost.checked, true);
});

test('wizardTitle names the kind on step 1 only', () => {
  const tr = (k) => k;
  assert.equal(wizardTitle(1, 'found', tr), 'kind.found: wiz.step1');
  assert.equal(wizardTitle(1, 'lost', tr), 'kind.lost: wiz.step1');
  assert.equal(wizardTitle(2, 'found', tr), 'wiz.step2');
});

test('kind fieldset is hidden but the radios stay in the form', () => {
  const html = readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  assert.match(html, /<fieldset[^>]*id="pf-kind"[^>]*\shidden/);
  assert.match(html, /name="kind" value="lost"/);
  assert.match(html, /name="kind" value="found"/);
  assert.doesNotMatch(html, /<legend data-i18n="kind">/);
});
