// Story 075 fix round 3: city page pictures must not be cropped to the <img height> attribute.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const css = readFileSync(fileURLToPath(new URL('../css/city.css', import.meta.url)), 'utf8');

function rule(selector) {
  const re = /([^{}]+)\{([^}]*)\}/g;
  let m;
  while ((m = re.exec(css))) {
    const sels = m[1].split(',').map((s) => s.trim());
    if (sels.includes(selector)) return m[2];
  }
  return '';
}

for (const sel of ['.city-pic', '.city-nopic']) {
  test(`${sel} has height:auto and a fixed aspect ratio`, () => {
    const body = rule(sel);
    assert.match(body, /(^|;)\s*height:\s*auto\s*(;|$)/);
    assert.match(body, /aspect-ratio:\s*4\s*\/\s*3/);
  });
}
