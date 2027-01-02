// Story 112: the owner's close button says "pronađen/a", not "spojen/a".
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const load = (f) => JSON.parse(readFileSync(new URL(`../i18n/${f}.json`, import.meta.url), 'utf8'));
const latn = load('sr-Latn');
const cyrl = load('sr-Cyrl');

test('Story 112: manage.reunite and manage.reunited have the approved texts', () => {
  assert.equal(latn['manage.reunite'], 'Označi kao pronađen/a');
  assert.equal(latn['manage.reunited'], 'Označeno kao pronađen/a. Odlične vesti!');
  assert.equal(cyrl['manage.reunite'], 'Означи као пронађен/а');
  assert.equal(cyrl['manage.reunited'], 'Означено као пронађен/а. Одличне вести!');
});

test('Story 112: no Serbian text says spojen / спојен', () => {
  for (const [name, dict] of [['sr-Latn', latn], ['sr-Cyrl', cyrl]]) {
    for (const [k, v] of Object.entries(dict)) {
      assert.ok(!/spojen|спојен/i.test(String(v)), `${name} ${k} contains spojen`);
    }
  }
});
