// Generates web/assets/style/light.json from @protomaps/basemaps (flavor "light").
// Dev-time only: the app has no npm runtime dependency, the output is committed.
//
// Usage (from the repo root):
//   npm install --no-save --prefix /tmp/pmstyle @protomaps/basemaps@5.7.2
//   node web/tools/gen-style.mjs /tmp/pmstyle/node_modules/@protomaps/basemaps
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const PINNED = '5.7.2';
const pkgDir = resolve(process.argv[2] || '');
if (!process.argv[2]) { console.error('usage: node gen-style.mjs <path to @protomaps/basemaps>'); process.exit(1); }
const pkg = JSON.parse(readFileSync(join(pkgDir, 'package.json'), 'utf8'));
if (pkg.version !== PINNED) { console.error(`expected @protomaps/basemaps ${PINNED}, got ${pkg.version}`); process.exit(1); }
const { layers, namedFlavor } = await import(pathToFileURL(join(pkgDir, 'dist/esm/index.js')).href);

const SOURCE = 'protomaps';
// Generate with "en" so label layers exist; the app swaps text-field per language at runtime.
const all = layers(SOURCE, namedFlavor('light'), { lang: 'en' });

// No sprite sheet is shipped. Drop layers that are only icons (POIs, shields, one-way arrows) and strip the
// icon properties from label layers that merely decorate text with an icon (places_locality).
const usesIcon = (l) => l.layout && l.layout['icon-image'] !== undefined;
const iconOnly = (l) => usesIcon(l) && (!l.layout['text-field'] || l['source-layer'] === 'pois' || /shield/.test(l.id));
const kept = all.filter((l) => !iconOnly(l)).map((l) => {
  if (!usesIcon(l)) return l;
  const layout = Object.fromEntries(Object.entries(l.layout).filter(([k]) => !k.startsWith('icon-') && k !== 'text-anchor' && k !== 'text-offset'));
  return { ...l, layout };
});

// Label layers whose text-field is language dependent: those that reference name:en.
const labelLayers = kept
  .filter((l) => l.layout && l.layout['text-field'] && JSON.stringify(l.layout['text-field']).includes('name:en'))
  .map((l) => l.id);

const fonts = [...new Set(JSON.stringify(kept.map((l) => l.layout && l.layout['text-font'])).match(/Noto Sans \w+/g))].sort();
const out = { generator: `@protomaps/basemaps@${PINNED} flavor=light`, source: SOURCE, fonts, labelLayers, layers: kept };
const dest = join(dirname(fileURLToPath(import.meta.url)), '..', 'assets', 'style', 'light.json');
mkdirSync(dirname(dest), { recursive: true });
writeFileSync(dest, JSON.stringify(out) + '\n');
console.log(`wrote ${dest}: ${kept.length} layers (dropped ${all.length - kept.length} icon layers), fonts: ${fonts.join(', ')}`);
console.log('label layers:', labelLayers.join(', '));
