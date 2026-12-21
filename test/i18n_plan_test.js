const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function loadI18nAndUtils(opts = {}) {
  const listeners = new Map();
  const elements = new Map();
  const staticEls = opts.staticEls || [];
  for (const el of staticEls) {
    if (el && el.id) elements.set(el.id, el);
  }

  function makeEl(id) {
    return {
      id,
      hidden: true,
      textContent: '',
      title: '',
      dataset: {},
      classList: {
        _set: new Set(),
        toggle(cls, force) {
          if (force) this._set.add(cls);
          else this._set.delete(cls);
        },
        contains(cls) {
          return this._set.has(cls);
        }
      },
      getAttribute() { return null; },
      setAttribute() {},
      removeAttribute() {},
      querySelectorAll() { return []; },
      addEventListener() {}
    };
  }

  const namespaces = opts.namespaces || ['common', 'main'];
  const loadedScripts = [];
  const headChildren = [];
  const currentScript = {
    src: '/js/i18n/i18n.js?v=9.4.231',
    getAttribute(attr) { return attr === 'src' ? this.src : null; }
  };

  const documentObj = {
    readyState: opts.readyState || 'complete',
    currentScript,
    documentElement: {
      lang: 'ca',
      getAttribute(attr) {
        if (attr === 'data-i18n-namespaces') return namespaces.join(' ');
        return null;
      },
      setAttribute() {}
    },
    head: {
      appendChild(el) {
        headChildren.push(el);
        const match = String(el.src || '').match(/\/js\/i18n\/(common|main|dades|plan|static)\/(ca|es|en)\.js(?:\?.*)?$/);
        loadedScripts.push(el.src);
        if (match && !opts.failScriptLoad) {
          const runScript = () => {
            const localeFile = fl.I18N_NAMESPACE_FILE(match[1], match[2]);
            vm.runInContext(fl.read(localeFile), sandbox, { filename: localeFile });
            if (typeof el.onload === 'function') el.onload();
          };
          if (opts.asyncScriptLoad) {
            Promise.resolve().then(runScript);
          } else {
            runScript();
          }
        } else if (typeof el.onerror === 'function') {
          if (opts.asyncScriptLoad) {
            Promise.resolve().then(() => el.onerror());
          } else {
            el.onerror();
          }
        }
        return el;
      }
    },
    createElement(tag) {
      return { tagName: tag.toUpperCase(), src: '', async: false, onload: null, onerror: null };
    },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    querySelector(sel) {
      if (sel === 'script[src*="/js/i18n/i18n.js"]') return currentScript;
      return null;
    },
    querySelectorAll(sel) {
      if (sel === '[data-i18n]') return staticEls.filter(el => el.dataset?.i18n !== undefined);
      if (sel === '[data-i18n-placeholder]') return staticEls.filter(el => el.dataset?.i18nPlaceholder !== undefined);
      if (sel === '[data-i18n-title]') return staticEls.filter(el => el.dataset?.i18nTitle !== undefined);
      if (sel === '[data-i18n-aria-label]') return staticEls.filter(el => el.dataset?.i18nAriaLabel !== undefined);
      if (sel === '[data-i18n-href]') return staticEls.filter(el => el.dataset?.i18nHref !== undefined);
      if (sel === '[data-i18n-tooltip]') return staticEls.filter(el => el.dataset?.i18nTooltip !== undefined);
      return [];
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of listeners.get(ev.type) || []) fn(ev);
    }
  };

  let fetchCalls = 0;
  const mockSchedule = {
    season: 'summer',
    seasonSource: 'calendar',
    seasonUntil: '2026-09-10'
  };

  const storageMap = new Map();
  if (opts.storedLang) storageMap.set('arribo_lang', opts.storedLang);

  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    Map,
    Set,
    RegExp,
    Intl,
    URLSearchParams,
    CustomEvent: class CustomEvent {
      constructor(type, init = {}) {
        this.type = type;
        this.detail = init.detail;
      }
    },
    localStorage: {
      _m: storageMap,
      getItem(k) { return this._m.has(k) ? this._m.get(k) : null; },
      setItem(k, v) { this._m.set(k, String(v)); }
    },
    navigator: {
      languages: opts.languages !== undefined ? opts.languages : ['ca-ES'],
      language: opts.language !== undefined ? opts.language : 'ca-ES'
    },
    location: { search: opts.search || '' },
    document: documentObj,
    addEventListener() {},
    fetch: async () => {
      fetchCalls++;
      return {
        ok: true,
        json: async () => ({ schedule: mockSchedule })
      };
    }
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;

  const langEvents = [];
  if (typeof opts.onLangEvent === 'function') {
    documentObj.addEventListener('arribo:lang', opts.onLangEvent);
  }
  documentObj.addEventListener('arribo:lang', ev => langEvents.push(ev.detail?.lang));

  vm.createContext(sandbox);
  if (!opts.i18nOnly) {
    fl.loadSharedUtils(sandbox);
  }
  const preloads = opts.preloadAllLocales ? ['ca', 'es', 'en'] : (opts.preloadLocales || []);
  for (const code of preloads) {
    for (const localeFile of fl.I18N_LOCALE_FILES(code, namespaces)) {
      vm.runInContext(fl.read(localeFile), sandbox, { filename: localeFile });
    }
  }
  vm.runInContext(fl.read(fl.I18N_ENGINE_FILE), sandbox, { filename: fl.I18N_ENGINE_FILE });

  return {
    sandbox,
    documentObj,
    loadedScripts,
    langEvents,
    getFetchCalls: () => fetchCalls,
    setMockSchedule(next) { Object.assign(mockSchedule, next); }
  };
}

function extractStringsTable(i18nSrc) {
  const sandbox = {
    window: {},
    document: {
      readyState: 'complete',
      documentElement: { lang: 'ca' },
      querySelectorAll: () => [],
      addEventListener: () => {},
      dispatchEvent: () => {}
    },
    localStorage: { getItem: () => null, setItem: () => {} },
    navigator: { languages: ['ca'], language: 'ca' },
    location: { search: '' },
    URLSearchParams,
    CustomEvent: class CustomEvent { constructor(t, i) { this.type = t; this.detail = i?.detail; } }
  };
  sandbox.window = sandbox;
  // Expose STRINGS and AUTO_DETECT for inspection
  const instrumented = i18nSrc.replace(
    'global.ArriboI18n =',
    'global.__STRINGS = STRINGS; global.__AUTO_DETECT = AUTO_DETECT; global.ArriboI18n ='
  );
  vm.createContext(sandbox);
  vm.runInContext(instrumented, sandbox, { filename: fl.I18N_ENGINE_FILE });
  const BY_NAMESPACE = {};
  for (const ns of fl.I18N_NAMESPACES) {
    BY_NAMESPACE[ns] = {};
    for (const code of ['ca', 'es', 'en']) {
      const localeFile = fl.I18N_NAMESPACE_FILE(ns, code);
      const nsSandbox = { window: {} };
      nsSandbox.window = nsSandbox;
      vm.createContext(nsSandbox);
      vm.runInContext(fl.read(localeFile), nsSandbox, { filename: localeFile });
      BY_NAMESPACE[ns][code] = nsSandbox.__ARRIBO_I18N_DICTS__[code];
      vm.runInContext(fl.read(localeFile), sandbox, { filename: localeFile });
    }
  }
  return { STRINGS: sandbox.__STRINGS, BY_NAMESPACE, AUTO_DETECT: sandbox.__AUTO_DETECT };
}

function placeholders(str) {
  return [...String(str).matchAll(/\{([a-zA-Z0-9_]+)\}/g)].map(m => m[1]).sort();
}

function stripOuterParens(expr) {
  let s = expr.trim();
  while (s.startsWith('(') && s.endsWith(')')) {
    let depth = 0;
    let quote = null;
    let esc = false;
    let wraps = true;
    for (let i = 0; i < s.length; i++) {
      const ch = s[i];
      if (quote) {
        if (esc) { esc = false; continue; }
        if (ch === '\\') { esc = true; continue; }
        if (ch === quote) quote = null;
        continue;
      }
      if (ch === '\'' || ch === '"' || ch === '`') { quote = ch; continue; }
      if (ch === '(') depth++;
      else if (ch === ')') {
        depth--;
        if (depth === 0 && i < s.length - 1) { wraps = false; break; }
      }
    }
    if (!wraps) break;
    s = s.slice(1, -1).trim();
  }
  return s;
}

function splitTopLevelTernary(expr) {
  let depth = 0;
  let quote = null;
  let esc = false;
  let qIdx = -1;
  let ternDepth = 0;
  for (let i = 0; i < expr.length; i++) {
    const ch = expr[i];
    if (quote) {
      if (esc) { esc = false; continue; }
      if (ch === '\\') { esc = true; continue; }
      if (ch === quote) quote = null;
      continue;
    }
    if (ch === '\'' || ch === '"' || ch === '`') { quote = ch; continue; }
    if (ch === '(' || ch === '[' || ch === '{') depth++;
    else if (ch === ')' || ch === ']' || ch === '}') depth--;
    else if (depth === 0) {
      if (ch === '?' && expr[i + 1] !== '?' && expr[i + 1] !== '.' && expr[i - 1] !== '?') {
        if (qIdx === -1) qIdx = i;
        ternDepth++;
      } else if (ch === ':' && qIdx !== -1) {
        ternDepth--;
        if (ternDepth === 0) {
          return [expr.slice(qIdx + 1, i), expr.slice(i + 1)];
        }
      }
    }
  }
  return null;
}

const I18N_KEY_LITERAL_RE = /^['"]([a-zA-Z0-9_]+\.[a-zA-Z0-9_.]+)['"]$/;

function extractKeysFromFirstArg(expr, out) {
  const s = stripOuterParens(expr);
  const direct = s.match(I18N_KEY_LITERAL_RE);
  if (direct) {
    out.add(direct[1]);
    return;
  }
  const tern = splitTopLevelTernary(s);
  if (tern) {
    extractKeysFromFirstArg(tern[0], out);
    extractKeysFromFirstArg(tern[1], out);
  }
}

function extractFirstCallArg(src, openParenIdx) {
  let depth = 1;
  let quote = null;
  let esc = false;
  for (let i = openParenIdx + 1; i < src.length; i++) {
    const ch = src[i];
    if (quote) {
      if (esc) { esc = false; continue; }
      if (ch === '\\') { esc = true; continue; }
      if (ch === quote) quote = null;
      continue;
    }
    if (ch === '/' && src[i + 1] === '/') {
      const nl = src.indexOf('\n', i + 2);
      i = nl === -1 ? src.length : nl;
      continue;
    }
    if (ch === '/' && src[i + 1] === '*') {
      const end = src.indexOf('*/', i + 2);
      i = end === -1 ? src.length : end + 1;
      continue;
    }
    if (ch === '\'' || ch === '"' || ch === '`') { quote = ch; continue; }
    if (ch === '(' || ch === '[' || ch === '{') depth++;
    else if (ch === ')' || ch === ']' || ch === '}') {
      depth--;
      if (depth === 0) return src.slice(openParenIdx + 1, i);
    } else if (ch === ',' && depth === 1) {
      return src.slice(openParenIdx + 1, i);
    }
  }
  return '';
}

function extractJsI18nKeys(src) {
  const keys = new Set();
  const callRe = /(?<![.\w])(?:this\.t|mapT|netT|tr|(?:window\.|global\.)?TransitUtils\??\.t|shared\.t|ArriboI18n\??\.t|t)\s*\(/g;
  for (const m of src.matchAll(callRe)) {
    const openIdx = m.index + m[0].length - 1;
    const firstArg = extractFirstCallArg(src, openIdx);
    extractKeysFromFirstArg(firstArg, keys);
  }
  return keys;
}

function decodeHtmlEntities(str) {
  return String(str)
    .replace(/&#x([0-9a-fA-F]+);/g, (_, hex) => String.fromCodePoint(parseInt(hex, 16)))
    .replace(/&#([0-9]+);/g, (_, dec) => String.fromCodePoint(parseInt(dec, 10)))
    .replace(/&nbsp;/g, '\u00a0')
    .replace(/&mdash;/g, '\u2014')
    .replace(/&ndash;/g, '\u2013')
    .replace(/&hellip;/g, '\u2026')
    .replace(/&amp;/g, '&')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, '\'');
}

function normalizeHtmlText(str) {
  return decodeHtmlEntities(str).replace(/\s+/g, ' ').trim();
}

function extractElementText(html, tag, afterOpenIdx) {
  const tokenRe = new RegExp(`<(\\/)?${tag}\\b[^>]*>`, 'gi');
  tokenRe.lastIndex = afterOpenIdx;
  let depth = 1;
  let m;
  while ((m = tokenRe.exec(html)) !== null) {
    if (m[1]) {
      depth--;
      if (depth === 0) {
        return html.slice(afterOpenIdx, m.index).replace(/<[^>]+>/g, '');
      }
    } else if (!m[0].endsWith('/>')) {
      depth++;
    }
  }
  return null;
}

async function run() {
  const i18nSrc = fl.read(fl.I18N_ENGINE_FILE);
  const { STRINGS, BY_NAMESPACE, AUTO_DETECT } = extractStringsTable(i18nSrc);

  // 1. AUTO_DETECT must now be enabled
  assert.equal(AUTO_DETECT, true, 'AUTO_DETECT must be true');

  // 2. Static keys across all 5 HTML pages (including sobre.html) must exist in es and en
  // and must be covered by each page's declared data-i18n-namespaces.
  const htmlFiles = [
    { rel: 'public/index.html', minKeys: 90, expectedNs: ['common', 'main'] },
    { rel: 'public/dades.html', minKeys: 30, expectedNs: ['common', 'dades'] },
    { rel: 'public/plan.html', minKeys: 40, expectedNs: ['common', 'plan'] },
    { rel: 'public/fonts.html', minKeys: 25, expectedNs: ['common', 'static'] },
    { rel: 'public/sobre.html', minKeys: 45, expectedNs: ['common', 'static'] }
  ];
  const allStaticKeys = new Set();
  const allHrefKeys = new Set();
  const missingStatic = [];
  const missingPageNs = [];
  for (const { rel, minKeys, expectedNs } of htmlFiles) {
    const html = fl.read(rel);
    const nsMatch = html.match(/<html\b[^>]*\bdata-i18n-namespaces="([^"]+)"/);
    assert.ok(nsMatch, `${rel} must declare data-i18n-namespaces on <html>`);
    const declaredNs = nsMatch[1].trim().split(/\s+/);
    assert.deepEqual(declaredNs, expectedNs, `${rel} data-i18n-namespaces mismatch`);
    const keys = [...html.matchAll(/data-i18n(?:-(?:placeholder|title|aria-label|href|tooltip))?="([^"]+)"/g)].map(m => m[1]);
    assert.ok(keys.length >= minKeys, `Expected >=${minKeys} static data-i18n keys in ${rel}, found ${keys.length}`);
    for (const key of new Set(keys)) {
      allStaticKeys.add(key);
      if (!(key in STRINGS.es)) missingStatic.push(`${rel}:es:${key}`);
      if (!(key in STRINGS.en)) missingStatic.push(`${rel}:en:${key}`);
      const inDeclaredEs = declaredNs.some(ns => key in BY_NAMESPACE[ns].es);
      const inDeclaredEn = declaredNs.some(ns => key in BY_NAMESPACE[ns].en);
      if (!inDeclaredEs) missingPageNs.push(`${rel}:es:${key}`);
      if (!inDeclaredEn) missingPageNs.push(`${rel}:en:${key}`);
    }
    const hrefKeys = [...html.matchAll(/data-i18n-href="([^"]+)"/g)].map(m => m[1]);
    for (const key of new Set(hrefKeys)) {
      allHrefKeys.add(key);
      if (!(key in STRINGS.ca)) missingStatic.push(`${rel}:ca:${key}`);
    }
  }
  assert.deepEqual(missingStatic, [], `Missing static HTML keys: ${missingStatic.join(', ')}`);
  assert.deepEqual(missingPageNs, [], `Static HTML keys missing from page data-i18n-namespaces: ${missingPageNs.join(', ')}`);

  // 2a. Regression check: data-i18n-href localizes /sobre mailto: subjects across ca/es/en and restores Catalan
  {
    const supportLink = {
      dataset: { i18nHref: 'about.supportMailto' },
      href: 'mailto:suport@arribo.cat?subject=Incid%C3%A8ncia%20Arribo!'
    };
    const generalLink = {
      dataset: { i18nHref: 'about.generalMailto' },
      href: 'mailto:contacte@arribo.cat?subject=Contacte%20Arribo!'
    };
    const hrefEnv = loadI18nAndUtils({
      i18nOnly: true,
      readyState: 'loading',
      languages: ['ca-ES'],
      namespaces: ['common', 'static'],
      staticEls: [supportLink, generalLink]
    });
    await hrefEnv.sandbox.ArriboI18n.ready;
    assert.equal(supportLink.href, STRINGS.ca['about.supportMailto']);
    assert.equal(generalLink.href, STRINGS.ca['about.generalMailto']);

    await hrefEnv.sandbox.ArriboI18n.setLang('es');
    assert.equal(supportLink.href, STRINGS.es['about.supportMailto']);
    assert.equal(generalLink.href, STRINGS.es['about.generalMailto']);
    assert.notEqual(supportLink.href, STRINGS.ca['about.supportMailto']);
    assert.notEqual(generalLink.href, STRINGS.ca['about.generalMailto']);

    await hrefEnv.sandbox.ArriboI18n.setLang('en');
    assert.equal(supportLink.href, STRINGS.en['about.supportMailto']);
    assert.equal(generalLink.href, STRINGS.en['about.generalMailto']);
    assert.notEqual(supportLink.href, STRINGS.es['about.supportMailto']);
    assert.notEqual(generalLink.href, STRINGS.es['about.generalMailto']);

    await hrefEnv.sandbox.ArriboI18n.setLang('ca');
    assert.equal(supportLink.href, 'mailto:suport@arribo.cat?subject=Incid%C3%A8ncia%20Arribo!');
    assert.equal(generalLink.href, 'mailto:contacte@arribo.cat?subject=Contacte%20Arribo!');
  }

  // 2a-main. Regression check: data-i18n-tooltip, index.html title/controls, and root-matching apply()
  {
    const makeAttrEl = (dataset, initialAttrs = {}, props = {}) => {
      const attrs = { ...initialAttrs };
      return {
        dataset: { ...dataset },
        textContent: props.textContent ?? '',
        title: props.title ?? '',
        getAttribute(name) { return name in attrs ? attrs[name] : null; },
        setAttribute(name, val) { attrs[name] = String(val); },
        removeAttribute(name) { delete attrs[name]; },
        matches(sel) {
          if (sel === '[data-i18n]') return this.dataset.i18n !== undefined;
          if (sel === '[data-i18n-title]') return this.dataset.i18nTitle !== undefined;
          if (sel === '[data-i18n-aria-label]') return this.dataset.i18nAriaLabel !== undefined;
          if (sel === '[data-i18n-tooltip]') return this.dataset.i18nTooltip !== undefined;
          return false;
        }
      };
    };

    const titleEl = makeAttrEl(
      { i18n: 'title.lines' },
      {},
      { textContent: 'Arribo! | Transport públic de Catalunya en temps real' }
    );
    const fleetPillEl = makeAttrEl(
      { i18nAriaLabel: 'netMap.fleetPillAria' },
      { 'aria-label': 'Estat de la flota en directe' }
    );
    const helpBtnEl = makeAttrEl(
      { i18nAriaLabel: 'netMap.busRoutesHelp', i18nTooltip: 'netMap.busRoutesHelp' },
      {
        'aria-label': STRINGS.ca['netMap.busRoutesHelp'],
        'data-tooltip': STRINGS.ca['netMap.busRoutesHelp']
      }
    );
    const expandBtnEl = makeAttrEl(
      { i18nTitle: 'map.expandTitle' },
      {},
      { title: "Ampliar mapa a tota l'amplada" }
    );
    const radiusSliderEl = makeAttrEl(
      { i18nAriaLabel: 'zones.radiusAria' },
      { 'aria-label': 'Radi en metres' }
    );

    const mainStaticEnv = loadI18nAndUtils({
      i18nOnly: true,
      readyState: 'loading',
      languages: ['ca-ES'],
      namespaces: ['common', 'main'],
      staticEls: [titleEl, fleetPillEl, helpBtnEl, expandBtnEl, radiusSliderEl]
    });
    await mainStaticEnv.sandbox.ArriboI18n.ready;
    assert.equal(titleEl.textContent, 'Arribo! | Transport públic de Catalunya en temps real');
    assert.equal(fleetPillEl.getAttribute('aria-label'), 'Estat de la flota en directe');
    assert.equal(helpBtnEl.getAttribute('data-tooltip'), STRINGS.ca['netMap.busRoutesHelp']);
    assert.equal(expandBtnEl.title, "Ampliar mapa a tota l'amplada");
    assert.equal(radiusSliderEl.getAttribute('aria-label'), 'Radi en metres');

    await mainStaticEnv.sandbox.ArriboI18n.setLang('es');
    assert.equal(titleEl.textContent, STRINGS.es['title.lines']);
    assert.equal(fleetPillEl.getAttribute('aria-label'), STRINGS.es['netMap.fleetPillAria']);
    assert.equal(helpBtnEl.getAttribute('data-tooltip'), STRINGS.es['netMap.busRoutesHelp']);
    assert.equal(helpBtnEl.getAttribute('aria-label'), STRINGS.es['netMap.busRoutesHelp']);
    assert.equal(expandBtnEl.title, STRINGS.es['map.expandTitle']);
    assert.equal(radiusSliderEl.getAttribute('aria-label'), STRINGS.es['zones.radiusAria']);

    await mainStaticEnv.sandbox.ArriboI18n.setLang('en');
    assert.equal(titleEl.textContent, STRINGS.en['title.lines']);
    assert.equal(fleetPillEl.getAttribute('aria-label'), STRINGS.en['netMap.fleetPillAria']);
    assert.equal(helpBtnEl.getAttribute('data-tooltip'), STRINGS.en['netMap.busRoutesHelp']);
    assert.equal(helpBtnEl.getAttribute('aria-label'), STRINGS.en['netMap.busRoutesHelp']);
    assert.equal(expandBtnEl.title, STRINGS.en['map.expandTitle']);
    assert.equal(radiusSliderEl.getAttribute('aria-label'), STRINGS.en['zones.radiusAria']);

    // Verify apply(container) translates both the container itself and its children
    const childBtn = makeAttrEl(
      { i18nTitle: 'line.modeSchematicTitle' },
      {},
      { title: 'Veure termòmetre esquemàtic estil metro amb posició de busos en viu' }
    );
    const childSpan = makeAttrEl(
      { i18n: 'line.modeSchematic' },
      {},
      { textContent: '🚇 Termòmetre' }
    );
    const pillsDiv = makeAttrEl(
      { i18nAriaLabel: 'line.viewModeAria' },
      { 'aria-label': 'Mode de visualització de parades' }
    );
    pillsDiv.querySelectorAll = (sel) => [childBtn, childSpan].filter(el => el.matches(sel));
    mainStaticEnv.sandbox.ArriboI18n.apply(pillsDiv);
    assert.equal(pillsDiv.getAttribute('aria-label'), STRINGS.en['line.viewModeAria']);
    assert.equal(childBtn.title, STRINGS.en['line.modeSchematicTitle']);
    assert.equal(childSpan.textContent, STRINGS.en['line.modeSchematic']);

    await mainStaticEnv.sandbox.ArriboI18n.setLang('ca');
    assert.equal(titleEl.textContent, 'Arribo! | Transport públic de Catalunya en temps real');
    assert.equal(fleetPillEl.getAttribute('aria-label'), 'Estat de la flota en directe');
    assert.equal(helpBtnEl.getAttribute('data-tooltip'), STRINGS.ca['netMap.busRoutesHelp']);
    assert.equal(expandBtnEl.title, "Ampliar mapa a tota l'amplada");
    assert.equal(radiusSliderEl.getAttribute('aria-label'), 'Radi en metres');

    // Once updateNetworkMapBadge() removes aria-label, switching language must not re-add it
    fleetPillEl.removeAttribute('aria-label');
    await mainStaticEnv.sandbox.ArriboI18n.setLang('es');
    assert.equal(fleetPillEl.getAttribute('aria-label'), null, 'apply() must not re-add a removed aria-label on language switch');
  }

  // 2a-cutover. Regression check: stops-browser.js selects cutoverWarning notices via ArriboI18n.lang
  {
    const cutoverEnv = loadI18nAndUtils({
      languages: ['ca-ES'],
      namespaces: ['common', 'main']
    });
    await cutoverEnv.sandbox.ArriboI18n.ready;
    assert.equal(typeof cutoverEnv.sandbox.ArriboI18n.getLang, 'undefined', 'ArriboI18n must expose .lang getter, not getLang()');

    cutoverEnv.sandbox.TransitApp = function TransitApp() {};
    const stopsBrowserSrc = fl.read('public/js/screens/main/stops-browser.js');
    vm.runInContext(stopsBrowserSrc, cutoverEnv.sandbox, { filename: 'public/js/screens/main/stops-browser.js' });

    const scheduleContainer = cutoverEnv.documentObj.getElementById('stops-schedule-scroll');
    scheduleContainer.innerHTML = '';
    scheduleContainer.querySelector = () => null;
    const app = new cutoverEnv.sandbox.TransitApp();
    app.esc = s => String(s ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
    app.safeUrl = u => String(u ?? '');
    app.getActiveScheduleContainer = () => scheduleContainer;
    app.localizeDirName = s => s;
    app.isMapWidthExpanded = () => false;
    app._scheduleDayType = 'weekday';
    app._scheduleDir = '0';

    const schedulePayload = {
      lineId: 'L1',
      agency: 'Test Bus',
      todayDayType: 'weekday',
      cutoverWarning: {
        effectiveDate: '2026-06-01',
        feedLabel: 'GTFS',
        notices: {
          ca: 'Avís de canvi en català',
          es: 'Aviso de cambio en español',
          en: 'Schedule cutover notice in English'
        }
      },
      directions: [{
        direction: '0',
        name: 'Dir 1',
        selectedStop: { id: 'S1', name: 'Stop 1' },
        stops: [{ id: 'S1', name: 'Stop 1' }],
        days: { weekday: { first: '07:00', last: '22:00', count: 1, times: ['07:00'] } }
      }]
    };

    app._scheduleData = schedulePayload;
    app.renderLineSchedule();
    assert.ok(scheduleContainer.innerHTML.includes('Avís de canvi en català'), 'Catalan cutover notice must render for lang=ca');

    await cutoverEnv.sandbox.ArriboI18n.setLang('es');
    app.renderLineSchedule();
    assert.ok(scheduleContainer.innerHTML.includes('Aviso de cambio en español'), 'Spanish cutover notice must render for lang=es');
    assert.ok(!scheduleContainer.innerHTML.includes('Avís de canvi en català'), 'Spanish cutover notice must not fall back to Catalan');

    await cutoverEnv.sandbox.ArriboI18n.setLang('en');
    app.renderLineSchedule();
    assert.ok(scheduleContainer.innerHTML.includes('Schedule cutover notice in English'), 'English cutover notice must render for lang=en');

    // Fallback to Catalan when locale notice is missing
    app._scheduleData = {
      ...schedulePayload,
      cutoverWarning: {
        effectiveDate: '2026-06-01',
        notices: { ca: 'Només català' }
      }
    };
    app.renderLineSchedule();
    assert.ok(scheduleContainer.innerHTML.includes('Només català'), 'Missing locale notice must fall back to cw.notices.ca');
  }

  // 2b. Verify index.html stop modal specifically has static data-i18n keys covered
  const indexHtml = fl.read('public/index.html');
  const stopModalStart = indexHtml.indexOf('id="stop-modal-backdrop"');
  const stopModalEnd = indexHtml.indexOf('id="disruptions-modal-backdrop"', stopModalStart);
  assert.ok(stopModalStart > 0 && stopModalEnd > stopModalStart, 'Stop modal section not found in public/index.html');
  const stopModalHtml = indexHtml.slice(stopModalStart, stopModalEnd);
  const stopModalKeys = [...stopModalHtml.matchAll(/data-i18n(?:-(?:placeholder|title|aria-label|href|tooltip))?="([^"]+)"/g)].map(m => m[1]);
  for (const requiredKey of [
    'modal.prevStopTitle',
    'modal.prevStop',
    'modal.nextStopTitle',
    'modal.nextStop',
    'modal.stopBadge',
    'modal.arrivalsHeading',
    'modal.setTarget',
    'modal.setTargetTitle',
    'modal.alarmTitle',
    'modal.alarmOff'
  ]) {
    assert.ok(stopModalKeys.includes(requiredKey), `Stop modal in index.html must include ${requiredKey}`);
    assert.ok(requiredKey in STRINGS.es, `STRINGS.es missing ${requiredKey}`);
    assert.ok(requiredKey in STRINGS.en, `STRINGS.en missing ${requiredKey}`);
  }

  // 3. JS keys across all non-dictionary scripts in public/js/ must exist in ca, es, and en
  const jsFiles = fl.listJsFiles()
    .filter(rel => !/^public\/js\/i18n\//.test(rel));
  for (const requiredScript of [
    ...fl.OBSERVATORI_CORE_FILES,
    fl.OPERATORS_FILE,
    fl.SOURCES_FILE,
    fl.JOURNEYS_FILE,
    fl.STORAGE_FILE,
    fl.REQUESTS_FILE,
    ...fl.PLANNER_CORE_FILES,
    ...fl.MAIN_APP_CORE_FILES
  ]) {
    assert.ok(jsFiles.includes(requiredScript), `Expected ${requiredScript} to be included in JS i18n scan`);
  }
  const foundJsKeys = new Set();
  const keysByScript = new Map();
  for (const rel of jsFiles) {
    const src = fl.read(rel);
    const scriptKeys = extractJsI18nKeys(src);
    keysByScript.set(rel, scriptKeys);
    for (const key of scriptKeys) {
      foundJsKeys.add(key);
    }
  }
  assert.ok(foundJsKeys.size >= 1500, `Expected >=1500 JS i18n keys across public/js scripts, found ${foundJsKeys.size}`);
  const missingJs = [];
  for (const key of foundJsKeys) {
    for (const lang of ['ca', 'es', 'en']) {
      if (!(key in STRINGS[lang])) missingJs.push(`${lang}:${key}`);
    }
  }
  assert.deepEqual(missingJs, [], `Missing JS i18n keys: ${missingJs.join(', ')}`);

  // 3a. Per-page JS namespace coverage: every JS i18n key called by any non-i18n script loaded by an
  // HTML page must exist in that page's declared data-i18n-namespaces across ca, es, and en.
  {
    const missingPageJsNs = [];
    for (const { rel: pageRel } of htmlFiles) {
      const html = fl.read(pageRel);
      const nsMatch = html.match(/<html\b[^>]*\bdata-i18n-namespaces="([^"]+)"/);
      assert.ok(nsMatch, `${pageRel} must declare data-i18n-namespaces on <html>`);
      const declaredNs = nsMatch[1].trim().split(/\s+/);
      const pageScripts = [...html.matchAll(/<script\b[^>]*\bsrc=["'](\/js\/[^"'?#]+\.js)(?:\?[^"']*)?["']/g)]
        .map(m => `public${m[1]}`)
        .filter(scriptRel => !/^public\/js\/i18n\//.test(scriptRel));
      assert.ok(pageScripts.length > 0, `Expected >=1 non-i18n local script in ${pageRel}`);
      for (const scriptRel of pageScripts) {
        const scriptKeys = keysByScript.get(scriptRel) || extractJsI18nKeys(fl.read(scriptRel));
        for (const key of scriptKeys) {
          for (const lang of ['ca', 'es', 'en']) {
            const inDeclaredNs = declaredNs.some(ns => key in BY_NAMESPACE[ns][lang]);
            if (!inDeclaredNs) {
              missingPageJsNs.push(`${pageRel}:${scriptRel}:${lang}:${key}`);
            }
          }
        }
      }
    }
    assert.deepEqual(
      missingPageJsNs,
      [],
      `JS i18n keys missing from page data-i18n-namespaces: ${missingPageJsNs.join(', ')}`
    );
  }

  // 3a2. Runtime regression check: plan.html loads ['common', 'plan'] namespaces and must resolve
  // shared ghost-vehicle toggle labels and formatter direction labels in ca, es, and en.
  {
    const expectedPlanSharedKeys = {
      ca: {
        'map.popup.noGpsToggleExpand': "Mostrar explicació de l'horari teòric sense GPS",
        'map.popup.noGpsToggleCollapse': "Amagar explicació de l'horari teòric sense GPS",
        'timeline.dir1': 'Sentit 1',
        'timeline.dir2': 'Sentit 2'
      },
      es: {
        'map.popup.noGpsToggleExpand': 'Mostrar explicación del horario teórico sin GPS',
        'map.popup.noGpsToggleCollapse': 'Ocultar explicación del horario teórico sin GPS',
        'timeline.dir1': 'Sentido 1',
        'timeline.dir2': 'Sentido 2'
      },
      en: {
        'map.popup.noGpsToggleExpand': 'Show no-GPS timetable explanation',
        'map.popup.noGpsToggleCollapse': 'Hide no-GPS timetable explanation',
        'timeline.dir1': 'Direction 1',
        'timeline.dir2': 'Direction 2'
      }
    };
    const planEnv = loadI18nAndUtils({ i18nOnly: true, namespaces: ['common', 'plan'], languages: ['ca-ES'] });
    await planEnv.sandbox.ArriboI18n.ready;
    for (const lang of ['ca', 'es', 'en']) {
      if (planEnv.sandbox.ArriboI18n.lang !== lang) {
        await planEnv.sandbox.ArriboI18n.setLang(lang);
      }
      assert.equal(planEnv.sandbox.ArriboI18n.lang, lang);
      for (const [key, expectedText] of Object.entries(expectedPlanSharedKeys[lang])) {
        const resolved = planEnv.sandbox.ArriboI18n.t(key);
        assert.notEqual(resolved, key, `plan.html ${lang} t('${key}') must not fall back to raw key`);
        assert.equal(resolved, expectedText, `plan.html ${lang} t('${key}') mismatch`);
      }
    }
  }

  // 3b. Regression check: Catalan GPS-gaps bus keys used by observatori modules syncGpsGapAgencyUi()
  // must resolve to Catalan strings (never raw key names) and be captured by the ternary extractor.
  {
    const expectedCatalanGpsKeys = {
      'dades.gpsTitle': 'On perden el GPS els autobusos',
      'dades.gpsSubtitle': "Llocs on un bus deixa d'enviar la seva posició durant 90 s o més i el mapa en directe l'ha d'estimar.",
      'dades.gpsLegendRecurrent': 'Punt recurrent (3+ pèrdues, 2+ busos)',
      'dades.gpsBusesTitle': 'Quins busos el perden més',
      'dades.gpsBusesIntro': "Cada bus comparat amb els altres que fan les mateixes línies, per cada 100 parades. Si un bus el perd molt més que els companys pels mateixos carrers, apunta a l'equip del bus; si el perd on els altres també el perden, és la cobertura.",
      'dades.gpsAllLines': 'Totes'
    };
    const caEnv = loadI18nAndUtils({ i18nOnly: true, namespaces: ['common', 'dades'], languages: ['ca-ES'] });
    await caEnv.sandbox.ArriboI18n.ready;
    assert.equal(caEnv.sandbox.ArriboI18n.lang, 'ca');
    for (const [key, expectedText] of Object.entries(expectedCatalanGpsKeys)) {
      assert.ok(foundJsKeys.has(key), `JS i18n extractor must discover ${key}`);
      const resolved = caEnv.sandbox.ArriboI18n.t(key);
      assert.notEqual(resolved, key, `Catalan t('${key}') must not fall back to raw key`);
      assert.equal(resolved, expectedText, `Catalan t('${key}') mismatch`);
    }
  }

  // 3c. Zero orphan keys across all namespaces (every key must have >= 1 HTML/JS/SW reference or dynamic pattern)
  const dynamicAllowed = new Set([
    'dep.tRealDiffRail', 'dep.realtimeSubRail', 'dep.realtimeTitleRail',
    'rail.trainsNow.bus', 'rail.trainsOnLine.bus', 'rail.listNone.bus', 'rail.noneReported.bus',
    'rail.noDeparturesHint.bus', 'rail.forecast.bus', 'rail.position.bus', 'timeline.subtitleRail.bus', 'rail.noStation.bus',
    'rail.trainsNow.amb', 'rail.trainsOnLine.amb', 'rail.listNone.amb', 'rail.noneReported.amb',
    'rail.noDeparturesHint.amb', 'rail.forecast.amb', 'timeline.subtitleRail.amb',
    'tier.measured', 'tier.predicted', 'tier.timetable',
    'tier.method.gps', 'tier.method.operator_gps', 'tier.method.operator_delay', 'tier.method.operator_prediction'
  ]);
  const jsReferencedLiterals = new Set();
  {
    const referencedLiterals = new Set();
    const jsScanFiles = [
      ...jsFiles,
      fl.I18N_ENGINE_FILE,
      'public/sw.js'
    ];
    for (const rel of jsScanFiles) {
      const src = fl.read(rel);
      for (const m of src.matchAll(/['"]([a-zA-Z0-9_]+\.[a-zA-Z0-9_.]+)['"]/g)) {
        jsReferencedLiterals.add(m[1]);
        referencedLiterals.add(m[1]);
      }
    }
    for (const { rel } of htmlFiles) {
      const src = fl.read(rel);
      for (const m of src.matchAll(/['"]([a-zA-Z0-9_]+\.[a-zA-Z0-9_.]+)['"]/g)) {
        referencedLiterals.add(m[1]);
      }
    }
    const orphans = [];
    const dictKeysAll = new Set([...Object.keys(STRINGS.ca), ...Object.keys(STRINGS.es), ...Object.keys(STRINGS.en)]);
    for (const key of dictKeysAll) {
      if (!referencedLiterals.has(key) && !dynamicAllowed.has(key)) {
        orphans.push(key);
      }
    }
    assert.deepEqual(orphans, [], `Orphan i18n keys with 0 HTML/JS/SW references: ${orphans.join(', ')}`);
  }

  // 3d. Locale parity: exact es/en parity globally and per-namespace, zero ca-only keys, and disjoint namespaces
  {
    const seenAcrossNamespaces = new Map();
    for (const ns of fl.I18N_NAMESPACES) {
      const esKeys = Object.keys(BY_NAMESPACE[ns].es).sort();
      const enKeys = Object.keys(BY_NAMESPACE[ns].en).sort();
      assert.deepEqual(esKeys, enKeys, `Namespace ${ns}: es and en keys must match exactly`);
      const esSet = new Set(esKeys);
      const caOnly = Object.keys(BY_NAMESPACE[ns].ca).filter(k => !esSet.has(k));
      assert.deepEqual(caOnly, [], `Namespace ${ns}: ca has keys missing from es/en: ${caOnly.join(', ')}`);
      for (const k of esKeys) {
        assert.ok(!seenAcrossNamespaces.has(k), `Key ${k} duplicated across namespaces ${seenAcrossNamespaces.get(k)} and ${ns}`);
        seenAcrossNamespaces.set(k, ns);
      }
    }
    assert.deepEqual(Object.keys(STRINGS.es).sort(), Object.keys(STRINGS.en).sort(), 'Global es and en keys must match exactly');
    const caOnlyGlobal = Object.keys(STRINGS.ca).filter(k => !(k in STRINGS.es));
    assert.deepEqual(caOnlyGlobal, [], `Global ca-only keys not allowed: ${caOnlyGlobal.join(', ')}`);
  }

  // 3d-i. HTML-to-ca.js parity: whenever a key appears in both HTML and ca.js, their Catalan values must match
  {
    const attrPairs = [
      ['data-i18n-placeholder', 'placeholder'],
      ['data-i18n-title', 'title'],
      ['data-i18n-aria-label', 'aria-label'],
      ['data-i18n-href', 'href'],
      ['data-i18n-tooltip', 'data-tooltip']
    ];
    const htmlCaMismatches = [];
    let checkedPairs = 0;
    for (const { rel } of htmlFiles) {
      const html = fl.read(rel);
      const tagRe = /<([a-zA-Z][a-zA-Z0-9-]*)\b([^>]*)>/g;
      for (const m of html.matchAll(tagRe)) {
        const tag = m[1];
        const attrs = m[2];
        if (!attrs.includes('data-i18n')) continue;
        const line = html.slice(0, m.index).split('\n').length;
        const getAttr = (name) => {
          const am = new RegExp(`(?:^|\\s)${name}="([^"]*)"`).exec(attrs);
          return am ? am[1] : null;
        };
        for (const [dataAttr, targetAttr] of attrPairs) {
          const key = getAttr(dataAttr);
          if (key && key in STRINGS.ca) {
            checkedPairs++;
            const rawVal = getAttr(targetAttr);
            const normHtml = rawVal === null ? '' : normalizeHtmlText(rawVal);
            const normCa = normalizeHtmlText(STRINGS.ca[key]);
            if (normHtml !== normCa) {
              htmlCaMismatches.push(`${rel}:${line} [${dataAttr}="${key}"] HTML=${JSON.stringify(normHtml)} vs ca.js=${JSON.stringify(normCa)}`);
            }
          }
        }
        const textKey = getAttr('data-i18n');
        if (textKey && textKey in STRINGS.ca) {
          const inner = extractElementText(html, tag, m.index + m[0].length);
          if (inner !== null) {
            checkedPairs++;
            const normHtml = normalizeHtmlText(inner);
            const normCa = normalizeHtmlText(STRINGS.ca[textKey]);
            if (normHtml !== normCa) {
              htmlCaMismatches.push(`${rel}:${line} [data-i18n="${textKey}"] HTML=${JSON.stringify(normHtml)} vs ca.js=${JSON.stringify(normCa)}`);
            }
          }
        }
      }
    }
    assert.ok(checkedPairs >= 50, `Expected >=50 dual-use HTML/ca.js parity checks, checked ${checkedPairs}`);
    assert.deepEqual(htmlCaMismatches, [], `HTML-to-ca.js Catalan parity mismatches:\n${htmlCaMismatches.join('\n')}`);
  }

  // 3d-ii. No static-only HTML keys duplicated in ca.js (excluding data-i18n-href and dynamicAllowed)
  {
    const redundantStaticCaKeys = [];
    for (const ns of fl.I18N_NAMESPACES) {
      for (const key of Object.keys(BY_NAMESPACE[ns].ca)) {
        if (
          allStaticKeys.has(key)
          && !foundJsKeys.has(key)
          && !jsReferencedLiterals.has(key)
          && !allHrefKeys.has(key)
          && !dynamicAllowed.has(key)
        ) {
          redundantStaticCaKeys.push(`${ns}:${key}`);
        }
      }
    }
    assert.deepEqual(
      redundantStaticCaKeys,
      [],
      `Static-only HTML keys must not be duplicated in ca.js: ${redundantStaticCaKeys.join(', ')}`
    );
  }

  // 3e. Additive _register() merging preserves keys from multiple namespace parts
  {
    const mergeEnv = loadI18nAndUtils({ i18nOnly: true, preloadLocales: ['ca'], languages: ['ca-ES'] });
    mergeEnv.sandbox.ArriboI18n._register('es', { 'test.partA': 'Valor A', 'test.shared': 'Desde A' });
    mergeEnv.sandbox.ArriboI18n._register('es', { 'test.partB': 'Valor B' });
    mergeEnv.sandbox.ArriboI18n.setLang('es');
    assert.equal(mergeEnv.sandbox.ArriboI18n.t('test.partA'), 'Valor A', '_register must preserve partA keys');
    assert.equal(mergeEnv.sandbox.ArriboI18n.t('test.partB'), 'Valor B', '_register must preserve partB keys');
    assert.equal(mergeEnv.sandbox.ArriboI18n.t('test.shared'), 'Desde A', '_register must not wipe earlier keys');
  }

  // 4. Placeholder parity across all languages for every key in STRINGS
  const allKeys = new Set([...Object.keys(STRINGS.ca), ...Object.keys(STRINGS.es), ...Object.keys(STRINGS.en)]);
  const placeholderMismatches = [];
  for (const key of allKeys) {
    const langsPresent = ['ca', 'es', 'en'].filter(l => key in STRINGS[l]);
    const refLang = langsPresent[0];
    const refPh = placeholders(STRINGS[refLang][key]);
    for (const l of langsPresent.slice(1)) {
      const ph = placeholders(STRINGS[l][key]);
      if (JSON.stringify(ph) !== JSON.stringify(refPh)) {
        placeholderMismatches.push(`${key}: ${refLang}=${JSON.stringify(refPh)} vs ${l}=${JSON.stringify(ph)}`);
      }
    }
  }
  assert.deepEqual(placeholderMismatches, [], `Placeholder mismatches:\n${placeholderMismatches.join('\n')}`);

  // 5. Semantic fidelity checks
  // 5a. Timetable-only keys must NEVER be called "estimated"/"estimat"/"estimado"
  for (const key of [
    'util.fresh.timetable',
    'map.popup.speedTimetable',
    'plan.statusScheduled',
    'plan.theoretical',
    'plan.officialSched',
    'plan.legTimetable',
    'plan.guideSourceOfficial',
    'tier.timetable'
  ]) {
    for (const lang of ['ca', 'es', 'en']) {
      const val = STRINGS[lang][key].toLowerCase();
      assert.ok(
        !/\b(estimat|estimada|estimado|estimated)\b/.test(val),
        `Timetable key ${lang}.${key} must not say estimated: "${STRINGS[lang][key]}"`
      );
    }
  }
  // 5b. Approximate walk keys must explicitly carry an approximate marker in all 3 languages
  const approxPattern = /aprox|approx/i;
  for (const key of [
    'map.itin.walkOriginApprox',
    'map.itin.walkTransferApprox',
    'map.itin.walkDestApprox',
    'map.itin.walkPinMetaApprox',
    'plan.approxWalkPrefix',
    'plan.walkMetaApprox',
    'plan.transferWalkToApprox',
    'plan.guideWalkFirstDetailsApprox',
    'plan.guideTransferDescApprox',
    'plan.guideDestDescApprox'
  ]) {
    for (const lang of ['ca', 'es', 'en']) {
      assert.match(STRINGS[lang][key], approxPattern, `Approximate walk key ${lang}.${key} must stay marked approximate`);
    }
  }
  // 5c. Semantic drift and language leakage regression checks across dades and static namespaces
  {
    const caGpsStopSummaryAll = BY_NAMESPACE.dades.ca['dades.gpsStopSummaryAll'];
    assert.match(caGpsStopSummaryAll, /\bmediana \{median\}/, 'ca dades.gpsStopSummaryAll must label {median} as mediana');
    assert.doesNotMatch(caGpsStopSummaryAll, /\bmitjana\b/i, 'ca dades.gpsStopSummaryAll must not mislabel {median} as mitjana');

    const enHowRtDesc = BY_NAMESPACE.static.en['about.howRtDesc'];
    assert.match(enHowRtDesc, /operator-reported positions/, 'en about.howRtDesc must keep all-operator scope');
    assert.doesNotMatch(enHowRtDesc, /\btrain\b/i, 'en about.howRtDesc must not narrow positions to trains only');

    const enRailScopeNote = BY_NAMESPACE.dades.en['dades.railScopeNote'];
    assert.match(enRailScopeNote, /\bThermometer\b/, 'en dades.railScopeNote must translate Termòmetre as Thermometer');
    assert.doesNotMatch(enRailScopeNote, /Termòmetre/, 'en dades.railScopeNote must not leak Catalan Termòmetre');

    for (const lang of ['ca', 'es']) {
      for (const [key, val] of Object.entries(BY_NAMESPACE.dades[lang])) {
        const textWithoutPlaceholders = String(val).replace(/\{[a-zA-Z0-9_]+\}/g, '');
        assert.doesNotMatch(
          textWithoutPlaceholders,
          /\braw\b/i,
          `${lang} ${key} must not leak standalone English "raw": "${val}"`
        );
      }
    }
    assert.equal(BY_NAMESPACE.dades.ca['dades.incRawOne'], 'mostra en brut');
    assert.equal(BY_NAMESPACE.dades.ca['dades.incRawMany'], 'mostres en brut');
    assert.equal(BY_NAMESPACE.dades.es['dades.incRawOne'], 'muestra en bruto');
    assert.equal(BY_NAMESPACE.dades.es['dades.incRawMany'], 'muestras en bruto');
  }

  // 5c. Copy-style guards across all loaded catalogs
  {
    const styleViolations = [];
    for (const lang of ['ca', 'es', 'en']) {
      for (const [key, rawVal] of Object.entries(STRINGS[lang])) {
        const val = String(rawVal);
        if (val.includes('Arribo!.')) {
          styleViolations.push(`${lang}.${key} contains double punctuation "Arribo!."`);
        }
        if (lang === 'ca' && /Estimaci[oó]\s+per\s+estima/i.test(val)) {
          styleViolations.push(`${lang}.${key} contains pleonasm "Estimació per estima"`);
        }
        if (lang === 'es' && /Estimaci[oó]n\s+por\s+estima/i.test(val)) {
          styleViolations.push(`${lang}.${key} contains pleonasm "Estimación por estima"`);
        }
        if (lang === 'en' && /\bfavorites?\b/i.test(val)) {
          styleViolations.push(`${lang}.${key} uses US spelling "favorite(s)" instead of UK "favourite(s)"`);
        }
      }
    }
    assert.deepEqual(styleViolations, [], `i18n copy-style violations:\n${styleViolations.join('\n')}`);
  }

  // 6. Asset version sync: sw.js VERSION and CACHE_NAME stay aligned with every ?v= in all five pages
  // (any version; a literal here would fail on every bump).
  const swSrc = fl.read('public/sw.js');
  const swVer = swSrc.match(/const VERSION = '([^']+)';/)?.[1];
  assert.ok(/^\d+\.\d+\.\d+$/.test(swVer || ''), `sw.js VERSION missing or malformed: ${swVer}`);
  const swPatch = swVer.split('.')[2];
  const swCacheName = swSrc.match(/const CACHE_NAME = '([^']+)';/)?.[1];
  assert.equal(swCacheName, `arribo-mataro-cache-v${swPatch}`, `sw.js CACHE_NAME (${swCacheName}) must match VERSION patch (${swVer})`);
  for (const { rel: htmlFile, expectedNs } of htmlFiles) {
    const html = fl.read(htmlFile);
    const versions = [...html.matchAll(/\?v=([0-9.]+)/g)].map(m => m[1]);
    assert.ok(versions.length > 0, `No ?v= assets found in ${htmlFile}`);
    for (const v of versions) {
      assert.equal(v, swVer, `${htmlFile} has mismatched ?v=${v} (expected ${swVer})`);
    }
    const verEsc = swVer.replace(/\./g, '\\.');
    const deferredI18nSeq = new RegExp(
      expectedNs.map(ns => `<script\\s+defer\\s+src="/js/i18n/${ns}/ca\\.js\\?v=${verEsc}"><\\/script>\\s*`).join('') +
      `<script\\s+defer\\s+src="/js/i18n/i18n\\.js\\?v=${verEsc}"><\\/script>`
    );
    assert.match(html, deferredI18nSeq, `${htmlFile} must defer ${expectedNs.map(ns => `/js/i18n/${ns}/ca.js?v=${swVer}`).join(' and ')} immediately before /js/i18n/i18n.js?v=${swVer}`);
  }

  // 7. AUTO_DETECT language precedence & zero-flash synchronous application
  const detectCases = [
    // Stored visitor choice always wins over browser languages
    { name: 'stored ca beats en-GB', storedLang: 'ca', languages: ['en-GB', 'es-ES'], expected: 'ca' },
    { name: 'stored es beats ca-ES', storedLang: 'es', languages: ['ca-ES', 'en-US'], expected: 'es' },
    { name: 'stored en beats ca-ES', storedLang: 'en', languages: ['ca-ES'], expected: 'en' },
    // Browser languages when no stored choice
    { name: 'ca-ES detects ca', languages: ['ca-ES', 'es-ES'], expected: 'ca' },
    { name: 'es-ES detects es', languages: ['es-ES', 'en-GB'], expected: 'es' },
    { name: 'en-GB detects en', languages: ['en-GB', 'es-ES'], expected: 'en' },
    { name: 'first supported wins (fr -> es -> en)', languages: ['fr-FR', 'es-MX', 'en-US'], expected: 'es' },
    { name: 'first supported wins (de -> en_GB)', languages: ['de-DE', 'en_GB'], expected: 'en' },
    { name: 'unsupported languages fall back to ca', languages: ['fr-FR', 'de-DE', 'ja'], expected: 'ca' },
    { name: 'empty navigator.languages falls back to navigator.language', languages: [], language: 'en-US', expected: 'en' }
  ];
  for (const tc of detectCases) {
    const sampleEl = { dataset: { i18n: 'modal.stopBadge' }, textContent: 'Detalls de parada' };
    const env = loadI18nAndUtils({
      i18nOnly: true,
      readyState: 'loading',
      storedLang: tc.storedLang,
      languages: tc.languages,
      language: tc.language || (tc.languages?.[0] || ''),
      staticEls: [sampleEl]
    });
    await env.sandbox.ArriboI18n.ready;
    assert.equal(env.sandbox.ArriboI18n.lang, tc.expected, `Detection failed for case: ${tc.name}`);
    assert.equal(env.documentObj.documentElement.lang, tc.expected, `<html lang> mismatch for case: ${tc.name}`);
    // Startup loads ONLY the declared namespaces (common + main) for the detected locale
    assert.equal(env.loadedScripts.length, 2, `Expected 2 namespace scripts on startup for ${tc.name}, got ${env.loadedScripts.length}`);
    assert.ok(env.loadedScripts[0].includes(`/js/i18n/common/${tc.expected}.js?v=`), `Expected i18n/common/${tc.expected}.js for ${tc.name}, got ${env.loadedScripts[0]}`);
    assert.ok(env.loadedScripts[1].includes(`/js/i18n/main/${tc.expected}.js?v=`), `Expected i18n/main/${tc.expected}.js for ${tc.name}, got ${env.loadedScripts[1]}`);
    if (tc.expected === 'es') assert.equal(sampleEl.textContent, STRINGS.es['modal.stopBadge']);
    if (tc.expected === 'en') assert.equal(sampleEl.textContent, STRINGS.en['modal.stopBadge']);
    if (tc.expected === 'ca') assert.equal(sampleEl.textContent, 'Detalls de parada');
  }

  // 7b. Runtime on-demand loading & in-memory caching on setLang()
  {
    const sampleEl = { dataset: { i18n: 'modal.stopBadge' }, textContent: 'Detalls de parada' };
    const langEvents = [];
    const env = loadI18nAndUtils({
      i18nOnly: true,
      asyncScriptLoad: true,
      languages: ['ca-ES'],
      staticEls: [sampleEl]
    });
    env.documentObj.addEventListener('arribo:lang', ev => langEvents.push(ev.detail.lang));
    await env.sandbox.ArriboI18n.ready;
    assert.deepEqual(env.loadedScripts, ['/js/i18n/common/ca.js?v=9.4.231', '/js/i18n/main/ca.js?v=9.4.231'], 'Initial boot only fetches declared ca namespaces');

    await env.sandbox.ArriboI18n.setLang('es');
    assert.equal(env.sandbox.ArriboI18n.lang, 'es');
    assert.equal(sampleEl.textContent, STRINGS.es['modal.stopBadge']);
    assert.equal(env.loadedScripts.length, 4, 'Switching to es loads declared es namespaces once');
    assert.deepEqual(env.loadedScripts.slice(2), ['/js/i18n/common/es.js?v=9.4.231', '/js/i18n/main/es.js?v=9.4.231']);
    assert.equal(langEvents[langEvents.length - 1], 'es', 'arribo:lang dispatched for es');

    // Switching back to ca and again to es must reuse cached dictionaries with zero new fetches
    await env.sandbox.ArriboI18n.setLang('ca');
    assert.equal(sampleEl.textContent, 'Detalls de parada');
    await env.sandbox.ArriboI18n.setLang('es');
    assert.equal(sampleEl.textContent, STRINGS.es['modal.stopBadge']);
    assert.equal(env.loadedScripts.length, 4, 'Cached locales must not be fetched again');
  }

  // 7c. Boot-race regression: snapshot Catalan attributes before main app modules runs & refresh #btn-theme-toggle
  {
    function makeThemeToggleEl() {
      const attrs = {
        'aria-label': 'Canviar tema clar o fosc',
        title: 'Canviar tema clar / fosc'
      };
      return {
        id: 'btn-theme-toggle',
        dataset: {
          i18nTitle: 'index.themeToggleTitle',
          i18nAriaLabel: 'index.themeToggleAria'
        },
        get title() { return attrs.title; },
        set title(v) { attrs.title = String(v); },
        getAttribute(name) { return Object.prototype.hasOwnProperty.call(attrs, name) ? attrs[name] : null; },
        setAttribute(name, val) { attrs[name] = String(val); },
        addEventListener() {}
      };
    }

    function attachThemeApp(sandbox, theme = 'dark') {
      if (!sandbox.TransitUtils) {
        fl.loadSharedUtils(sandbox);
      }
      if (!sandbox.TransitApp) {
        fl.loadMainApp(sandbox);
      }
      const app = Object.create(sandbox.TransitApp.prototype);
      app.currentTheme = theme;
      app.activeLineId = null;
      app.networkMap = null;
      app.updateHeaderFavoritesBadge = () => {};
      app.renderLandingFavoriteLines = () => {};
      app.renderLandingFavorites = () => {};
      app.updateActiveLineFavButton = () => {};
      app.renderLandingFilterTabs = () => {};
      app.renderLandingHeader = () => {};
      app.renderLandingLines = () => {};
      app.renderPickerFilterTabs = () => {};
      app.renderLinePickerHeader = () => {};
      app.renderLinePicker = () => {};
      app.initTheme();
      app.setupLandingControls();
      return app;
    }

    // 7c-i. Deferred async boot: Catalan fallbacks preserved before ready, localized after ready and across ca/es/en
    const themeBtn = makeThemeToggleEl();
    const staticEls = [themeBtn];
    const env = loadI18nAndUtils({
      i18nOnly: true,
      asyncScriptLoad: true,
      languages: ['ca-ES'],
      staticEls
    });

    // i18n/i18n.js start() must have snapshotted original Catalan attributes before main app modules runs
    assert.equal(themeBtn.dataset.i18nTitleCa, 'Canviar tema clar / fosc');
    assert.equal(themeBtn.dataset.i18nAriaLabelCa, 'Canviar tema clar o fosc');

    const app = attachThemeApp(env.sandbox, 'dark');

    // Before the async locale bundle arrives, updateThemeButton() must NOT write raw keys
    assert.equal(themeBtn.title, 'Canviar tema clar / fosc');
    assert.equal(themeBtn.getAttribute('aria-label'), 'Canviar tema clar o fosc');
    assert.equal(themeBtn.dataset.i18nTitleCa, 'Canviar tema clar / fosc');
    assert.equal(themeBtn.dataset.i18nAriaLabelCa, 'Canviar tema clar o fosc');

    // Late-inserted DOM element added before apply() must still record its Catalan original
    const lateEl = {
      dataset: { i18n: 'modal.stopBadge' },
      textContent: 'Detalls de parada'
    };
    staticEls.push(lateEl);

    await env.sandbox.ArriboI18n.ready;

    // After ready resolves, #btn-theme-toggle receives the localized ca label and dataset.*Ca stays unpoisoned
    assert.equal(themeBtn.title, STRINGS.ca['index.themeToLight']);
    assert.equal(themeBtn.getAttribute('aria-label'), STRINGS.ca['index.themeToLight']);
    assert.equal(themeBtn.dataset.i18nTitleCa, 'Canviar tema clar / fosc');
    assert.equal(themeBtn.dataset.i18nAriaLabelCa, 'Canviar tema clar o fosc');
    assert.equal(lateEl.dataset.i18nCa, 'Detalls de parada');

    // Language switches update #btn-theme-toggle across es, en, and back to ca
    await env.sandbox.ArriboI18n.setLang('es');
    assert.equal(themeBtn.title, STRINGS.es['index.themeToLight']);
    assert.equal(themeBtn.getAttribute('aria-label'), STRINGS.es['index.themeToLight']);
    assert.equal(lateEl.textContent, STRINGS.es['modal.stopBadge']);

    await env.sandbox.ArriboI18n.setLang('en');
    assert.equal(themeBtn.title, STRINGS.en['index.themeToLight']);
    assert.equal(themeBtn.getAttribute('aria-label'), STRINGS.en['index.themeToLight']);

    // Light theme also refreshes across ca, es, and en
    app.currentTheme = 'light';
    app.updateThemeButton();
    assert.equal(themeBtn.title, STRINGS.en['index.themeToDark']);
    assert.equal(themeBtn.getAttribute('aria-label'), STRINGS.en['index.themeToDark']);

    await env.sandbox.ArriboI18n.setLang('ca');
    assert.equal(themeBtn.title, STRINGS.ca['index.themeToDark']);
    assert.equal(themeBtn.getAttribute('aria-label'), STRINGS.ca['index.themeToDark']);
    assert.equal(lateEl.textContent, 'Detalls de parada');

    await env.sandbox.ArriboI18n.setLang('es');
    assert.equal(themeBtn.title, STRINGS.es['index.themeToDark']);
    assert.equal(themeBtn.getAttribute('aria-label'), STRINGS.es['index.themeToDark']);

    // 7c-ii. Offline / failed locale load keeps readable static Catalan attributes
    const offlineBtn = makeThemeToggleEl();
    const offlineEnv = loadI18nAndUtils({
      i18nOnly: true,
      asyncScriptLoad: true,
      failScriptLoad: true,
      languages: ['ca-ES'],
      staticEls: [offlineBtn]
    });
    const offlineApp = attachThemeApp(offlineEnv.sandbox, 'dark');
    await offlineEnv.sandbox.ArriboI18n.ready;
    assert.equal(offlineBtn.title, 'Canviar tema clar / fosc');
    assert.equal(offlineBtn.getAttribute('aria-label'), 'Canviar tema clar o fosc');
    offlineApp.currentTheme = 'light';
    offlineApp.updateThemeButton();
    assert.equal(offlineBtn.title, 'Canviar tema clar / fosc');
    assert.equal(offlineBtn.getAttribute('aria-label'), 'Canviar tema clar o fosc');

    // 7c-iii. Synchronous preloaded locale applies localized label immediately during initTheme()
    const syncBtn = makeThemeToggleEl();
    const syncEnv = loadI18nAndUtils({
      i18nOnly: true,
      preloadAllLocales: true,
      languages: ['es-ES'],
      staticEls: [syncBtn]
    });
    attachThemeApp(syncEnv.sandbox, 'dark');
    assert.equal(syncBtn.title, STRINGS.es['index.themeToLight']);
    assert.equal(syncBtn.getAttribute('aria-label'), STRINGS.es['index.themeToLight']);
    assert.equal(syncBtn.dataset.i18nTitleCa, 'Canviar tema clar / fosc');
    assert.equal(syncBtn.dataset.i18nAriaLabelCa, 'Canviar tema clar o fosc');
  }

  // 7d. Static deferred i18n-ca.js handoff before i18n/i18n.js: zero dynamic script injection and zero boot arribo:lang for ca
  {
    const sampleEl = { dataset: { i18n: 'modal.stopBadge' }, textContent: 'Detalls de parada' };
    const env = loadI18nAndUtils({
      i18nOnly: true,
      readyState: 'loading',
      preloadLocales: ['ca'],
      languages: ['ca-ES'],
      staticEls: [sampleEl]
    });
    // Synchronous availability before awaiting ready
    assert.equal(env.sandbox.ArriboI18n.lang, 'ca');
    assert.equal(env.sandbox.ArriboI18n.t('dep.onTime'), STRINGS.ca['dep.onTime'], 'STRINGS.ca must be populated synchronously');
    assert.equal(env.sandbox.__ARRIBO_I18N_DICTS__, undefined, '__ARRIBO_I18N_DICTS__ must be consumed and deleted');
    assert.equal(env.loadedScripts.length, 0, 'Preloaded ca bundle must trigger 0 dynamic script injections');
    assert.equal(env.langEvents.length, 0, 'Preloaded ca bundle must dispatch 0 arribo:lang events on boot');
    await env.sandbox.ArriboI18n.ready;
    assert.equal(env.loadedScripts.length, 0, 'After ready, preloaded ca still triggers 0 dynamic script injections');
    assert.equal(env.langEvents.length, 0, 'After ready, preloaded ca still dispatches 0 arribo:lang events');

    // Non-ca visitor with preloaded ca gets Catalan fallback instead of raw keys while es loads on demand
    const esEnv = loadI18nAndUtils({
      i18nOnly: true,
      asyncScriptLoad: true,
      preloadLocales: ['ca'],
      languages: ['es-ES'],
      staticEls: [{ dataset: { i18n: 'modal.stopBadge' }, textContent: 'Detalls de parada' }]
    });
    assert.equal(esEnv.sandbox.ArriboI18n.lang, 'es');
    assert.equal(esEnv.sandbox.ArriboI18n.t('dep.onTime'), STRINGS.ca['dep.onTime'], 'Preloaded ca serves as readable fallback while es loads');
    await esEnv.sandbox.ArriboI18n.ready;
    assert.equal(esEnv.sandbox.ArriboI18n.t('dep.onTime'), STRINGS.es['dep.onTime']);
    assert.equal(esEnv.loadedScripts.length, 2, 'es visitor fetches only declared es namespaces on demand');
    assert.ok(esEnv.loadedScripts[0].includes('/js/i18n/common/es.js?v='));
    assert.ok(esEnv.loadedScripts[1].includes('/js/i18n/main/es.js?v='));
  }

  // 8. Runtime tests for TransitUtils.freshness() and showSeasonPill() (including seasonSource localization)
  const env = loadI18nAndUtils({ preloadAllLocales: true });
  const { TransitUtils, ArriboI18n } = env.sandbox;

  const expectations = {
    ca: {
      live: 'En directe · fa 12 s',
      position: 'Estimació de posició · fa 15 s',
      timetable: 'Horari programat',
      staleMin: 'Última previsió coneguda · fa 3 min',
      offline: 'Sense connexió · Última previsió coneguda · fa 12 s',
      seasonSummer: 'Estiu',
      seasonWinter: 'Hivern',
      seasonSrcCal: 'calendari',
      seasonSrcNoSummer: "per defecte (cap període d'estiu cobreix avui)",
      seasonSrcNotice: "avís de l'operador (horari especial)",
      seasonSrcWindow: 'calendari de temporada (2026)'
    },
    es: {
      live: 'En directo · hace 12 s',
      position: 'Estimación de posición · hace 15 s',
      timetable: 'Horario programado',
      staleMin: 'Última previsión conocida · hace 3 min',
      offline: 'Sin conexión · Última previsión conocida · hace 12 s',
      seasonSummer: 'Verano',
      seasonWinter: 'Invierno',
      seasonSrcCal: 'calendario',
      seasonSrcNoSummer: 'por defecto (ningún periodo de verano cubre hoy)',
      seasonSrcNotice: 'aviso del operador (horari especial)',
      seasonSrcWindow: 'calendario de temporada (2026)'
    },
    en: {
      live: 'Live · 12 s ago',
      position: 'Estimated position · 15 s ago',
      timetable: 'Scheduled timetable',
      staleMin: 'Last known forecast · 3 min ago',
      offline: 'Offline · Last known forecast · 12 s ago',
      seasonSummer: 'Summer',
      seasonWinter: 'Winter',
      seasonSrcCal: 'calendar',
      seasonSrcNoSummer: 'default (no summer window covers today)',
      seasonSrcNotice: 'operator notice (horari especial)',
      seasonSrcWindow: 'season calendar (2026)'
    }
  };

  // Trigger showSeasonPill once
  await TransitUtils.showSeasonPill('header-season-pill');
  assert.equal(env.getFetchCalls(), 1, 'showSeasonPill should fetch /api/health once');

  const now = 1760000000000;
  for (const lang of ['ca', 'es', 'en']) {
    ArriboI18n.setLang(lang);
    const exp = expectations[lang];

    const fLive = TransitUtils.freshness({ isRealTime: true, freshness: { fetchedAt: now - 12000 } }, now, false);
    assert.equal(fLive.source, 'live');
    assert.equal(fLive.stale, false);
    assert.equal(fLive.label, exp.live);

    const fPos = TransitUtils.freshness({ isEstimated: true, freshness: { fetchedAt: now - 15000 } }, now, false);
    assert.equal(fPos.source, 'position');
    assert.equal(fPos.stale, false);
    assert.equal(fPos.label, exp.position);

    const fSched = TransitUtils.freshness({ isRealTime: false, isEstimated: false }, now, false);
    assert.equal(fSched.source, 'timetable');
    assert.equal(fSched.stale, false);
    assert.equal(fSched.label, exp.timetable);
    assert.ok(!/estimat|estimado|estimated/i.test(fSched.label), `Timetable freshness label in ${lang} must not say estimated`);

    const fStaleMin = TransitUtils.freshness({ isRealTime: true, freshness: { fetchedAt: now - 180000 } }, now, false);
    assert.equal(fStaleMin.stale, true);
    assert.equal(fStaleMin.label, exp.staleMin);

    const fOff = TransitUtils.freshness({ isRealTime: true, freshness: { fetchedAt: now - 12000 } }, now, true);
    assert.equal(fOff.stale, true);
    assert.equal(fOff.label, exp.offline);

    // Season pill redrew automatically on arribo:lang without refetching
    const pill = env.documentObj.getElementById('header-season-pill');
    assert.equal(pill.hidden, false);
    assert.equal(pill.textContent, exp.seasonSummer);
    assert.ok(pill.title.includes(exp.seasonSrcCal), `Season tooltip in ${lang} should localize calendar source: ${pill.title}`);
  }
  assert.equal(env.getFetchCalls(), 1, 'Language switching must NOT refetch /api/health for season pill');

  // Verify default (no summer window covers this date) localization
  env.setMockSchedule({ season: 'winter', seasonSource: 'default (no summer window covers this date)', seasonKnown: true });
  await TransitUtils.showSeasonPill('header-season-pill');
  for (const lang of ['ca', 'es', 'en']) {
    ArriboI18n.setLang(lang);
    const pill = env.documentObj.getElementById('header-season-pill');
    assert.equal(pill.textContent, expectations[lang].seasonWinter);
    assert.ok(
      pill.title.includes(expectations[lang].seasonSrcNoSummer),
      `Season tooltip in ${lang} should localize default-no-summer source, got: ${pill.title}`
    );
  }

  // Verify notice, window, and unknown raw fallback sources
  env.setMockSchedule({ season: 'summer', seasonSource: 'notice (horari especial)', seasonKnown: true });
  await TransitUtils.showSeasonPill('header-season-pill');
  for (const lang of ['ca', 'es', 'en']) {
    ArriboI18n.setLang(lang);
    const pill = env.documentObj.getElementById('header-season-pill');
    assert.ok(pill.title.includes(expectations[lang].seasonSrcNotice), `Notice source in ${lang}: ${pill.title}`);
  }

  env.setMockSchedule({ season: 'summer', seasonSource: 'summer window 2026', seasonKnown: true });
  await TransitUtils.showSeasonPill('header-season-pill');
  for (const lang of ['ca', 'es', 'en']) {
    ArriboI18n.setLang(lang);
    const pill = env.documentObj.getElementById('header-season-pill');
    assert.ok(pill.title.includes(expectations[lang].seasonSrcWindow), `Window source in ${lang}: ${pill.title}`);
  }

  env.setMockSchedule({ season: 'winter', seasonSource: 'custom-unknown-source', seasonKnown: false });
  await TransitUtils.showSeasonPill('header-season-pill');
  for (const lang of ['ca', 'es', 'en']) {
    ArriboI18n.setLang(lang);
    const pill = env.documentObj.getElementById('header-season-pill');
    assert.equal(pill.textContent, `${expectations[lang].seasonWinter}?`);
    assert.ok(pill.title.includes('custom-unknown-source'), `Unknown source must fall back to raw text in ${lang}: ${pill.title}`);
  }

  // 9. Data-quality tier keys and observatori/observatori/operators.js runtime rules
  for (const key of [
    'tier.measured',
    'tier.predicted',
    'tier.timetable',
    'tier.method.gps',
    'tier.method.operator_delay',
    'tier.method.operator_prediction',
    'tier.noRealtime',
    'tier.groupMeasured',
    'tier.groupPredicted',
    'tier.groupTimetable',
    'tier.predictedNote'
  ]) {
    for (const lang of ['ca', 'es', 'en']) {
      assert.ok(key in STRINGS[lang] && STRINGS[lang][key].length > 0, `Missing ${lang}.${key}`);
    }
  }

  // Verify dades.html carries Mataró Bus measured/gps data-i18n attributes
  const dadesHtml = fl.read('public/dades.html');
  assert.ok(dadesHtml.includes('data-i18n="tier.measured"'), 'dades.html must show Mataró Bus tier.measured badge');
  assert.ok(dadesHtml.includes('data-i18n="tier.method.gps"'), 'dades.html must show Mataró Bus tier.method.gps explanation');

  async function runOperatorsScenario(operatorsPayload) {
    const listeners = new Map();
    const elements = new Map();
    function makeEl(id) {
      return {
        id,
        hidden: true,
        innerHTML: '',
        textContent: '',
        title: '',
        dataset: {},
        classList: {
          _set: new Set(),
          toggle(cls, force) { if (force) this._set.add(cls); else this._set.delete(cls); },
          contains(cls) { return this._set.has(cls); }
        },
        setAttribute() {},
        removeAttribute() {},
        querySelectorAll() { return []; },
        addEventListener() {}
      };
    }
    const documentObj = {
      readyState: 'complete',
      hidden: false,
      title: '',
      body: { dataset: {} },
      documentElement: { lang: 'ca', setAttribute() {} },
      getElementById(id) {
        if (!elements.has(id)) elements.set(id, makeEl(id));
        return elements.get(id);
      },
      querySelectorAll() { return []; },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of listeners.get(ev.type) || []) fn(ev);
      }
    };
    const sandbox = {
      console, Date, Math, Number, String, Array, Object, Map, Set, RegExp, Intl, URL, URLSearchParams,
      CustomEvent: class CustomEvent { constructor(type, init = {}) { this.type = type; this.detail = init.detail; } },
      localStorage: { getItem: () => null, setItem: () => {} },
      navigator: { languages: ['ca-ES'], language: 'ca-ES' },
      location: { search: '', href: 'http://localhost:3000/dades.html' },
      history: { replaceState() {} },
      setInterval: () => 0,
      clearInterval: () => {},
      document: documentObj,
      fetch: async (url) => {
        if (String(url).startsWith('/api/analytics/operators')) {
          return { ok: true, json: async () => ({ operators: operatorsPayload, generatedAt: 1760000000000 }) };
        }
        return { ok: true, json: async () => ({ lines: [], operators: [] }) };
      }
    };
    sandbox.window = sandbox;
    sandbox.self = sandbox;
    sandbox.globalThis = sandbox;
    vm.createContext(sandbox);
    fl.loadSharedUtils(sandbox);
    for (const code of ['ca', 'es', 'en']) {
      for (const localeFile of fl.I18N_LOCALE_FILES(code, ['common', 'dades'])) {
        vm.runInContext(fl.read(localeFile), sandbox, { filename: localeFile });
      }
    }
    vm.runInContext(fl.read(fl.I18N_ENGINE_FILE), sandbox, { filename: fl.I18N_ENGINE_FILE });
    vm.runInContext(fl.read(fl.OPERATORS_FILE), sandbox, { filename: fl.OPERATORS_FILE });
    await new Promise(r => setImmediate(r));
    return {
      sandbox,
      body: documentObj.getElementById('operators-body'),
      section: documentObj.getElementById('operators-section')
    };
  }

  const baseOp = {
    visits: 42,
    trips: 12,
    onTimeMaxMins: 5,
    onTimePct: 88,
    avgDelay: 2.1,
    maxDelay: 11,
    buckets: { early: 2, onTime: 35, late15: 5, late30: 0, late60: 0, lateOver60: 0 },
    lines: [{ line: 'R1', avgDelay: 2.1, onTimePct: 88, maxDelay: 11, visits: 42 }],
    worstStations: [{ station: 'Mataró', avgDelay: 2.4, visits: 20 }],
    source: 'GTFS-RT',
    feed: { vehiclesNow: 8, fetchAgeSec: 12 }
  };

  // 9a. Missing tier/method works cleanly and renders nothing for tier/method
  {
    const res = await runOperatorsScenario([{ ...baseOp, id: 'renfe_rodalies', name: 'Rodalies de Catalunya' }]);
    assert.equal(res.section.hidden, false);
    assert.ok(!res.body.innerHTML.includes('data-tier='), 'Missing tier must render no tier badge');
    assert.ok(!res.body.innerHTML.includes('data-method='), 'Missing method must render no method line');
    assert.ok(res.body.innerHTML.includes('class="op-kpis"'), 'KPIs must still render when tier/method absent');
  }

  // 9b. Measured operators show localized tier badge + method explanation and redraw on arribo:lang
  const unesc = s => String(s).replace(/&#39;/g, "'").replace(/&quot;/g, '"').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
  {
    const res = await runOperatorsScenario([
      { ...baseOp, id: 'renfe_rodalies', name: 'Rodalies de Catalunya', tier: 'measured', method: 'operator_delay' },
      { ...baseOp, id: 'fgc', name: 'FGC', tier: 'measured', method: 'operator_prediction' }
    ]);
    assert.equal(res.body.classList.contains('op-grid-grouped'), false, 'Same-tier measured ops stay in standard grid');
    for (const lang of ['ca', 'es', 'en']) {
      res.sandbox.ArriboI18n.setLang(lang);
      const html = res.body.innerHTML;
      const text = unesc(html);
      assert.ok(text.includes(STRINGS[lang]['tier.measured']), `Missing measured badge in ${lang}`);
      assert.ok(text.includes(STRINGS[lang]['tier.method.operator_delay']), `Missing operator_delay method in ${lang}`);
      assert.ok(text.includes(STRINGS[lang]['tier.method.operator_prediction']), `Missing operator_prediction method in ${lang}`);
      assert.ok(html.includes('class="op-kpis"'), `Measured ops must show KPIs in ${lang}`);
    }
  }

  // 9c. Timetable-tier operator shows NO punctuality numbers at all (even if payload includes stats)
  {
    const res = await runOperatorsScenario([
      { ...baseOp, id: 'regional_tt', name: 'Regional Bus', tier: 'timetable', source: 'Static GTFS' }
    ]);
    assert.equal(res.section.hidden, false, 'Timetable-only operator must still display section');
    for (const lang of ['ca', 'es', 'en']) {
      res.sandbox.ArriboI18n.setLang(lang);
      const html = res.body.innerHTML;
      assert.ok(html.includes(STRINGS[lang]['tier.timetable']), `Missing timetable badge in ${lang}`);
      assert.ok(html.includes(STRINGS[lang]['tier.noRealtime']), `Missing no-realtime text in ${lang}`);
      assert.ok(!html.includes('class="op-kpis"'), `Timetable tier must NOT render KPIs in ${lang}`);
      assert.ok(!html.includes('class="op-bar"'), `Timetable tier must NOT render bucket bar in ${lang}`);
      assert.ok(!html.includes('class="op-table"'), `Timetable tier must NOT render lines table in ${lang}`);
      assert.ok(!html.includes('class="op-stations"'), `Timetable tier must NOT render worst stations in ${lang}`);
      assert.ok(!html.includes('88%') && !html.includes('88 %'), `Timetable tier must NOT leak onTimePct in ${lang}`);
      assert.ok(!html.includes(STRINGS[lang]['ops.realtimeForecast']), `Timetable tier must NOT show realtimeForecast chip in ${lang}`);
    }
  }

  // 9d. Predicted operator is separated into its own tier group and never mixed with measured ones
  {
    const res = await runOperatorsScenario([
      { ...baseOp, id: 'renfe_rodalies', name: 'Rodalies de Catalunya', tier: 'measured', method: 'operator_delay' },
      { ...baseOp, id: 'pred_rail', name: 'Predicted Rail', tier: 'predicted', method: 'operator_prediction' }
    ]);
    assert.equal(res.body.classList.contains('op-grid-grouped'), true, 'Mixed measured+predicted must enable grouped layout');
    for (const lang of ['ca', 'es', 'en']) {
      res.sandbox.ArriboI18n.setLang(lang);
      const html = res.body.innerHTML;
      const mStart = html.indexOf('data-tier-group="measured"');
      const pStart = html.indexOf('data-tier-group="predicted"');
      assert.ok(mStart >= 0 && pStart > mStart, `Measured and predicted must be in separate tier groups in ${lang}`);
      const measuredBlock = html.slice(mStart, pStart);
      const predictedBlock = html.slice(pStart);
      assert.ok(measuredBlock.includes('Rodalies de Catalunya') && !measuredBlock.includes('Predicted Rail'), 'Measured group must only contain measured ops');
      assert.ok(predictedBlock.includes('Predicted Rail') && !predictedBlock.includes('Rodalies de Catalunya'), 'Predicted group must only contain predicted ops');
      assert.ok(predictedBlock.includes(STRINGS[lang]['tier.predicted']), `Predicted group must show predicted badge in ${lang}`);
      assert.ok(predictedBlock.includes(STRINGS[lang]['tier.predictedNote']), `Predicted group must show separation note in ${lang}`);
    }
  }

  // 9e. Operator delay verdicts and cell classes respect each operator's onTimeMaxMins (falling back to 5)
  {
    const res = await runOperatorsScenario([
      {
        ...baseOp,
        id: 'sagales',
        name: 'Sagalés',
        mode: 'bus',
        onTimeMaxMins: 3,
        avgDelay: 4.3,
        lines: [{ line: '400', avgDelay: 4.3, onTimePct: 59.2, maxDelay: 12, visits: 42 }],
        worstStations: [{ station: 'Granollers', avgDelay: 4.3, visits: 20 }]
      },
      {
        ...baseOp,
        id: 'renfe_rodalies',
        name: 'Rodalies de Catalunya',
        mode: 'rail',
        onTimeMaxMins: 5,
        avgDelay: 4.3,
        lines: [{ line: 'R1', avgDelay: 4.3, onTimePct: 88, maxDelay: 11, visits: 42 }],
        worstStations: [{ station: 'Mataró', avgDelay: 4.3, visits: 20 }]
      },
      {
        ...baseOp,
        id: 'fallback_op',
        name: 'Fallback Op',
        mode: 'rail',
        onTimeMaxMins: undefined,
        avgDelay: 4.3,
        lines: [{ line: 'F1', avgDelay: 4.3, onTimePct: 88, maxDelay: 11, visits: 42 }],
        worstStations: [{ station: 'Estació', avgDelay: 4.3, visits: 20 }]
      }
    ]);
    const html = res.body.innerHTML;
    const sagCard = html.slice(html.indexOf('id="op-sagales"'), html.indexOf('id="op-renfe_rodalies"'));
    const railCard = html.slice(html.indexOf('id="op-renfe_rodalies"'), html.indexOf('id="op-fallback_op"'));
    const fallbackCard = html.slice(html.indexOf('id="op-fallback_op"'));

    assert.ok(sagCard.includes('kpi-value is-warn'), `Sagalés (+4.3 min, onTimeMaxMins: 3) KPI must be is-warn, got: ${sagCard}`);
    assert.ok(!sagCard.includes('kpi-value is-good'), 'Sagalés (+4.3 min, onTimeMaxMins: 3) KPI must NOT be is-good');
    assert.ok(sagCard.includes('class="op-late"'), 'Sagalés line/station +4.3 min must be op-late');
    assert.ok(!sagCard.includes('class="op-ontime"'), 'Sagalés line/station +4.3 min must NOT be op-ontime');

    assert.ok(railCard.includes('kpi-value is-good'), 'Rail (+4.3 min, onTimeMaxMins: 5) KPI must stay is-good');
    assert.ok(railCard.includes('class="op-ontime"'), 'Rail line/station +4.3 min must stay op-ontime');

    assert.ok(fallbackCard.includes('kpi-value is-good'), 'Missing onTimeMaxMins must fall back to 5 (is-good at +4.3 min)');
    assert.ok(fallbackCard.includes('class="op-ontime"'), 'Missing onTimeMaxMins must fall back to 5 (op-ontime at +4.3 min)');
  }

  // 10. Service worker slim precache & on-demand route/asset caching
  {
    const cacheStore = new Map();
    const swListeners = {};
    let online = true;
    const swSandbox = {
      URL,
      Headers,
      Response,
      location: { origin: 'https://arribo.example' },
      caches: {
        async open(name) {
          if (!cacheStore.has(name)) cacheStore.set(name, new Map());
          const map = cacheStore.get(name);
          const keyOf = req => (typeof req === 'string' ? req : new URL(req.url, 'https://arribo.example').pathname + new URL(req.url, 'https://arribo.example').search);
          return {
            async add(url) { map.set(keyOf(url), new Response(`precached:${url}`, { status: 200 })); },
            async addAll(urls) {
              const entries = [];
              for (const url of urls) {
                if (!online) throw new Error(`offline:${url}`);
                entries.push([keyOf(url), new Response(`precached:${url}`, { status: 200 })]);
              }
              for (const [k, v] of entries) map.set(k, v);
            },
            async put(req, res) { map.set(keyOf(req), res); },
            async match(req) { return map.get(keyOf(req)) || undefined; },
            async delete(req) { map.delete(keyOf(req)); },
            async keys() { return [...map.keys()].map(k => ({ url: `https://arribo.example${k}` })); }
          };
        },
        async keys() { return [...cacheStore.keys()]; },
        async delete(name) { cacheStore.delete(name); }
      },
      fetch: async req => {
        if (!online) throw new Error('offline');
        const u = typeof req === 'string' ? req : req.url;
        return new Response(`net:${u}`, { status: 200 });
      },
      addEventListener(type, fn) { swListeners[type] = fn; },
      skipWaiting() {},
      clients: { claim: async () => {} }
    };
    swSandbox.self = swSandbox;
    vm.createContext(swSandbox);
    vm.runInContext(swSrc, swSandbox, { filename: 'public/sw.js' });

    let installDone;
    swListeners.install({ waitUntil(p) { installDone = p; } });
    await installDone;

    const shellCacheName = [...cacheStore.keys()][0];
    const precached = [...cacheStore.get(shellCacheName).keys()];
    const expectedHomeShell = [
      '/index.html',
      '/manifest.webmanifest',
      '/icons/icon-192.png',
      '/icons/icon-512.png',
      `/css/base.css?v=${swVer}`,
      `/css/index.css?v=${swVer}`,
      ...[
        ...fl.SHARED_UTILS_FILES,
        ...fl.I18N_LOCALE_FILES('ca', ['common', 'main']),
        fl.I18N_ENGINE_FILE,
        fl.STORAGE_FILE,
        fl.REQUESTS_FILE,
        fl.PWA_FILE,
        fl.STOP_FEATURES_FILE,
        fl.JOURNEYS_FILE,
        fl.JOURNEY_CONTROLS_FILE,
        ...fl.MAP_FILES,
        ...fl.NETWORK_MAP_FILES,
        ...fl.MAIN_APP_CORE_FILES,
        fl.MAIN_APP_BOOT_FILE
      ].map(rel => `/${rel.replace(/^public\//, '')}?v=${swVer}`)
    ];
    assert.equal(precached.length, expectedHomeShell.length, `Expected ${expectedHomeShell.length} home shell precache entries, got ${precached.length}: ${precached.join(', ')}`);
    for (const asset of expectedHomeShell) {
      assert.ok(precached.includes(asset), `STATIC_SHELL_ASSETS must precache ${asset}`);
    }
    const forbiddenAssets = [
      '/',
      '/plan',
      '/plan.html',
      '/dades',
      '/dades.html',
      '/observatori',
      '/fonts',
      '/fonts.html',
      '/sobre',
      '/sobre.html',
      ...fl.OBSERVATORI_CORE_FILES.map(rel => `/${rel.replace(/^public\//, '')}?v=${swVer}`),
      `/${fl.OBSERVATORI_BOOT_FILE.replace(/^public\//, '')}?v=${swVer}`,
      `/${fl.OPERATORS_FILE.replace(/^public\//, '')}?v=${swVer}`,
      ...fl.PLANNER_CORE_FILES.map(rel => `/${rel.replace(/^public\//, '')}?v=${swVer}`),
      `/${fl.PLANNER_BOOT_FILE.replace(/^public\//, '')}?v=${swVer}`,
      `/${fl.SOURCES_FILE.replace(/^public\//, '')}?v=${swVer}`,
      `/${fl.ABOUT_FILE.replace(/^public\//, '')}?v=${swVer}`,
      `/css/plan.css?v=${swVer}`,
      `/css/dades.css?v=${swVer}`,
      `/js/i18n/dades/ca.js?v=${swVer}`,
      `/js/i18n/plan/ca.js?v=${swVer}`,
      `/js/i18n/static/ca.js?v=${swVer}`,
      `/js/i18n/common/es.js?v=${swVer}`,
      `/js/i18n/main/es.js?v=${swVer}`,
      `/js/i18n/common/en.js?v=${swVer}`,
      `/js/i18n/main/en.js?v=${swVer}`
    ];
    for (const forbidden of forbiddenAssets) {
      assert.ok(!precached.includes(forbidden), `STATIC_SHELL_ASSETS must not precache ${forbidden}`);
    }

    async function swFetch(pathAndQuery, mode = 'cors') {
      let responsePromise = null;
      swListeners.fetch({
        request: { method: 'GET', url: `https://arribo.example${pathAndQuery}`, mode },
        respondWith(p) { responsePromise = p; }
      });
      return responsePromise ? await responsePromise : null;
    }

    // Online visits to /plan, /dades, /fonts and their versioned assets cache them for offline reload
    online = true;
    for (const route of ['/plan', '/dades', '/fonts']) {
      const res = await swFetch(route, 'navigate');
      assert.equal(res.status, 200);
    }
    for (const asset of [`/css/plan.css?v=${swVer}`, `/css/dades.css?v=${swVer}`, `/js/screens/planner/planner-core.js?v=${swVer}`, `/js/i18n/common/es.js?v=${swVer}`, `/js/i18n/plan/es.js?v=${swVer}`]) {
      const res = await swFetch(asset);
      assert.equal(res.status, 200);
    }

    online = false;
    for (const [route, expectedBody] of [['/plan', 'net:https://arribo.example/plan'], ['/dades', 'net:https://arribo.example/dades'], ['/fonts', 'net:https://arribo.example/fonts']]) {
      const res = await swFetch(route, 'navigate');
      assert.equal(res.status, 200, `Offline reload of ${route} must succeed`);
      assert.equal(await res.text(), expectedBody);
    }
    for (const asset of [`/css/plan.css?v=${swVer}`, `/css/dades.css?v=${swVer}`, `/js/screens/planner/planner-core.js?v=${swVer}`, `/js/i18n/common/es.js?v=${swVer}`, `/js/i18n/plan/es.js?v=${swVer}`]) {
      const res = await swFetch(asset);
      assert.equal(res.status, 200, `Offline fetch of ${asset} must succeed`);
    }

    // Unversioned modular CSS slices are cached online and served offline,
    // while top-level entrypoints, unversioned JS, mismatched versions, and `..` paths remain rejected.
    online = true;
    const modularSlices = ['/css/core/tokens.css', '/css/plan/layout.css'];
    for (const slice of modularSlices) {
      const res = await swFetch(slice);
      assert.ok(res, `Online fetch of modular CSS slice ${slice} must be intercepted by SW`);
      assert.equal(res.status, 200, `Online fetch of ${slice} must succeed`);
      assert.equal(await res.text(), `net:https://arribo.example${slice}`);
    }

    const rejectedUnversioned = [
      '/css/base.css',
      '/css/plan.css',
      '/js/shared/utils.js',
      '/css/core/tokens.css?v=0.0.0',
      '/css/core/../base.css',
      '/css/core/..tokens.css',
      '/css/core/%2e%2e/tokens.css'
    ];
    for (const bad of rejectedUnversioned) {
      const res = await swFetch(bad);
      assert.equal(res, null, `SW must bypass ${bad}`);
    }

    online = false;
    for (const slice of modularSlices) {
      const res = await swFetch(slice);
      assert.ok(res, `Offline fetch of modular CSS slice ${slice} must be served by SW`);
      assert.equal(res.status, 200, `Offline fetch of ${slice} must succeed`);
      assert.equal(await res.text(), `net:https://arribo.example${slice}`);
    }
  }

  // 9. Observatori error state re-renders on arribo:lang (termometre, incidents, monthly, operators)
  {
    const makeObsEl = (id = '') => {
      const attrs = new Map();
      const listeners = new Map();
      return {
        id,
        innerHTML: '',
        textContent: '',
        hidden: false,
        style: {},
        dataset: {},
        classList: {
          _s: new Set(),
          add(c) { this._s.add(c); },
          remove(c) { this._s.delete(c); },
          toggle(c, f) { if (f === undefined) { if (this._s.has(c)) this._s.delete(c); else this._s.add(c); } else if (f) this._s.add(c); else this._s.delete(c); },
          contains(c) { return this._s.has(c); }
        },
        setAttribute(k, v) { attrs.set(k, String(v)); },
        getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
        addEventListener(type, fn) {
          if (!listeners.has(type)) listeners.set(type, new Set());
          listeners.get(type).add(fn);
        },
        querySelector: () => null,
        querySelectorAll: () => [],
        closest: () => null,
        contains: () => false
      };
    };

    const obsEls = new Map();
    for (const id of [
      'journalism-content-container',
      'journalism-termometre-container',
      'journalism-incidents-container',
      'journalism-monthly-container',
      'journalism-search-bar-wrap',
      'journalism-line-filter',
      'btn-retry-incidents-tab',
      'btn-retry-monthly-report'
    ]) {
      obsEls.set(id, makeObsEl(id));
    }

    const obsEnv = loadI18nAndUtils({
      preloadAllLocales: true,
      namespaces: ['common', 'dades'],
      languages: ['ca-ES']
    });
    const sb = obsEnv.sandbox;
    sb.document.getElementById = (id) => obsEls.get(id) || null;
    sb.document.body = { dataset: { dadesScope: 'bus' }, classList: makeObsEl().classList };
    sb.setTimeout = setTimeout;
    sb.clearTimeout = clearTimeout;
    sb.AbortController = AbortController;
    sb.URL = URL;
    sb.window = sb;
    sb.globalThis = sb;
    vm.runInContext(fl.read('public/js/shared/requests.js'), sb, { filename: 'public/js/shared/requests.js' });
    vm.runInContext(fl.read('public/js/screens/observatori/obs-core.js'), sb, { filename: 'public/js/screens/observatori/obs-core.js' });
    vm.runInContext(fl.read('public/js/screens/observatori/obs-termometre.js'), sb, { filename: 'public/js/screens/observatori/obs-termometre.js' });
    vm.runInContext(fl.read('public/js/screens/observatori/obs-incidents.js'), sb, { filename: 'public/js/screens/observatori/obs-incidents.js' });
    vm.runInContext(fl.read('public/js/screens/observatori/obs-monthly.js'), sb, { filename: 'public/js/screens/observatori/obs-monthly.js' });

    const app = Object.create(sb.ObservatoriApp.prototype);
    app.currentTab = 'termometre';
    app.availableLines = [];
    app._incidentCache = new Map();
    app._journalismCache = new Map();
    app._termometreCache = new Map();
    app._monthlyCache = new Map();
    app._termometreStatus = null;
    app._incidentsStatus = null;
    app._monthlyStatus = null;
    app.showGpsGaps = () => {};
    app.renderLineFilter = () => {};
    app.updateScopeHeader = () => {};
    app._activeScopeKey = () => 'bus';

    // 9a. Termòmetre error state re-renders on language switch and clears on success
    app._termometreReq = {
      cancel() {},
      async json() { throw new Error('network down'); }
    };
    await app.loadTermometre(24, true);
    assert.ok(obsEls.get('journalism-termometre-container').innerHTML.includes(STRINGS.ca['dades.termConnError']));
    await sb.ArriboI18n.setLang('en');
    app.onLangChange();
    assert.ok(obsEls.get('journalism-termometre-container').innerHTML.includes(STRINGS.en['dades.termConnError']));
    await sb.ArriboI18n.setLang('es');
    app.onLangChange();
    assert.ok(obsEls.get('journalism-termometre-container').innerHTML.includes(STRINGS.es['dades.termConnError']));

    // Subsequent success clears _termometreStatus
    app.renderTermometreScorecard = () => {
      app._termometreStatus = null;
      obsEls.get('journalism-termometre-container').innerHTML = 'OK_TERMOMETRE';
    };
    app._termometreReq = {
      cancel() {},
      async json() { return { success: true, termometre: { grade: 'A', totalTripsAnalyzed: 10 } }; }
    };
    await app.loadTermometre(24, true);
    assert.equal(app._termometreStatus, null);
    assert.equal(obsEls.get('journalism-termometre-container').innerHTML, 'OK_TERMOMETRE');

    // 9b. Incidents error state re-renders on language switch and clears on success
    app.currentTab = 'incidents';
    await sb.ArriboI18n.setLang('ca');
    app._incidentReq = {
      cancel() {},
      async json() { throw new Error('incidents down'); }
    };
    await app.openDelayIncidentsView('L1', 168, 'top', 1, true);
    assert.ok(obsEls.get('journalism-incidents-container').innerHTML.includes(STRINGS.ca['dades.incErrText']));
    await sb.ArriboI18n.setLang('en');
    app.onLangChange();
    assert.ok(obsEls.get('journalism-incidents-container').innerHTML.includes(STRINGS.en['dades.incErrText']));
    assert.ok(obsEls.get('journalism-incidents-container').innerHTML.includes(STRINGS.en['dades.incErrRetry']));

    // 9c. Monthly error state (including mUnavailable and TimeoutError) re-renders on language switch
    app.currentTab = 'monthly';
    await sb.ArriboI18n.setLang('ca');
    app._monthlyReq = {
      cancel() {},
      async json() { return { success: false }; }
    };
    await app.loadMonthlyReport('2026-10', true);
    assert.ok(obsEls.get('journalism-monthly-container').innerHTML.includes(STRINGS.ca['dades.mUnavailable']));
    await sb.ArriboI18n.setLang('en');
    app.onLangChange();
    assert.ok(obsEls.get('journalism-monthly-container').innerHTML.includes(STRINGS.en['dades.mUnavailable']));
    assert.ok(obsEls.get('journalism-monthly-container').innerHTML.includes(STRINGS.en['dades.mRetryBtn']));

    const timeoutErr = new Error('timeout');
    timeoutErr.name = 'TimeoutError';
    app._monthlyReq = {
      cancel() {},
      async json() { throw timeoutErr; }
    };
    await app.loadMonthlyReport('2026-10', true);
    assert.ok(obsEls.get('journalism-monthly-container').innerHTML.includes(STRINGS.en['dades.mTimeoutError']));
    await sb.ArriboI18n.setLang('es');
    app.onLangChange();
    assert.ok(obsEls.get('journalism-monthly-container').innerHTML.includes(STRINGS.es['dades.mTimeoutError']));

    // 9d. observatori/operators.js re-renders ops.loadError on arribo:lang when initial fetch fails (lastOps empty)
    const opsEls = new Map();
    for (const id of ['operators-section', 'operators-body', 'operators-updated']) {
      opsEls.set(id, makeObsEl(id));
    }
    opsEls.get('operators-section').hidden = true;
    const opsEnv = loadI18nAndUtils({
      preloadAllLocales: true,
      namespaces: ['common', 'dades'],
      languages: ['ca-ES']
    });
    const opSb = opsEnv.sandbox;
    opSb.document.getElementById = (id) => opsEls.get(id) || null;
    opSb.document.body = { dataset: {} };
    opSb.document.visibilityState = 'visible';
    opSb.location = { search: '' };
    opSb.setInterval = () => 1;
    opSb.clearInterval = () => {};
    opSb.setTimeout = setTimeout;
    opSb.clearTimeout = clearTimeout;
    opSb.AbortController = AbortController;
    opSb.fetch = async (url) => {
      if (String(url).includes('/api/analytics/operators')) throw new Error('network error');
      return { ok: true, json: async () => ({ enabled: false, lines: [], operators: [] }) };
    };
    vm.runInContext(fl.read('public/js/shared/requests.js'), opSb, { filename: 'public/js/shared/requests.js' });
    vm.runInContext(fl.read('public/js/screens/observatori/operators.js'), opSb, { filename: 'public/js/screens/observatori/operators.js' });
    await new Promise(r => setImmediate(r));
    await new Promise(r => setImmediate(r));
    assert.equal(opsEls.get('operators-section').hidden, false);
    assert.ok(opsEls.get('operators-body').innerHTML.includes(opSb.TransitUtils.esc(STRINGS.ca['ops.loadError'])));
    await opSb.ArriboI18n.setLang('en');
    assert.ok(opsEls.get('operators-body').innerHTML.includes(opSb.TransitUtils.esc(STRINGS.en['ops.loadError'])));
    await opSb.ArriboI18n.setLang('es');
    assert.ok(opsEls.get('operators-body').innerHTML.includes(opSb.TransitUtils.esc(STRINGS.es['ops.loadError'])));
  }

  // 10. Mobile drag handle, vehicle modal language switch, schedule dock entry, and footer mailto across pages
  {
    const createdById = new Map();
    const allDomEls = [];
    const makeDomEl = (tag = 'div', id = '') => {
      const attrs = new Map();
      const classes = new Set();
      const listeners = new Map();
      const children = [];
      const el = {
        tagName: tag.toUpperCase(),
        id,
        className: '',
        _innerHTML: '',
        textContent: '',
        dataset: {},
        style: {
          setProperty() {},
          removeProperty() {},
          getPropertyValue() { return ''; }
        },
        classList: {
          add(...cs) { cs.forEach(c => classes.add(c)); },
          remove(...cs) { cs.forEach(c => classes.delete(c)); },
          toggle(c, f) { if (f === undefined) { if (classes.has(c)) classes.delete(c); else classes.add(c); } else if (f) classes.add(c); else classes.delete(c); },
          contains(c) { return classes.has(c); }
        },
        setAttribute(k, v) {
          attrs.set(k, String(v));
          if (k === 'data-i18n-aria-label') el.dataset.i18nAriaLabel = String(v);
        },
        getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
        addEventListener(type, fn) {
          if (!listeners.has(type)) listeners.set(type, new Set());
          listeners.get(type).add(fn);
        },
        appendChild(child) {
          children.push(child);
          if (child.id) createdById.set(child.id, child);
          allDomEls.push(child);
          return child;
        },
        matches(sel) {
          if (sel === '[data-i18n-aria-label]') return attrs.has('data-i18n-aria-label') || el.dataset.i18nAriaLabel !== undefined;
          return false;
        },
        querySelector(sel) {
          if (sel === '.mobile-sheet-drag-handle') return children.find(c => c.className === 'mobile-sheet-drag-handle') || null;
          return null;
        },
        querySelectorAll(sel) {
          if (sel === '[data-i18n-aria-label]') return children.filter(c => c.matches(sel));
          return [];
        },
        get innerHTML() { return this._innerHTML; },
        set innerHTML(val) {
          this._innerHTML = String(val);
          if (this._innerHTML.includes('id="vehicle-modal-close-btn"') && !createdById.has('vehicle-modal-close-btn')) {
            const closeBtn = makeDomEl('button', 'vehicle-modal-close-btn');
            const bodyDiv = makeDomEl('div', 'vehicle-modal-body');
            createdById.set('vehicle-modal-close-btn', closeBtn);
            createdById.set('vehicle-modal-body', bodyDiv);
            allDomEls.push(closeBtn, bodyDiv);
          }
        }
      };
      if (id) createdById.set(id, el);
      return el;
    };

    const card = makeDomEl('div', 'target-card');
    const bodyEl = makeDomEl('body', 'body');
    const mainEnv = loadI18nAndUtils({
      preloadAllLocales: true,
      namespaces: ['common', 'main'],
      languages: ['en-GB']
    });
    const sb = mainEnv.sandbox;
    sb.document.body = bodyEl;
    sb.document.createElement = (tag) => makeDomEl(tag);
    sb.document.getElementById = (id) => createdById.get(id) || null;
    sb.document.querySelector = (sel) => (sel === '#view-active-line .target-card' ? card : null);
    sb.document.querySelectorAll = (sel) => {
      if (sel === '[data-i18n-aria-label]') return allDomEls.filter(e => e.matches(sel));
      return [];
    };
    sb.TransitApp = function TransitApp() {};
    vm.runInContext(fl.read('public/js/screens/main/line-mobile.js'), sb, { filename: 'public/js/screens/main/line-mobile.js' });
    vm.runInContext(fl.read('public/js/screens/main/line-desktop.js'), sb, { filename: 'public/js/screens/main/line-desktop.js' });

    const app = new sb.TransitApp();
    app.mapController = {
      buildVehicleAriaLabel(bus) {
        return sb.ArriboI18n.t('map.vehicle.ariaLabel', { line: bus.lineCode, id: bus.vehicleRef, status: sb.ArriboI18n.t('map.vehicle.statusLive') });
      },
      buildBusPopupHtml(bus) {
        return `<div class="popup">${sb.ArriboI18n.lang}:${bus.lineCode || bus.mode || 'generic'}</div>`;
      }
    };
    app._openModalBackdrop = (m) => m.classList.add('active');
    app._closeModalBackdrop = (m) => m.classList.remove('active');

    // 10a. Mobile sheet drag handle gets data-i18n-aria-label and updates across languages
    app.setupMobileSheetDrag();
    const dragHandle = card.querySelector('.mobile-sheet-drag-handle');
    assert.ok(dragHandle, 'mobile sheet drag handle must be created');
    assert.equal(dragHandle.getAttribute('data-i18n-aria-label'), 'line.resizeAria');
    assert.equal(dragHandle.getAttribute('aria-label'), STRINGS.en['line.resizeAria']);
    await sb.ArriboI18n.setLang('es');
    assert.equal(dragHandle.getAttribute('aria-label'), STRINGS.es['line.resizeAria']);
    await sb.ArriboI18n.setLang('ca');
    assert.equal(dragHandle.getAttribute('aria-label'), STRINGS.ca['line.resizeAria']);

    // 10b. Vehicle modal dialog aria-label, close button, and refresh on language switch
    app.openVehicleModal({ lineCode: 'R1', vehicleRef: '447-01', mode: 'rail' }, {});
    const modal = createdById.get('vehicle-modal-backdrop');
    const closeBtn = createdById.get('vehicle-modal-close-btn');
    const modalBody = createdById.get('vehicle-modal-body');
    assert.equal(closeBtn.getAttribute('data-i18n-aria-label'), 'common.closeWindow');
    assert.equal(closeBtn.getAttribute('aria-label'), STRINGS.ca['common.closeWindow']);
    assert.ok(modal.getAttribute('aria-label').includes('Vehicle línia R1'));
    assert.equal(modalBody.innerHTML, '<div class="popup">ca:R1</div>');

    await sb.ArriboI18n.setLang('en');
    app.refreshVehicleModal();
    assert.equal(closeBtn.getAttribute('aria-label'), STRINGS.en['common.closeWindow']);
    assert.ok(modal.getAttribute('aria-label').includes('Vehicle line R1'));
    assert.equal(modalBody.innerHTML, '<div class="popup">en:R1</div>');

    // Rail mode without identity and missing-mode fallback
    app.openVehicleModal({ mode: 'rail' }, {});
    assert.equal(modal.getAttribute('aria-label'), STRINGS.en['netMap.modeRail']);
    app.openVehicleModal({}, {});
    assert.equal(modal.getAttribute('aria-label'), STRINGS.en['line.vehicleAria']);
    await sb.ArriboI18n.setLang('es');
    app.refreshVehicleModal();
    assert.equal(modal.getAttribute('aria-label'), STRINGS.es['line.vehicleAria']);

    // closeVehicleModal clears active vehicle modal so closed modal is not redrawn
    app.closeVehicleModal();
    assert.equal(app._activeVehicleModal, null);
    modalBody.innerHTML = 'CLOSED';
    await sb.ArriboI18n.setLang('en');
    app.refreshVehicleModal();
    assert.equal(modalBody.innerHTML, 'CLOSED');

    // 10c. enterActiveLineDesktop calls _applyScheduleDockLabels
    let dockCalls = 0;
    app._applyScheduleDockLabels = () => { dockCalls++; };
    app._applyMapExpandLabels = () => {};
    app.setupMobileSheetTabs = () => {};
    app.enterActiveLineDesktop();
    assert.equal(dockCalls, 1, 'enterActiveLineDesktop must call _applyScheduleDockLabels');

    // 10d. Footer mailto: links across index.html, dades.html, fonts.html, sobre.html all wire about.supportMailto (from common namespace)
    assert.ok('about.supportMailto' in BY_NAMESPACE.common.ca, 'about.supportMailto must live in common/ca.js');
    assert.ok('about.supportMailto' in BY_NAMESPACE.common.es, 'about.supportMailto must live in common/es.js');
    assert.ok('about.supportMailto' in BY_NAMESPACE.common.en, 'about.supportMailto must live in common/en.js');
    for (const rel of ['public/index.html', 'public/dades.html', 'public/fonts.html', 'public/sobre.html']) {
      const html = fl.read(rel);
      assert.match(html, /data-i18n-href="about\.supportMailto"/, `${rel} must wire data-i18n-href="about.supportMailto"`);
    }
    const footerLink = {
      dataset: { i18nHref: 'about.supportMailto' },
      href: 'mailto:suport@arribo.cat?subject=Incid%C3%A8ncia%20Arribo!'
    };
    const commonMailEnv = loadI18nAndUtils({
      i18nOnly: true,
      readyState: 'loading',
      languages: ['ca-ES'],
      namespaces: ['common', 'main'],
      staticEls: [footerLink]
    });
    await commonMailEnv.sandbox.ArriboI18n.ready;
    assert.equal(footerLink.href, STRINGS.ca['about.supportMailto']);
    await commonMailEnv.sandbox.ArriboI18n.setLang('en');
    assert.equal(footerLink.href, STRINGS.en['about.supportMailto']);
    await commonMailEnv.sandbox.ArriboI18n.setLang('es');
    assert.equal(footerLink.href, STRINGS.es['about.supportMailto']);

    // 10e. Health strip hint has no hardcoded est./prev. in English
    assert.equal(STRINGS.ca['dades.healthStripEstCount'], '{n} est./prev.');
    assert.equal(STRINGS.es['dades.healthStripEstCount'], '{n} est./prev.');
    assert.equal(STRINGS.en['dades.healthStripEstCount'], '{n} est./pred.');
  }

  console.log(`i18n_plan_test: OK (${allStaticKeys.size} static keys across ${htmlFiles.length} HTML files, ${foundJsKeys.size} JS keys across ${jsFiles.length} JS files, ${allKeys.size} total STRINGS, ${detectCases.length} auto-detect cases, 4 operator tier scenarios checked)`);
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
