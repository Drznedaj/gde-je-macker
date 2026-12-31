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
  const cities = ['novi-sad', 'nis', 'subotica', 'kragujevac', 'zrenjanin', 'pancevo'];
  const base = testInfo.project.name === 'phone-chrome' ? 0 : testInfo.project.name === 'desktop-chrome' ? 1 : 2;
  return cities[(base + slot * 3) % cities.length];
};
