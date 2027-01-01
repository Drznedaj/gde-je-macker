// Geohash cells, the same rule as web/js/location.js (alerts register one precision-6 cell, never a coordinate).
const B32 = '0123456789bcdefghjkmnpqrstuvwxyz';

export function cellCenter(cell) {
  let latR = [-90, 90];
  let lonR = [-180, 180];
  let even = true;
  for (const c of cell) {
    const v = B32.indexOf(c);
    for (let b = 4; b >= 0; b--) {
      const r = even ? lonR : latR;
      const mid = (r[0] + r[1]) / 2;
      if ((v >> b) & 1) r[0] = mid; else r[1] = mid;
      even = !even;
    }
  }
  return { lat: +((latR[0] + latR[1]) / 2).toFixed(5), lon: +((lonR[0] + lonR[1]) / 2).toFixed(5) };
}

/** Alert tests of different projects and specs must not share a cell, so each uses its own city (the map opens there). */
export const alertCity = (testInfo, slot = 0) => {
  // 3 projects x 5 slots = 15 different cities (slot 0 to 4), so no two alert tests share a cell.
  const cities = ['novi-sad', 'nis', 'subotica', 'kragujevac', 'zrenjanin', 'pancevo', 'cacak', 'kraljevo', 'smederevo', 'leskovac', 'krusevac', 'vranje', 'sabac', 'sombor', 'pirot'];
  const base = testInfo.project.name === 'phone-chrome' ? 0 : testInfo.project.name === 'desktop-chrome' ? 1 : 2;
  if (slot > 4) throw new Error('alertCity: slot 0 to 4 only');
  return cities[base + slot * 3];
};

const EARTH_M = 6371008.8;
const RAD = Math.PI / 180;

/** The point `northM` metres north and `eastM` metres east of `pt` (small distances only). */
export const offset = (pt, northM, eastM = 0) => ({
  lat: +(pt.lat + (northM / EARTH_M) / RAD).toFixed(5),
  lon: +(pt.lon + (eastM / EARTH_M) / RAD / Math.cos(pt.lat * RAD)).toFixed(5),
});

/** Distance between two points in metres (haversine, the same earth radius as the server). */
export function distanceM(a, b) {
  const dLat = (b.lat - a.lat) * RAD;
  const dLon = (b.lon - a.lon) * RAD;
  const h = Math.sin(dLat / 2) ** 2 + Math.cos(a.lat * RAD) * Math.cos(b.lat * RAD) * Math.sin(dLon / 2) ** 2;
  return 2 * EARTH_M * Math.asin(Math.min(1, Math.sqrt(h)));
}
