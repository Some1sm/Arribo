/**
 * Interface strings runtime loader: Catalan (default), Spanish, English.
 * Exports ArriboI18n and dynamically loads non-default locale modules
 * (/js/i18n/{es,en}.js) on startup and on language switch.
 */
import { dict as caDict } from './ca.js';

const LANGS = ['ca', 'es', 'en'];
const LABELS = { ca: 'CA', es: 'ES', en: 'EN' };
const STORAGE_KEY = 'arribo_lang';
const AUTO_DETECT = true;

const STRINGS = {};
const pendingLoads = {};

if (caDict && typeof caDict === 'object') {
  STRINGS.ca = caDict;
}

function detectVersionQuery() {
  const doc = typeof document !== 'undefined' ? document : null;
  if (!doc) return '';
  const src = doc.currentScript?.getAttribute?.('src')
    || doc.currentScript?.src
    || doc.querySelector?.('script[src*="/js/i18n/i18n.js"]')?.getAttribute?.('src')
    || doc.querySelector?.('script[src*="/js/i18n.js"]')?.getAttribute?.('src')
    || doc.querySelector?.('script[type="module"][src*="?v="]')?.getAttribute?.('src')
    || '';
  const q = src.indexOf('?');
  return q >= 0 ? src.slice(q) : '';
}

const versionQuery = detectVersionQuery();

function localeUrl(code) {
  return `/js/i18n/${code}.js${versionQuery}`;
}

function initialLang() {
  try {
    const saved = typeof localStorage !== 'undefined' ? localStorage?.getItem(STORAGE_KEY) : null;
    if (LANGS.includes(saved)) return saved;
  } catch { /* storage unavailable: default */ }
  if (AUTO_DETECT && typeof navigator !== 'undefined') {
    const candidates = Array.isArray(navigator?.languages) && navigator.languages.length
      ? navigator.languages
      : [navigator?.language || ''];
    for (const l of candidates) {
      const base = String(l || '').toLowerCase().split(/[-_]/)[0];
      if (LANGS.includes(base)) return base;
    }
  }
  return 'ca';
}

let lang = initialLang();
let switchSeq = 0;

// Consume any dictionaries pre-registered by test harnesses before i18n.js ran.
if (typeof globalThis !== 'undefined' && globalThis.__ARRIBO_I18N_DICTS__ && typeof globalThis.__ARRIBO_I18N_DICTS__ === 'object') {
  for (const code of LANGS) {
    if (globalThis.__ARRIBO_I18N_DICTS__[code]) {
      STRINGS[code] = globalThis.__ARRIBO_I18N_DICTS__[code];
    }
  }
  delete globalThis.__ARRIBO_I18N_DICTS__;
}

function isRealBrowserDom(doc) {
  return typeof HTMLElement === 'function' && doc?.head instanceof HTMLElement;
}

function loadLocale(code) {
  if (!LANGS.includes(code)) return Promise.resolve(false);
  if (STRINGS[code]) return Promise.resolve(true);
  if (pendingLoads[code]) return pendingLoads[code];
  const doc = typeof document !== 'undefined' ? document : null;
  const container = doc?.head || doc?.documentElement;

  if (isRealBrowserDom(doc)) {
    const url = localeUrl(code);
    const promise = import(/* @vite-ignore */ url)
      .then((mod) => {
        delete pendingLoads[code];
        const loaded = mod?.dict || mod?.default;
        if (loaded && typeof loaded === 'object') {
          STRINGS[code] = loaded;
          return true;
        }
        return Boolean(STRINGS[code]);
      })
      .catch(() => {
        delete pendingLoads[code];
        return false;
      });
    pendingLoads[code] = promise;
    return promise;
  }

  if (!doc?.createElement || !container?.appendChild) {
    return Promise.resolve(false);
  }
  const promise = new Promise(resolve => {
    const script = doc.createElement('script');
    script.src = localeUrl(code);
    script.async = true;
    script.onload = () => {
      delete pendingLoads[code];
      resolve(Boolean(STRINGS[code]));
    };
    script.onerror = () => {
      delete pendingLoads[code];
      resolve(false);
    };
    container.appendChild(script);
  });
  pendingLoads[code] = promise;
  return promise;
}

const TARGETS = [
  ['i18n', 'textContent'],
  ['i18nPlaceholder', 'placeholder'],
  ['i18nTitle', 'title'],
  ['i18nAriaLabel', 'aria-label']
];

function attrSelector(attr) {
  return `[data-${attr.replace(/[A-Z]/g, c => `-${c.toLowerCase()}`)}]`;
}

function readTarget(el, prop) {
  return prop === 'aria-label' ? el.getAttribute?.('aria-label') : el[prop];
}

function writeTarget(el, prop, value) {
  if (prop === 'aria-label') el.setAttribute('aria-label', value);
  else el[prop] = value;
}

function snapshotOriginals(root = (typeof document !== 'undefined' ? document : null)) {
  if (!root?.querySelectorAll) return;
  for (const [attr, prop] of TARGETS) {
    const origKey = `${attr}Ca`;
    root.querySelectorAll(attrSelector(attr)).forEach(el => {
      if (el.dataset[origKey] === undefined) {
        el.dataset[origKey] = readTarget(el, prop) ?? '';
      }
    });
  }
}

function commitLang(next) {
  lang = next;
  try { localStorage?.setItem(STORAGE_KEY, next); } catch { /* keep it for this page only */ }
  I18n.apply();
  I18n.mountPickers();
  if (typeof document !== 'undefined') {
    document.dispatchEvent(new CustomEvent('arribo:lang', { detail: { lang } }));
  }
}

const I18n = {
  langs: LANGS,
  get lang() { return lang; },

  _register(code, dict) {
    if (LANGS.includes(code) && dict && typeof dict === 'object') {
      STRINGS[code] = dict;
    }
  },

  t(key, vars) {
    const s = STRINGS[lang]?.[key] ?? STRINGS.ca?.[key] ?? key;
    return vars ? s.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m)) : s;
  },

  list(items) {
    const xs = items.filter(Boolean);
    if (xs.length <= 1) return xs[0] || '';
    return `${xs.slice(0, -1).join(', ')} ${I18n.t('list.and')} ${xs[xs.length - 1]}`;
  },

  apply(root = (typeof document !== 'undefined' ? document : null)) {
    if (!root || typeof root.querySelectorAll !== 'function') return;
    snapshotOriginals(root);
    for (const [attr, prop] of TARGETS) {
      const origKey = `${attr}Ca`;
      root.querySelectorAll(attrSelector(attr)).forEach(el => {
        const key = el.dataset[attr];
        const value = lang === 'ca' ? el.dataset[origKey] : (STRINGS[lang]?.[key] ?? el.dataset[origKey]);
        if (readTarget(el, prop) !== value) writeTarget(el, prop, value);
      });
    }
    if (typeof document !== 'undefined' && document?.documentElement) document.documentElement.lang = lang;
  },

  setLang(next) {
    if (!LANGS.includes(next)) return;
    if (next === lang && STRINGS[next]) return;
    const seq = ++switchSeq;
    if (STRINGS[next]) {
      commitLang(next);
      return;
    }
    return loadLocale(next).then(ok => {
      if (seq !== switchSeq) return;
      if (!ok) {
        I18n.mountPickers();
        return;
      }
      commitLang(next);
    });
  },

  mountPickers() {
    if (typeof document === 'undefined' || typeof document?.querySelectorAll !== 'function') return;
    document.querySelectorAll('select[data-lang-picker]').forEach(sel => {
      if (!sel.options.length) {
        sel.innerHTML = LANGS.map(l => `<option value="${l}">${LABELS[l]}</option>`).join('');
        sel.addEventListener('change', () => I18n.setLang(sel.value));
      }
      sel.value = lang;
      sel.setAttribute('aria-label', I18n.t('lang.label'));
      sel.title = I18n.t('lang.label');
    });
  }
};

const start = () => {
  if (typeof document !== 'undefined' && document?.documentElement) document.documentElement.lang = lang;
  if (STRINGS[lang]) {
    I18n.apply();
    I18n.mountPickers();
    return;
  }
  snapshotOriginals();
  I18n.mountPickers();
};

if (typeof document !== 'undefined' && document) {
  start();
  if (document.readyState === 'loading' && typeof document.addEventListener === 'function') {
    document.addEventListener('DOMContentLoaded', start);
  }
}

if (!STRINGS[lang]) {
  const bootLang = lang;
  const bootSeq = switchSeq;
  I18n.ready = loadLocale(bootLang).then(ok => {
    if (!ok || bootSeq !== switchSeq || lang !== bootLang) return;
    I18n.apply();
    I18n.mountPickers();
    if (typeof document !== 'undefined') {
      document.dispatchEvent(new CustomEvent('arribo:lang', { detail: { lang } }));
    }
  });
} else {
  I18n.ready = Promise.resolve();
}

export const ArriboI18n = I18n;
export default I18n;
