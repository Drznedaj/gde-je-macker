// Story 113: numbers in texts use the right form (Serbian has three forms, English two).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const dict = (l) => JSON.parse(readFileSync(new URL(`../i18n/${l}.json`, import.meta.url), 'utf8'));
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: () => null, setItem() {} } });
Object.defineProperty(globalThis, 'document', {
  configurable: true,
  value: { documentElement: {}, querySelectorAll: () => [], dispatchEvent: () => true },
});
Object.defineProperty(globalThis, 'location', { configurable: true, value: { search: '', hash: '', pathname: '/' } });
globalThis.fetch = async (url) => ({ json: async () => dict(String(url).match(/([\w-]+)\.json$/)[1]) });
const i18n = await import('../js/i18n.js');
await i18n.initI18n();

const table = {
  'sr-Latn': {
    count: { 1: '1 oglas u prikazu', 2: '2 oglasa u prikazu', 5: '5 oglasa u prikazu', 11: '11 oglasa u prikazu', 21: '21 oglas u prikazu' },
    'city.count': { 1: '1 grad', 2: '2 grada', 5: '5 gradova', 11: '11 gradova', 21: '21 grad' },
    'wiz.photos_count': { 1: '1 fotografija', 2: '2 fotografije', 5: '5 fotografija', 11: '11 fotografija', 21: '21 fotografija' },
  },
  'sr-Cyrl': {
    count: { 1: '1 оглас у приказу', 2: '2 огласа у приказу', 5: '5 огласа у приказу', 11: '11 огласа у приказу', 21: '21 оглас у приказу' },
    'city.count': { 1: '1 град', 2: '2 града', 5: '5 градова', 11: '11 градова', 21: '21 град' },
    'wiz.photos_count': { 1: '1 фотографија', 2: '2 фотографије', 5: '5 фотографија', 11: '11 фотографија', 21: '21 фотографија' },
  },
  en: {
    count: { 1: '1 post in view', 2: '2 posts in view' },
    'city.count': { 1: '1 city', 2: '2 cities' },
    'wiz.photos_count': { 1: '1 photo', 2: '2 photos' },
  },
};

for (const [lang, keys] of Object.entries(table)) {
  test(`113 number forms in ${lang}`, () => {
    i18n.setLang(lang);
    for (const [key, rows] of Object.entries(keys)) {
      for (const [n, text] of Object.entries(rows)) assert.equal(i18n.tn(key, Number(n)), text, `${key} ${n}`);
    }
  });
}

test('113 without Intl.PluralRules the base text shows, no error', () => {
  const real = Intl.PluralRules;
  try {
    Intl.PluralRules = undefined;
    i18n.setLang('sr-Latn');
    assert.equal(i18n.tn('count', 1), '1 oglasa u prikazu');
    Intl.PluralRules = function broken() { throw new Error('no'); };
    i18n.setLang('en');
    assert.equal(i18n.tn('city.count', 1), '1 cities');
  } finally {
    Intl.PluralRules = real;
  }
});
