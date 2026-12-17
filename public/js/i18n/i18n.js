/**
 * Interface strings runtime loader: Catalan (default), Spanish, English.
 * Exposes window.ArriboI18n and dynamically loads only the active locale bundle
 * (/js/i18n/{ca,es,en}.js) on startup and on language switch.
 *
 * Static text stays in the HTML in Catalan. An element marked
 * data-i18n="key" (or data-i18n-placeholder / -title / -aria-label) keeps its
 * original Catalan text and takes the Spanish or English entry from STRINGS,
 * so the dictionary needs no Catalan for static text and switching back to
 * Catalan restores the HTML exactly. Text built in JavaScript uses t(key, vars),
 * which needs a Catalan entry too. A missing entry falls back to Catalan (when
 * loaded), then to the key. Changing language fires "arribo:lang" so pages can redraw.
 */
(function (global) {
  'use strict';

  const LANGS = ['ca', 'es', 'en'];
  const LABELS = { ca: 'CA', es: 'ES', en: 'EN' };
  const STORAGE_KEY = 'arribo_lang';
  const AUTO_DETECT = true;

  const STRINGS = {};
  const pendingLoads = {};

  function detectVersionQuery() {
    const doc = global.document;
    if (!doc) return '';
    const src = doc.currentScript?.getAttribute?.('src')
      || doc.currentScript?.src
      || doc.querySelector?.('script[src*="/js/i18n/i18n.js"]')?.getAttribute?.('src')
      || doc.querySelector?.('script[src*="/js/i18n.js"]')?.getAttribute?.('src')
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
      const saved = global.localStorage?.getItem(STORAGE_KEY);
      if (LANGS.includes(saved)) return saved;
    } catch { /* storage unavailable: default */ }
    if (AUTO_DETECT) {
      const candidates = Array.isArray(global.navigator?.languages) && global.navigator.languages.length
        ? global.navigator.languages
        : [global.navigator?.language || ''];
      for (const l of candidates) {
        const base = String(l || '').toLowerCase().split(/[-_]/)[0];
        if (LANGS.includes(base)) return base;
      }
    }
    return 'ca';
  }

  let lang = initialLang();
  let switchSeq = 0;

  // Consume any dictionaries registered before i18n.js ran.
  if (global.__ARRIBO_I18N_DICTS__ && typeof global.__ARRIBO_I18N_DICTS__ === 'object') {
    for (const code of LANGS) {
      if (global.__ARRIBO_I18N_DICTS__[code]) {
        STRINGS[code] = global.__ARRIBO_I18N_DICTS__[code];
      }
    }
    delete global.__ARRIBO_I18N_DICTS__;
  }

  function loadLocale(code) {
    if (!LANGS.includes(code)) return Promise.resolve(false);
    if (STRINGS[code]) return Promise.resolve(true);
    if (pendingLoads[code]) return pendingLoads[code];
    const doc = global.document;
    const container = doc?.head || doc?.documentElement;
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

  // [data attribute holding the key, element property it fills]
  const TARGETS = [
    ['i18n', 'textContent'],
    ['i18nPlaceholder', 'placeholder'],
    ['i18nTitle', 'title'],
    ['i18nAriaLabel', 'aria-label'],
    ['i18nHref', 'href']
  ];

  function attrSelector(attr) {
    return `[data-${attr.replace(/[A-Z]/g, c => `-${c.toLowerCase()}`)}]`;
  }

  function readTarget(el, prop) {
    if (prop === 'aria-label') return el.getAttribute?.('aria-label');
    if (prop === 'href') return el.getAttribute?.('href') ?? el.href;
    return el[prop];
  }

  function writeTarget(el, prop, value) {
    if (prop === 'aria-label') el.setAttribute('aria-label', value);
    else if (prop === 'href') {
      if (typeof el.setAttribute === 'function') el.setAttribute('href', value);
      el.href = value;
    } else el[prop] = value;
  }

  function snapshotOriginals(root = global.document) {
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
    try { global.localStorage?.setItem(STORAGE_KEY, next); } catch { /* keep it for this page only */ }
    I18n.apply();
    I18n.mountPickers();
    global.document?.dispatchEvent(new CustomEvent('arribo:lang', { detail: { lang } }));
  }

  const I18n = {
    langs: LANGS,
    get lang() { return lang; },

    /** Internal hook called by per-locale dictionary scripts (/js/i18n-*.js). */
    _register(code, dict) {
      if (LANGS.includes(code) && dict && typeof dict === 'object') {
        STRINGS[code] = dict;
      }
    },

    /** The string for key in the current language, with {name} filled from vars. */
    t(key, vars) {
      const s = STRINGS[lang]?.[key] ?? STRINGS.ca?.[key] ?? key;
      return vars ? s.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m)) : s;
    },

    /** "a", "a i b", "a, b i c" in the current language. */
    list(items) {
      const xs = items.filter(Boolean);
      if (xs.length <= 1) return xs[0] || '';
      return `${xs.slice(0, -1).join(', ')} ${I18n.t('list.and')} ${xs[xs.length - 1]}`;
    },

    /** Fills every marked element under root; Catalan restores the original HTML text. */
    apply(root = global.document) {
      if (!root) return;
      snapshotOriginals(root);
      for (const [attr, prop] of TARGETS) {
        const origKey = `${attr}Ca`;
        root.querySelectorAll(attrSelector(attr)).forEach(el => {
          const key = el.dataset[attr];
          const value = lang === 'ca' ? el.dataset[origKey] : (STRINGS[lang]?.[key] ?? el.dataset[origKey]);
          if (readTarget(el, prop) !== value) writeTarget(el, prop, value);
        });
      }
      if (global.document) global.document.documentElement.lang = lang;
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

    /** Fills every <select data-lang-picker> with the languages and wires it. */
    mountPickers() {
      global.document?.querySelectorAll('select[data-lang-picker]').forEach(sel => {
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

  global.ArriboI18n = I18n;

  const start = () => {
    if (global.document) global.document.documentElement.lang = lang;
    if (STRINGS[lang]) {
      I18n.apply();
      I18n.mountPickers();
      return;
    }
    snapshotOriginals();
    I18n.mountPickers();
  };

  if (global.document) start();
  if (global.document?.readyState === 'loading') {
    global.document.addEventListener('DOMContentLoaded', start);
  }

  if (!STRINGS[lang]) {
    const bootLang = lang;
    const bootSeq = switchSeq;
    I18n.ready = loadLocale(bootLang).then(ok => {
      if (!ok || bootSeq !== switchSeq || lang !== bootLang) return;
      I18n.apply();
      I18n.mountPickers();
      global.document?.dispatchEvent(new CustomEvent('arribo:lang', { detail: { lang } }));
    });
  } else {
    I18n.ready = Promise.resolve();
  }
})(window);
