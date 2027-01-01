// Story 094 (ADR 0014): the alert places of this device. Pure helpers, no DOM, so they can be tested in Node.
// A place = {id, cell, radius_m, lat?, lon?, label?}. The pin (lat, lon) and the label ('home' | 'work' | 'other')
// stay on this device. Only {cell, radius_m} is ever sent (toAreas) or mirrored for the service worker (toMirror).
import { RADII, circleFeature, cellCenter } from './location.js';

export const MAX_PLACES = 5;
export const DEFAULT_RADIUS = 2000;
export const LABELS = ['home', 'work', 'other'];
const CELL_RE = /^[0-9b-hjkmnp-z]{6}$/;

const newId = () => Math.random().toString(36).slice(2, 10);
const okRadius = (r) => (RADII.includes(r) ? r : DEFAULT_RADIUS);

/** Cleans one stored place; null when it has no valid cell. */
function cleanPlace(p) {
  if (!p || typeof p.cell !== 'string' || !CELL_RE.test(p.cell)) return null;
  const out = { id: typeof p.id === 'string' && p.id ? p.id : newId(), cell: p.cell, radius_m: okRadius(p.radius_m) };
  if (Number.isFinite(p.lat) && Number.isFinite(p.lon)) { out.lat = p.lat; out.lon = p.lon; }
  if (LABELS.includes(p.label)) out.label = p.label;
  return out;
}

/**
 * Reads whatever is stored. The old state {cell, species, lang, at} becomes one place of 2 km without a pin
 * (the circle is then drawn around the middle of the old cell). Returns null when nothing usable is stored.
 */
export function normalizeState(raw) {
  if (!raw || typeof raw !== 'object') return null;
  const src = Array.isArray(raw.places) ? raw.places : raw.cell ? [{ cell: raw.cell }] : [];
  const places = src.map(cleanPlace).filter(Boolean).slice(0, MAX_PLACES);
  if (!places.length) return null;
  return { places, species: ['dog', 'cat'].includes(raw.species) ? raw.species : 'both', lang: raw.lang, at: raw.at };
}

/** True for a place that has no pin of its own (registered before story 094): the pin must be checked. */
export const needsPinCheck = (p) => !Number.isFinite(p.lat);

/** Where the circle is drawn: the pin, or the middle of the cell for an old registration. */
export const placeCenter = (p) => (needsPinCheck(p) ? cellCenter(p.cell) : { lat: p.lat, lon: p.lon });

/** One GeoJSON FeatureCollection with the circle of every place. */
export const circlesCollection = (places) => ({
  type: 'FeatureCollection',
  features: places.map((p) => { const c = placeCenter(p); return circleFeature(c.lat, c.lon, p.radius_m); }),
});

/** The circles as {lat, lon, radius_m}, for fitting the map. */
export const circlesOf = (places) => places.map((p) => ({ ...placeCenter(p), radius_m: p.radius_m }));

/** What goes to the server: cell and radius only. Never the pin, never the label. */
export const toAreas = (places) => places.map((p) => ({ cell: p.cell, radius_m: p.radius_m }));

/** What the service worker may keep (IndexedDB): the same areas, species, language, push key. No pin, no label. */
export const toMirror = (s, key) => ({ areas: toAreas(s.places), species: s.species, lang: s.lang, key });

/** First label not used yet, so a new place starts as home, then work, then other. */
export const nextLabel = (places) => LABELS.find((l) => !places.some((p) => p.label === l)) ?? 'other';

/** Returns a new list with `place` added (no id) or replacing the place with `id`. Null when the list is full. */
export function withPlace(places, place, id = null) {
  if (id) return places.map((p) => (p.id === id ? { ...place, id } : p));
  if (places.length >= MAX_PLACES) return null;
  return [...places, { ...place, id: newId() }];
}

export const withoutPlace = (places, id) => places.filter((p) => p.id !== id);
