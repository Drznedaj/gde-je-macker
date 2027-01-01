// Story 100: the English map shows street names in Latin letters. Needs the map file (web/tiles/serbia.pmtiles);
// without it the unit tests (web/tests/basemap100.test.mjs) are the only check.
import { test, expect, env, freshPage } from '../lib/test.mjs';
import { openHome } from '../lib/ui.mjs';

test('100 English map: no Cyrillic letters in the label texts over central Belgrade', async ({ browser }, testInfo) => {
  test.skip(!env.tiles, 'no serbia.pmtiles in this run: covered by the unit tests');
  test.setTimeout(90_000);
  const { page, context, w } = await freshPage(browser, testInfo, { city: 'beograd', lang: 'en' });
  // Keep a handle on every map the page creates (test only: the product code does not expose its map).
  await page.addInitScript(() => {
    let real;
    Object.defineProperty(window, 'maplibregl', {
      configurable: true,
      get: () => real,
      set(v) {
        real = v;
        if (v && v.Map && !v.Map.__wrapped) {
          const Base = v.Map;
          class Wrapped extends Base { constructor(o) { super(o); (window.__maps ||= []).push(this); } }
          Wrapped.__wrapped = true;
          v.Map = Wrapped;
        }
      },
    });
  });
  await openHome(page);

  const read = () => page.evaluate(() => {
    const map = (window.__maps || []).find((m) => m.getContainer().id === 'map');
    if (!map || !map.isStyleLoaded()) return null;
    // The small evaluator for what labelExpr builds: coalesce, get, to-string, match.
    const ev = (e, p) => {
      if (!Array.isArray(e)) return e;
      const [op, ...a] = e;
      if (op === 'get') return p[a[0]] ?? null;
      if (op === 'to-string') { const v = ev(a[0], p); return v == null ? '' : String(v); }
      if (op === 'coalesce') { for (const x of a) { const v = ev(x, p); if (v != null) return v; } return null; }
      if (op === 'match') {
        const input = ev(a[0], p);
        const arms = a.slice(1, -1);
        for (let i = 0; i < arms.length; i += 2) if ((Array.isArray(arms[i]) ? arms[i] : [arms[i]]).includes(input)) return ev(arms[i + 1], p);
        return ev(a[a.length - 1], p);
      }
      return null;
    };
    const ids = map.getStyle().layers.filter((l) => l.layout && l.layout['text-field'] !== undefined && l.source === 'protomaps').map((l) => l.id);
    const feats = map.queryRenderedFeatures(undefined, { layers: ids });
    const texts = feats.map((f) => String(ev(map.getLayoutProperty(f.layer.id, 'text-field'), f.properties) ?? ''));
    return { lang: document.documentElement.lang, n: texts.length, cyr: texts.filter((t) => /[Ѐ-ӿ]/.test(t)) };
  });

  // The Latin table fills in as tiles arrive: wait until labels are drawn and none is Cyrillic.
  await expect.poll(async () => {
    const r = await read();
    return r && r.n > 20 ? r.cyr.length : -1;
  }, { timeout: 45_000, message: 'no rendered labels, or Cyrillic ones left' }).toBe(0);
  expect((await read()).lang).toBe('en');
  expect(w.problems).toEqual([]);
  await context.close();
});
