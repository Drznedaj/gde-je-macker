// Filter chip rules (story 083). Each chip goes on or off by itself; all five may be off.
// Within a group (kind, species) none on and both on mean the same: no filter.

export const chipsFromParams = (params) => {
  const chips = { lost: true, found: false, dog: false, cat: false, days7: false };
  if (params.has('kind')) { chips.lost = params.get('kind') !== 'found'; chips.found = params.get('kind') !== 'lost'; }
  if (params.has('species')) { chips.dog = params.get('species') === 'dog'; chips.cat = params.get('species') === 'cat'; }
  if (params.get('days') === '7') chips.days7 = true;
  return chips;
};

// The one value of a pair that is on, or undefined when none or both are on (= no filter).
export const pick = (chips, a, b) => (chips[a] === chips[b] ? undefined : chips[a] ? a : b);

export const apiKind = (chips) => pick(chips, 'lost', 'found');
export const chipSpecies = (chips) => pick(chips, 'dog', 'cat');

// Kinds the map and list draw: none or both on = both kinds, the same set the API request returns.
export const listKinds = (chips) => (apiKind(chips) ? [apiKind(chips)] : ['lost', 'found']);

// Tapping a chip flips only that chip.
export const toggleChip = (chips, key) => ({ ...chips, [key]: !chips[key] });
