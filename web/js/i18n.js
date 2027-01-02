import { DEFAULT_LANG, LANGS, legalPath } from './config.js';
import { langFromSearch } from './inapp.js';

const dicts = {};
let lang = DEFAULT_LANG;
const KEY = 'gjm.lang';

export async function initI18n() {
  let saved = null;
  try { saved = localStorage.getItem(KEY); } catch { /* storage blocked: the language is not remembered */ }
  const fromUrl = langFromSearch(location.search, LANGS); // story 077: set by the "open in browser" links
  lang = fromUrl.lang ?? (LANGS.includes(saved) ? saved : DEFAULT_LANG);
  if (fromUrl.lang) { // the address wins once: save it, then drop it so a later language choice sticks
    // Story 075: a link from a city page (?city=) uses the script of that page for this visit only; the saved language stays.
    if (!new URLSearchParams(location.search).has('city')) {
      try { localStorage.setItem(KEY, fromUrl.lang); } catch { /* storage blocked */ }
    }
    history.replaceState(history.state, '', `${location.pathname}${fromUrl.search}${location.hash}`);
  }
  await Promise.all(LANGS.map(async (l) => {
    dicts[l] = await (await fetch(new URL(`../i18n/${l}.json`, import.meta.url))).json();
  }));
  apply();
}

export const getLang = () => lang;

export function setLang(l) {
  if (!LANGS.includes(l)) return;
  lang = l;
  try { localStorage.setItem(KEY, l); } catch { /* storage blocked: the choice holds until the page is closed */ }
  apply();
  document.dispatchEvent(new CustomEvent('langchange'));
}

export function t(key, vars = {}) {
  const s = dicts[lang]?.[key] ?? dicts.en?.[key] ?? key;
  return s.replace(/\{(\w+)\}/g, (_, k) => vars[k] ?? '');
}

/** Story 113: text with the right number form. Picks `<key>.one/.few/.other` by the language's plural rules;
 *  without Intl.PluralRules (or a missing form) it shows the base key text, as before. */
export function tn(key, n, vars = {}) {
  let form = null;
  try { form = new Intl.PluralRules(lang === 'en' ? 'en' : lang).select(n); } catch { /* no plural rules: base text */ }
  const all = [dicts[lang], dicts.en];
  const full = form && all.some((d) => d?.[`${key}.${form}`] != null) ? `${key}.${form}` : key;
  return t(full, { n, ...vars });
}

export function apply(root = document) {
  document.documentElement.lang = lang === 'en' ? 'en' : lang === 'sr-Cyrl' ? 'sr-Cyrl' : 'sr-Latn';
  root.querySelectorAll('[data-i18n]').forEach((el) => { el.textContent = t(el.dataset.i18n); });
  root.querySelectorAll('[data-i18n-label]').forEach((el) => { el.setAttribute('aria-label', t(el.dataset.i18nLabel)); });
  // Story 084: links to the privacy and terms pages point at the page in the current language.
  root.querySelectorAll('a[data-legal]').forEach((a) => { a.href = legalPath(a.dataset.legal, lang); });
}

/** A link to the privacy or terms page. Opens in a new tab so a half-typed post or message is not lost. */
export function legalLink(kind) {
  const a = document.createElement('a');
  a.dataset.legal = kind;
  a.dataset.i18n = `legal.${kind}`;
  a.href = legalPath(kind, lang);
  a.target = '_blank';
  a.rel = 'noopener';
  a.textContent = t(`legal.${kind}`);
  return a;
}

export function formatDate(iso) {
  const loc = lang === 'en' ? 'en-GB' : lang === 'sr-Cyrl' ? 'sr-Cyrl-RS' : 'sr-Latn-RS';
  return new Date(iso).toLocaleDateString(loc, { day: 'numeric', month: 'short', year: 'numeric' });
}
