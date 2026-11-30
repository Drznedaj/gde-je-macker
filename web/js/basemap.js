// Light basemap style for the Protomaps v4 tile schema (layers: earth, landuse, natural, water, roads,
// buildings, boundaries, places). Committed as plain JS so there is no npm runtime dependency.
// It can be replaced by `@protomaps/basemaps` output (flavor "light") without touching main.js.
const FONT = ['Noto Sans Regular'];
const SRC = 'protomaps';

// Label expression per app language (story 010).
export function labelExpr(lang) {
  if (lang === 'sr-Cyrl') return ['coalesce', ['get', 'name:sr'], ['get', 'name']];
  if (lang === 'en') return ['coalesce', ['get', 'name:en'], ['get', 'name']];
  return ['coalesce', ['get', 'name:sr-Latn'], ['get', 'name:sr_Latn'], ['get', 'name']];
}

// Ids of layers whose text-field follows the language.
export const LABEL_LAYERS = ['places_locality', 'places_sub', 'places_region', 'roads_label'];

const road = (id, kinds, color, width) => ({
  id, type: 'line', source: SRC, 'source-layer': 'roads',
  filter: ['all', ['in', ['get', 'kind'], ['literal', kinds]], ['!=', ['get', 'kind_detail'], 'service']],
  layout: { 'line-cap': 'round', 'line-join': 'round' },
  paint: { 'line-color': color, 'line-width': ['interpolate', ['exponential', 1.6], ['zoom'], 5, width * 0.3, 10, width, 16, width * 8] },
});

export function buildBasemapStyle({ glyphs, tilesUrl, lang }) {
  const bg = { id: 'background', type: 'background', paint: { 'background-color': '#e8ecef' } };
  if (!tilesUrl) return { version: 8, glyphs, sources: {}, layers: [bg] };
  const text = labelExpr(lang);
  return {
    version: 8,
    glyphs,
    sources: { [SRC]: { type: 'vector', url: `pmtiles://${tilesUrl}`, maxzoom: 15 } },
    layers: [
      bg,
      { id: 'earth', type: 'fill', source: SRC, 'source-layer': 'earth', paint: { 'fill-color': '#f4f1ea' } },
      { id: 'landuse_green', type: 'fill', source: SRC, 'source-layer': 'landuse',
        filter: ['in', ['get', 'kind'], ['literal', ['park', 'forest', 'wood', 'nature_reserve', 'grassland', 'cemetery', 'golf_course', 'pitch', 'recreation_ground']]],
        paint: { 'fill-color': '#d4e6c3' } },
      { id: 'natural_green', type: 'fill', source: SRC, 'source-layer': 'natural',
        filter: ['in', ['get', 'kind'], ['literal', ['wood', 'forest', 'scrub', 'grassland', 'heath']]],
        paint: { 'fill-color': '#d4e6c3' } },
      { id: 'water', type: 'fill', source: SRC, 'source-layer': 'water', paint: { 'fill-color': '#a8cfe8' } },
      { id: 'buildings', type: 'fill', source: SRC, 'source-layer': 'buildings', minzoom: 14,
        paint: { 'fill-color': '#e0dcd2', 'fill-outline-color': '#cfc9bb' } },
      road('roads_minor', ['minor_road', 'other'], '#ffffff', 0.6),
      road('roads_medium', ['medium_road'], '#ffffff', 1.0),
      road('roads_major', ['major_road'], '#fbe3a6', 1.4),
      road('roads_highway', ['highway'], '#f6c36b', 1.8),
      { id: 'boundaries_country', type: 'line', source: SRC, 'source-layer': 'boundaries',
        filter: ['<=', ['get', 'kind_detail'], 2], paint: { 'line-color': '#9b8fb0', 'line-width': 1.2, 'line-dasharray': [3, 2] } },
      { id: 'roads_label', type: 'symbol', source: SRC, 'source-layer': 'roads', minzoom: 14,
        filter: ['in', ['get', 'kind'], ['literal', ['highway', 'major_road', 'medium_road', 'minor_road']]],
        layout: { 'symbol-placement': 'line', 'text-field': text, 'text-font': FONT, 'text-size': 11 },
        paint: { 'text-color': '#555', 'text-halo-color': '#fff', 'text-halo-width': 1.5 } },
      { id: 'places_sub', type: 'symbol', source: SRC, 'source-layer': 'places', minzoom: 11,
        filter: ['in', ['get', 'kind'], ['literal', ['neighbourhood', 'macrohood']]],
        layout: { 'text-field': text, 'text-font': FONT, 'text-size': 11 },
        paint: { 'text-color': '#666', 'text-halo-color': '#fff', 'text-halo-width': 1.5 } },
      { id: 'places_locality', type: 'symbol', source: SRC, 'source-layer': 'places',
        filter: ['==', ['get', 'kind'], 'locality'],
        layout: { 'text-field': text, 'text-font': FONT, 'text-size': ['interpolate', ['linear'], ['zoom'], 5, 11, 12, 16] },
        paint: { 'text-color': '#333', 'text-halo-color': '#fff', 'text-halo-width': 1.5 } },
      { id: 'places_region', type: 'symbol', source: SRC, 'source-layer': 'places', maxzoom: 8,
        filter: ['in', ['get', 'kind'], ['literal', ['region', 'country']]],
        layout: { 'text-field': text, 'text-font': FONT, 'text-size': 12, 'text-transform': 'uppercase' },
        paint: { 'text-color': '#777', 'text-halo-color': '#fff', 'text-halo-width': 1.5 } },
    ],
  };
}
