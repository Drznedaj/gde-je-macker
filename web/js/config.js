// Single place for brand strings and map settings.
export const BRAND = {
  appName: 'Gde je Macker',
  tagline: { 'sr-Latn': 'Mapa izgubljenih i pronađenih ljubimaca', 'sr-Cyrl': 'Мапа изгубљених и пронађених љубимаца', en: 'Map of lost and found pets' },
};

export const DEFAULT_LANG = 'sr-Latn';
export const LANGS = ['sr-Latn', 'sr-Cyrl', 'en'];

export const MAP = {
  center: [20.46, 44.8], // Belgrade [lon, lat]
  zoom: 11,
  maxBounds: [[18.5, 42.1], [23.1, 46.3]], // Serbia, with margin
  // Self-hosted Protomaps tiles built by `make tiles` (gitignored). Empty means: show the "tiles not built" message.
  pmtilesUrl: 'tiles/serbia.pmtiles',
  glyphsUrl: 'assets/fonts/{fontstack}/{range}.pbf',
  attribution: '<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> · <a href="https://protomaps.com">Protomaps</a>',
};

// Rough Serbia box for the client-side pin check (the server does the exact check).
export const SERBIA_BOX = { south: 42.2, north: 46.2, west: 18.8, east: 23.05 };

export const API_BASE = '/api/v1';
export const DEBOUNCE_MS = 300;

// Web Push (owner notifications for private messages). Base64url VAPID public key; empty = notifications unavailable.
export const VAPID_PUBLIC_KEY = '';
