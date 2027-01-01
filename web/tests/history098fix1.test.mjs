// Story 098 fix round 1: the post form opened from the two bottom buttons or from ?new= gets its history entry the right way.
// Wiring test on the real source of main.js and postform.js (they need a full page to run): the flag is passed explicitly, never guessed from isTrusted.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const main = read('../js/main.js');
const form = read('../js/postform.js');

test('098: no part of the form opening relies on isTrusted or on a script click of the button', () => {
  assert.ok(!/isTrusted/.test(form), 'postform.js must not use isTrusted');
  assert.ok(!/\$\('new-post'\)\.click\(\)/.test(main), 'main.js must not click new-post by script');
  assert.ok(!/act-(lost|found)'\)\.click\(\)/.test(main), 'main.js must not click the action buttons by script');
});

test('098: the two bottom buttons open the form as a tap, ?new=lost|found opens it as a link', () => {
  assert.match(main, /addEventListener\('click', \(\) => openReport\(kind, true\)\)/);
  assert.match(main, /openReport\(kind, false\)/);
  assert.match(main, /function openReport\(kind, tap\) \{\s*presetKind\(\$\('post-form'\), kind\);\s*openPostForm\(\{ tap \}\);/);
});

test('098: the real new-post button is a tap and openPostForm passes the flag on to the history layer', () => {
  assert.match(form, /\$\('new-post'\)\.addEventListener\('click', \(\) => openForm\(\{ tap: true \}\)\)/);
  assert.match(form, /export function openPostForm\(\{ tap = false \} = \{\}\) \{ openForm\(\{ tap \}\); \}/);
  assert.match(form, /trackDialog\(\$\('post-dlg'\), \{ entry: tap,/);
});

test('098: the first Back on the published screen shows the reminder as an alert and scrolls it into view', () => {
  const i = form.indexOf('function guardDone');
  const body = form.slice(i, form.indexOf('function closeForm'));
  assert.match(body, /setAttribute\('role', 'alert'\)/);
  assert.match(body, /scrollIntoView/);
});
