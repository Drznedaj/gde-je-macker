// Dev-only: lists every way with geometry in a raw Overpass reply that has a point near [lon, lat].
// Usage: node web/tools/inspect-raw.mjs <raw.json> <lon> <lat> [radius-degrees]
import { readFileSync } from 'node:fs';

const [file, lon, lat, r = '0.03'] = process.argv.slice(2);
const els = JSON.parse(readFileSync(file, 'utf8')).elements;
for (const e of els) {
  if (!e.geometry) continue;
  if (!e.geometry.some((g) => Math.hypot(g.lon - +lon, g.lat - +lat) < +r)) continue;
  console.log(e.type, e.id, JSON.stringify(e.tags), 'pts:', e.geometry.length);
}
