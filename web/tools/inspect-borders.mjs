// Dev-only: lists the border ways that touch a point (offline, from a raw Overpass reply saved with --save-raw).
// Usage: node web/tools/inspect-borders.mjs <raw.json> <lon> <lat> [radius-degrees]
import { readFileSync } from 'node:fs';
import { classify, parseReply } from './gen-kosovo.mjs';

const [file, lon, lat, r = '0.03'] = process.argv.slice(2);
const parsed = classify(parseReply(readFileSync(file, 'utf8')));
for (const w of parsed.borderWays.values()) {
  const hit = w.geometry.some((g) => Math.hypot(g.lon - +lon, g.lat - +lat) < +r);
  if (!hit) continue;
  const a = w.geometry[0], b = w.geometry[w.geometry.length - 1];
  console.log(w.id, JSON.stringify(w.tags), 'shared:', parsed.shared.has(w.id), 'pts:', w.geometry.length,
    `[${a.lon},${a.lat}] -> [${b.lon},${b.lat}]`);
}
