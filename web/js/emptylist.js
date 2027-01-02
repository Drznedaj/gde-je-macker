// Story 114: what the list panel shows under "No posts in this area": a line about found (or lost) pets nearby and a clearly marked example card.
// The example is not a post: no id, no link, no button, no map pin, no statistics event.

export const EXAMPLE_PHOTO = 'img/example-cat.jpg';

/** The kind that is NOT on, when exactly one of the two kind chips is on; else null. */
export const otherKind = (chips) => (chips.lost === chips.found ? null : chips.lost ? 'found' : 'lost');

/** One question per area and filters: the key says whether it was asked already. */
export const nearbyKey = (bbox, species, days7, kind) => [bbox.join(','), species ?? '', days7 ? 7 : 0, kind].join('|');

/** "There are 2 found pets in this area." in the right number form. */
export const nearbyText = (tn, kind, n) => tn(`empty.${kind}`, n);

/** The example card. `el(tag, props, ...kids)` builds nodes. */
export function exampleCard(t, el) {
  const thumb = el('span', { className: 'thumb' }, el('img', { src: EXAMPLE_PHOTO, alt: t('empty.ex.alt'), width: 76, height: 76, decoding: 'async' }));
  const card = el('div', { className: 'item ex-card', role: 'group' },
    thumb,
    el('span', { className: 'body' },
      el('span', { className: 'head' }, el('b', {}, t('empty.ex.name')), el('span', { className: 'tag example' }, t('empty.ex.tag'))),
      el('small', { className: 'what' }, t('empty.ex.what')),
      el('small', { className: 'chipped' }, `${t('chipped')}: ${t('chipped.unknown')}`),
      el('small', { className: 'where' }, t('empty.ex.where'))));
  card.setAttribute('aria-label', `${t('empty.ex.tag')}: ${t('empty.ex.title')}`); // read before the content: "Example: This is what a post looks like"
  return card;
}

/**
 * host: the container in index.html. count(kind, signal) answers how many posts of that kind are in the same area with the same filters.
 * onShow(kind) is the tap on "Show".
 */
export function createEmptyList({ host, t, tn, el, count, onShow }) {
  let lang = null;
  let line = null;
  let card = null;
  let nearby = null; // { kind, n }
  let key = null;
  let done = false;
  let ctl = null;
  let shownNearby = null;

  const build = (l) => {
    lang = l;
    const title = el('p', { className: 'ex-title' }, t('empty.ex.title'));
    const c = exampleCard(t, el);
    card = el('div', { className: 'ex-wrap' }, title, c);
    shownNearby = undefined;
    host.replaceChildren(...[line, card].filter(Boolean));
  };
  const paintLine = () => {
    const sig = nearby ? `${lang}|${nearby.kind}|${nearby.n}` : null;
    if (sig === shownNearby) return;
    shownNearby = sig;
    line?.remove();
    line = null;
    if (!nearby) return;
    const btn = el('button', { type: 'button', className: 'ex-show' }, t('empty.show'));
    const k = nearby.kind;
    btn.addEventListener('click', () => onShow(k));
    line = el('p', { className: 'ex-found' }, el('span', {}, nearbyText(tn, k, nearby.n)), ' ', btn);
    host.prepend(line);
  };

  function cancel() {
    ctl?.abort();
    ctl = null;
    if (!done) key = null; // an aborted question is asked again for the same area
  }

  return {
    /** The list is empty after a server answer. `q` = { bbox, species, days7 }; `other` = kind to ask for, or null. */
    show({ other, q, l }) {
      host.hidden = false;
      if (!card || l !== lang) build(l);
      if (!other) { cancel(); key = null; nearby = null; paintLine(); return; }
      const k = nearbyKey(q.bbox, q.species, q.days7, other);
      if (k === key) { paintLine(); return; }
      cancel();
      key = k;
      done = false;
      const mine = new AbortController();
      ctl = mine;
      count(other, mine.signal).then((n) => {
        if (ctl !== mine) return;
        done = true;
        nearby = n > 0 ? { kind: other, n } : null;
        paintLine();
      }, () => {
        if (ctl !== mine) return;
        done = true; // a failure is not retried; the line is simply not there
        nearby = null;
        paintLine();
      });
      paintLine();
    },
    /** A post list with posts, or an error: nothing of this shows. */
    hide() {
      cancel();
      key = null; nearby = null; line = null; card = null; lang = null; shownNearby = null;
      host.replaceChildren();
      host.hidden = true;
    },
    /** The map moved: the question is cancelled, what is on screen stays. */
    cancel,
  };
}
