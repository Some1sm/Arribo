/**
 * Interface strings runtime loader: Catalan (default), Spanish, English.
 * Exposes window.ArriboI18n and dynamically loads only the active locale
 * namespaces (/js/i18n/<ns>/{ca,es,en}.js) declared on <html data-i18n-namespaces>
 * on startup and on language switch.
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
  const ALLOWED_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static'];
  const LABELS = { ca: 'CA', es: 'ES', en: 'EN' };
  const STORAGE_KEY = 'arribo_lang';
  const AUTO_DETECT = true;

  const STRINGS = {};
  const loadedNamespaces = { ca: new Set(), es: new Set(), en: new Set() };
  const registerCalls = { ca: 0, es: 0, en: 0 };
  const manualRegistered = new Set();
  const pendingLoads = {};

  function detectVersionQuery() {
    const doc = global.document;
    if (!doc) return '';
    const src = doc.currentScript?.getAttribute?.('src')
      || doc.currentScript?.src
      || doc.querySelector?.('script[src*="/js/i18n/i18n.js"]')?.getAttribute?.('src')
      || doc.querySelector?.('script[src*="/js/bundles/common.bundle.js"]')?.getAttribute?.('src')
      || '';
    const q = src.indexOf('?');
    return q >= 0 ? src.slice(q) : '';
  }

  function detectNamespaces() {
    const root = global.document?.documentElement;
    const raw = root?.getAttribute?.('data-i18n-namespaces')
      || root?.dataset?.i18nNamespaces
      || '';
    const parsed = [];
    for (const part of String(raw).trim().split(/\s+/)) {
      if (ALLOWED_NAMESPACES.includes(part) && !parsed.includes(part)) {
        parsed.push(part);
      }
    }
    return parsed.length ? parsed : ['common'];
  }

  const versionQuery = detectVersionQuery();
  const pageNamespaces = detectNamespaces();

  function localeUrl(ns, code) {
    return `/js/i18n/${ns}/${code}.js${versionQuery}`;
  }

  function isLocaleReady(code) {
    if (!STRINGS[code]) return false;
    if (manualRegistered.has(code)) return true;
    return pageNamespaces.every(ns => loadedNamespaces[code].has(ns));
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

  // Consume any dictionaries registered before public/js/i18n/i18n.js ran.
  if (global.__ARRIBO_I18N_DICTS__ && typeof global.__ARRIBO_I18N_DICTS__ === 'object') {
    for (const code of LANGS) {
      const pre = global.__ARRIBO_I18N_DICTS__[code];
      if (pre && typeof pre === 'object') {
        STRINGS[code] = Object.assign(STRINGS[code] || {}, pre);
        for (const ns of pageNamespaces) loadedNamespaces[code].add(ns);
      }
    }
    delete global.__ARRIBO_I18N_DICTS__;
  }

  function loadNamespaceScript(ns, code, doc, container) {
    return new Promise(resolve => {
      const script = doc.createElement('script');
      script.src = localeUrl(ns, code);
      script.async = true;
      script.onload = () => resolve(true);
      script.onerror = () => {
        if (typeof script.remove === 'function') script.remove();
        else script.parentNode?.removeChild?.(script);
        resolve(false);
      };
      container.appendChild(script);
    });
  }

  function loadLocale(code) {
    if (!LANGS.includes(code)) return Promise.resolve(false);
    if (isLocaleReady(code)) return Promise.resolve(true);
    if (pendingLoads[code]) return pendingLoads[code];
    const doc = global.document;
    const container = doc?.head || doc?.documentElement;
    if (!doc?.createElement || !container?.appendChild) {
      return Promise.resolve(false);
    }
    const missing = pageNamespaces.filter(ns => !loadedNamespaces[code].has(ns));
    if (!missing.length) return Promise.resolve(Boolean(STRINGS[code]));
    const beforeCalls = registerCalls[code];
    const promise = Promise.all(
      missing.map(ns => loadNamespaceScript(ns, code, doc, container))
    ).then(results => {
      delete pendingLoads[code];
      const ok = results.every(Boolean) && (registerCalls[code] - beforeCalls >= missing.length);
      if (ok) {
        for (const ns of missing) loadedNamespaces[code].add(ns);
      }
      return ok;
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
    ['i18nHref', 'href'],
    ['i18nTooltip', 'data-tooltip']
  ];

  function attrSelector(attr) {
    return `[data-${attr.replace(/[A-Z]/g, c => `-${c.toLowerCase()}`)}]`;
  }

  function matchedElements(root, selector) {
    const out = [];
    if (typeof root?.matches === 'function' && root.matches(selector)) out.push(root);
    if (typeof root?.querySelectorAll === 'function') {
      root.querySelectorAll(selector).forEach(el => out.push(el));
    }
    return out;
  }

  function readTarget(el, prop) {
    if (prop === 'aria-label' || prop === 'data-tooltip') return el.getAttribute?.(prop);
    if (prop === 'href') return el.getAttribute?.('href') ?? el.href;
    return el[prop];
  }

  function writeTarget(el, prop, value) {
    if (prop === 'aria-label' || prop === 'data-tooltip') el.setAttribute(prop, value);
    else if (prop === 'href') {
      if (typeof el.setAttribute === 'function') el.setAttribute('href', value);
      el.href = value;
    } else el[prop] = value;
  }

  function snapshotOriginals(root = global.document) {
    if (!root?.querySelectorAll && typeof root?.matches !== 'function') return;
    for (const [attr, prop] of TARGETS) {
      const origKey = `${attr}Ca`;
      const origKeyName = `${attr}CaKey`;
      matchedElements(root, attrSelector(attr)).forEach(el => {
        if (el.dataset[origKey] === undefined) {
          el.dataset[origKey] = readTarget(el, prop) ?? '';
          el.dataset[origKeyName] = el.dataset[attr] ?? '';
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
    get namespaces() { return [...pageNamespaces]; },

    /** Internal hook called by per-namespace dictionary scripts (/js/i18n/<ns>/<lang>.js). */
    _register(code, dict) {
      if (LANGS.includes(code) && dict && typeof dict === 'object') {
        STRINGS[code] = Object.assign(STRINGS[code] || {}, dict);
        registerCalls[code]++;
        if (!pendingLoads[code]) {
          manualRegistered.add(code);
          if (code === lang && global.document) {
            I18n.apply();
            I18n.mountPickers();
          }
        }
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
        const origKeyName = `${attr}CaKey`;
        matchedElements(root, attrSelector(attr)).forEach(el => {
          if (prop === 'aria-label' && typeof el.getAttribute === 'function' && el.getAttribute('aria-label') === null) return;
          const key = el.dataset[attr];
          const sameKey = el.dataset[origKeyName] === undefined || el.dataset[origKeyName] === key;
          const caFallback = sameKey ? el.dataset[origKey] : (STRINGS.ca?.[key] ?? el.dataset[origKey]);
          const value = lang === 'ca' ? caFallback : (STRINGS[lang]?.[key] ?? caFallback);
          if (readTarget(el, prop) !== value) writeTarget(el, prop, value);
        });
      }
      if (global.document) global.document.documentElement.lang = lang;
    },

    setLang(next) {
      if (!LANGS.includes(next)) return;
      if (next === lang && isLocaleReady(next)) return;
      const seq = ++switchSeq;
      if (isLocaleReady(next)) {
        commitLang(next);
        return;
      }
      return loadLocale(next).then(ok => {
        if (seq !== switchSeq) return;
        if (!ok) {
          I18n.mountPickers();
          const rawMsg = I18n.t('pwa.langOfflineError');
          const message = !rawMsg || rawMsg === 'pwa.langOfflineError'
            ? "Cal connexió per canviar d'idioma."
            : rawMsg;
          global.TransitUtils?.announceStatus?.(message, 'assertive');
          if (typeof CustomEvent === 'function') {
            global.document?.dispatchEvent?.(new CustomEvent('arribo:lang-error', {
              detail: { lang: next, currentLang: lang, message }
            }));
          }
          return;
        }
        commitLang(next);
      });
    },

    /** Fills every <select data-lang-picker> with the languages and wires it. */
    mountPickers() {
      const pickerLabel = STRINGS[lang]?.['lang.label'] ?? STRINGS.ca?.['lang.label'];
      global.document?.querySelectorAll('select[data-lang-picker]').forEach(sel => {
        if (!sel.options.length) {
          sel.innerHTML = LANGS.map(l => `<option value="${l}">${LABELS[l]}</option>`).join('');
          sel.addEventListener('change', () => I18n.setLang(sel.value));
        }
        sel.value = lang;
        if (pickerLabel) {
          sel.setAttribute('aria-label', pickerLabel);
          sel.title = pickerLabel;
        }
      });
    }
  };

  global.ArriboI18n = I18n;

  const start = () => {
    if (global.document) global.document.documentElement.lang = lang;
    if (isLocaleReady(lang)) {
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

  if (!isLocaleReady(lang)) {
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
