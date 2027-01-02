// Story 109: with browser storage blocked the language code still starts and switches (no throw).
import { test } from 'node:test';
import assert from 'node:assert/strict';

test('109 initI18n and setLang survive blocked storage', async () => {
  const blocked = () => { throw new DOMException('blocked', 'SecurityError'); };
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, get: blocked });
  const doc = {
    documentElement: {},
    querySelectorAll: () => [],
    dispatchEvent: () => true,
  };
  Object.defineProperty(globalThis, 'document', { configurable: true, value: doc });
  Object.defineProperty(globalThis, 'location', { configurable: true, value: { search: '', hash: '', pathname: '/' } });
  globalThis.fetch = async () => ({ json: async () => ({ loading: 'x' }) });
  const i18n = await import('../js/i18n.js');
  await i18n.initI18n();
  assert.equal(i18n.getLang(), 'sr-Latn');
  i18n.setLang('en');
  assert.equal(i18n.getLang(), 'en');
});
