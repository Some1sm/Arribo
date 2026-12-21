'use strict';

/**
 * test/about_sources_pages_test.js
 *
 * Offline node:vm behavioral test suites for:
 *  - public/js/screens/about/about.js (with real public/js/shared/theme.js)
 *  - public/js/screens/sources/sources.js (with real TransitUtils.esc from
 *    public/js/shared/formatters.js and real shared helpers via frontendLoader)
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createStorage(initial = {}) {
  const store = new Map(Object.entries(initial));
  return {
    getItem(k) { return store.has(k) ? store.get(k) : null; },
    setItem(k, v) { store.set(k, String(v)); },
    removeItem(k) { store.delete(k); },
    _dump() { return Object.fromEntries(store.entries()); }
  };
}

function createMiniDom({ initialTheme = 'dark' } = {}) {
  const byId = new Map();
  const docListeners = new Map();

  function makeEl(tag, id = null) {
    const attrs = new Map();
    const listeners = new Map();
    const children = [];
    const classes = new Set();
    const el = {
      tagName: String(tag).toUpperCase(),
      _id: id || '',
      get id() { return this._id; },
      set id(val) {
        if (this._id && byId.get(this._id) === this) byId.delete(this._id);
        this._id = String(val || '');
        if (this._id) byId.set(this._id, this);
      },
      className: '',
      innerHTML: '',
      textContent: '',
      hidden: false,
      dataset: {},
      children,
      classList: {
        add(c) { classes.add(c); },
        remove(c) { classes.delete(c); },
        contains(c) { return classes.has(c); },
        toggle(c, force) {
          if (force === undefined) {
            if (classes.has(c)) { classes.delete(c); return false; }
            classes.add(c);
            return true;
          }
          if (force) classes.add(c);
          else classes.delete(c);
          return Boolean(force);
        }
      },
      setAttribute(name, value) { attrs.set(name, String(value)); },
      getAttribute(name) { return attrs.has(name) ? attrs.get(name) : null; },
      hasAttribute(name) { return attrs.has(name); },
      removeAttribute(name) { attrs.delete(name); },
      appendChild(child) {
        children.push(child);
        if (child && child.id) byId.set(child.id, child);
        return child;
      },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      removeEventListener(type, fn) {
        const list = listeners.get(type);
        if (!list) return;
        const idx = list.indexOf(fn);
        if (idx >= 0) list.splice(idx, 1);
      },
      dispatchEvent(ev) {
        const event = typeof ev === 'string' ? { type: ev } : ev;
        for (const fn of [...(listeners.get(event.type) || [])]) fn(event);
      },
      click() {
        this.dispatchEvent({ type: 'click', stopPropagation() {}, preventDefault() {} });
      },
      contains(node) {
        if (node === this) return true;
        return children.some((c) => c === node || (typeof c.contains === 'function' && c.contains(node)));
      }
    };
    if (id) byId.set(id, el);
    return el;
  }

  const documentElement = makeEl('html');
  documentElement.setAttribute('data-theme', initialTheme);
  const head = makeEl('head');
  const body = makeEl('body');

  const doc = {
    readyState: 'loading',
    documentElement,
    head,
    body,
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return byId.get(id) || null; },
    querySelector(sel) {
      if (typeof sel === 'string' && sel.startsWith('#')) {
        return byId.get(sel.slice(1)) || null;
      }
      return null;
    },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = docListeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(ev) {
      const event = typeof ev === 'string' ? { type: ev } : ev;
      for (const fn of [...(docListeners.get(event.type) || [])]) fn(event);
    }
  };

  return { doc, documentElement, body, makeEl };
}

function createI18nMock(initialLang = 'ca', overrides = {}) {
  const dicts = {
    ca: {
      'sources.tierGps': 'GPS en temps real',
      'sources.tierGtfsrt': 'GTFS-RT en temps real',
      'sources.tierPred': 'Previsions en temps real',
      'sources.tierEst': 'Posició estimada',
      'sources.tierUnofficial': 'Temps real (no oficial)',
      'sources.tierSchedule': 'Horari GTFS',
      'sources.summary': '{ops} operadors · {lines} línies',
      'sources.empty': 'Cap operador actiu.',
      'sources.updated': 'Actualitzat {date}',
      'sources.announceLoaded': "S'han carregat {ops} operadors de transport i {lines} línies.",
      'sources.loadError': 'No s’han pogut carregar les fonts de dades.',
      'landing.linesOne': '{n} línia',
      'landing.linesMany': '{n} línies',
      'footer.sources': 'Fonts de dades',
      'footer.sourcesCount': 'Fonts de dades ({n})'
    },
    en: {
      'sources.tierGps': 'Live GPS',
      'sources.tierGtfsrt': 'Live GTFS-RT',
      'sources.tierPred': 'Live predictions',
      'sources.tierEst': 'Estimated position',
      'sources.tierUnofficial': 'Live (unofficial)',
      'sources.tierSchedule': 'GTFS schedule',
      'sources.summary': '{ops} operators · {lines} lines',
      'sources.empty': 'No active operators.',
      'sources.updated': 'Updated {date}',
      'sources.announceLoaded': 'Loaded {ops} transport operators and {lines} lines.',
      'sources.loadError': 'Could not load data sources.',
      'landing.linesOne': '{n} line',
      'landing.linesMany': '{n} lines',
      'footer.sources': 'Data sources',
      'footer.sourcesCount': 'Data sources ({n})'
    }
  };

  for (const [lang, entries] of Object.entries(overrides)) {
    dicts[lang] = { ...(dicts[lang] || {}), ...entries };
  }

  let lang = initialLang;
  return {
    get lang() { return lang; },
    setLang(next) { lang = next; },
    t(key, vars) {
      const table = dicts[lang] || dicts.ca;
      let str = Object.prototype.hasOwnProperty.call(table, key) ? table[key] : key;
      if (vars) {
        for (const [k, v] of Object.entries(vars)) {
          str = str.replace(new RegExp(`\\{${k}\\}`, 'g'), String(v));
        }
      }
      return str;
    }
  };
}

async function flushAsync() {
  for (let i = 0; i < 6; i++) {
    await new Promise((resolve) => setImmediate(resolve));
  }
}

function createSharedSandbox({ storage = {}, fetchImpl, i18n, initialTheme = 'dark', pwaInitSpy } = {}) {
  const dom = createMiniDom({ initialTheme });
  const localStorage = createStorage(storage);
  const announcements = [];
  const footerCalls = [];
  const rafQueue = [];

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
    WeakSet,
    Promise,
    RegExp,
    Error,
    URL,
    AbortController,
    setTimeout,
    clearTimeout,
    requestAnimationFrame(fn) {
      const id = rafQueue.push(fn);
      fn();
      return id;
    },
    cancelAnimationFrame() {},
    document: dom.doc,
    localStorage,
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    navigator: { onLine: true },
    fetch: fetchImpl,
    ArriboI18n: i18n,
    TransitPwa: {
      init() {
        if (pwaInitSpy) pwaInitSpy();
      }
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);

  // Wrap real TransitUtils.announceStatus and renderFooterSources so tests observe
  // both call counts/arguments AND real DOM mutations.
  const realUtils = sandbox.TransitUtils;
  sandbox.TransitUtils = Object.freeze({
    ...realUtils,
    announceStatus(msg, priority) {
      announcements.push({ msg, priority });
      return realUtils.announceStatus(msg, priority);
    },
    renderFooterSources(ops) {
      footerCalls.push(ops);
      return realUtils.renderFooterSources(ops);
    }
  });

  return { dom, localStorage, sandbox, announcements, footerCalls };
}

// ── 1. about.js behavioral tests ─────────────────────────────────────────────
async function testAboutHappyPath() {
  let pwaInitCount = 0;
  const fetchUrls = [];
  const sampleOps = [
    { id: 'mataro', name: 'Mataró Bus' },
    { id: 'fgc', name: 'FGC' },
    { id: 'rodalies', name: 'Rodalies' }
  ];

  const i18n = createI18nMock('ca');
  const { dom, localStorage, sandbox, footerCalls } = createSharedSandbox({
    storage: { arribo_theme: 'light' },
    i18n,
    pwaInitSpy: () => { pwaInitCount++; },
    fetchImpl: async (url) => {
      fetchUrls.push(url);
      return {
        ok: true,
        json: async () => ({ operators: sampleOps, lines: [] })
      };
    }
  });

  const themeBtn = dom.makeEl('button', 'btn-page-theme-toggle');
  const footerSources = dom.makeEl('a', 'footer-sources');
  dom.body.appendChild(themeBtn);
  dom.body.appendChild(footerSources);

  fl.runFilesInContext([fl.ABOUT_FILE], sandbox);

  // Before DOMContentLoaded, theme is still the initial attribute value and PWA/fetch haven't run
  assert.equal(pwaInitCount, 0, 'TransitPwa.init must wait for DOMContentLoaded');
  assert.equal(fetchUrls.length, 0, 'fetchLines must wait for DOMContentLoaded');

  dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
  await flushAsync();

  // Theme restored from localStorage via real shared/theme.js
  assert.equal(dom.documentElement.getAttribute('data-theme'), 'light', 'about.js must restore stored light theme');

  // Clicking #btn-page-theme-toggle flips theme and persists to localStorage
  themeBtn.click();
  assert.equal(dom.documentElement.getAttribute('data-theme'), 'dark', 'clicking theme toggle must switch light -> dark');
  assert.equal(localStorage.getItem('arribo_theme'), 'dark', 'theme toggle must persist dark to arribo_theme');
  assert.equal(localStorage.getItem('transit-theme'), 'dark', 'theme toggle must sync legacy theme key');

  themeBtn.click();
  assert.equal(dom.documentElement.getAttribute('data-theme'), 'light', 'second click must switch dark -> light');
  assert.equal(localStorage.getItem('arribo_theme'), 'light', 'second click must persist light to arribo_theme');

  // TransitPwa.init() invoked once
  assert.equal(pwaInitCount, 1, 'about.js must call TransitPwa.init() once on DOMContentLoaded');

  // fetchLines() fetched /api/lines and invoked renderFooterSources(data.operators)
  assert.deepEqual(fetchUrls, ['/api/lines'], 'about.js must fetch /api/lines via TransitUtils.fetchLines');
  assert.equal(footerCalls.length, 1, 'about.js must call renderFooterSources once with operators');
  assert.equal(JSON.parse(JSON.stringify(footerCalls[0])).length, 3);
  assert.equal(footerSources.textContent, 'Fonts de dades (3)', 'renderFooterSources must update #footer-sources text');

  ok('about.js restores theme, persists toggle clicks, initializes PWA, and renders footer sources');
}

async function testAboutErrorAndMissingOperators() {
  // Case A: rejected fetchLines() promise
  {
    const { dom, sandbox, footerCalls } = createSharedSandbox({
      i18n: createI18nMock('ca'),
      fetchImpl: async () => { throw new Error('offline network failure'); }
    });
    const footerSources = dom.makeEl('a', 'footer-sources');
    footerSources.textContent = 'Fonts de dades';
    dom.body.appendChild(footerSources);

    fl.runFilesInContext([fl.ABOUT_FILE], sandbox);
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushAsync();

    assert.equal(footerCalls.length, 0, 'rejected fetchLines must not call renderFooterSources');
    assert.equal(footerSources.textContent, 'Fonts de dades', 'rejected fetchLines must leave #footer-sources unchanged');
  }

  // Case B: payload without operators field
  {
    const { dom, sandbox, footerCalls } = createSharedSandbox({
      i18n: createI18nMock('ca'),
      fetchImpl: async () => ({
        ok: true,
        json: async () => ({ lines: [{ id: '1' }] })
      })
    });
    const footerSources = dom.makeEl('a', 'footer-sources');
    footerSources.textContent = 'Fonts de dades';
    dom.body.appendChild(footerSources);

    fl.runFilesInContext([fl.ABOUT_FILE], sandbox);
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushAsync();

    assert.equal(footerCalls.length, 0, 'payload without operators must not call renderFooterSources');
    assert.equal(footerSources.textContent, 'Fonts de dades');
  }

  // Case C: non-OK HTTP response (fetchLines resolves to null)
  {
    const { dom, sandbox, footerCalls } = createSharedSandbox({
      i18n: createI18nMock('ca'),
      fetchImpl: async () => ({ ok: false, status: 503 })
    });
    const footerSources = dom.makeEl('a', 'footer-sources');
    dom.body.appendChild(footerSources);

    fl.runFilesInContext([fl.ABOUT_FILE], sandbox);
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushAsync();

    assert.equal(footerCalls.length, 0, 'null fetchLines result must not call renderFooterSources');
  }

  ok('about.js handles rejected fetchLines(), missing operators, and HTTP failures without throwing');
}

// ── 2. sources.js behavioral tests ───────────────────────────────────────────
async function testSourcesCatalogEscapingTiersAndLangRerender() {
  let fetchCount = 0;
  let pwaInitCount = 0;

  const catalog = {
    operators: [
      {
        id: 'mataro',
        name: 'Mataró <Bus> & "Co"',
        // No realtime field -> must default to 'gps' because op.id === 'mataro'
        attribution: 'Dades de http://mataro.example/open (https://dades.example/feed?a=1&b=2) <script>alert(1)</script>',
        dataUpdatedAt: '2026-10-01 "<b>ok</b>"'
      },
      {
        id: 'fgc',
        name: 'FGC',
        realtime: 'gtfsrt',
        attribution: 'Open Data https://dadesobertes.fgc.cat/gtfs'
      },
      {
        id: 'moventis',
        name: 'Moventis',
        realtime: 'predictions',
        attribution: '   ' // whitespace-only -> must fall back to op.name
      },
      {
        id: 'est_op',
        name: 'EstOp',
        realtime: 'estimated',
        attribution: 'Estimated feed'
      },
      {
        id: 'unofficial_op',
        name: 'UnofficialOp',
        realtime: 'unofficial',
        attribution: 'Community feed'
      },
      {
        id: '<img src=x onerror=alert(1)>',
        // Missing name -> must fall back to escaped op.id
        realtime: '',
        attribution: 'Static GTFS schedule'
      },
      {
        id: 'explicit_gps',
        name: 'Explicit GPS',
        realtime: 'gps',
        attribution: 'GPS direct'
      }
    ],
    lines: [
      // Two lines without agencyId -> must default to 'mataro' (plural badge: 2)
      { id: '1' },
      { id: '2' },
      // One line for fgc -> singular badge: 1
      { id: 'S1', agencyId: 'fgc' },
      // Three lines for moventis -> plural badge: 3
      { id: 'C10', agencyId: 'moventis' },
      { id: 'E11.1', agencyId: 'moventis' },
      { id: 'E11.2', agencyId: 'moventis' }
      // est_op, unofficial_op, <img...>, explicit_gps have 0 lines -> omit line badge
    ]
  };

  const i18n = createI18nMock('ca');
  const { dom, localStorage, sandbox, announcements, footerCalls } = createSharedSandbox({
    storage: { arribo_theme: 'dark' },
    i18n,
    pwaInitSpy: () => { pwaInitCount++; },
    fetchImpl: async (url) => {
      assert.equal(url, '/api/lines', 'sources.js must fetch /api/lines');
      fetchCount++;
      return {
        ok: true,
        json: async () => catalog
      };
    }
  });

  const themeBtn = dom.makeEl('button', 'btn-page-theme-toggle');
  const grid = dom.makeEl('div', 'sources-operators-grid');
  const summary = dom.makeEl('span', 'sources-summary-pill');
  const footerSources = dom.makeEl('a', 'footer-sources');
  dom.body.appendChild(themeBtn);
  dom.body.appendChild(grid);
  dom.body.appendChild(summary);
  dom.body.appendChild(footerSources);

  fl.runFilesInContext([fl.SOURCES_FILE], sandbox);
  dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
  await flushAsync();

  // Verify bootstrap side effects
  assert.equal(pwaInitCount, 1, 'sources.js must call TransitPwa.init() once');
  assert.equal(fetchCount, 1, 'sources.js must fetch /api/lines once on initial load');
  assert.equal(footerCalls.length, 1, 'sources.js must call renderFooterSources(data.operators)');
  assert.equal(footerSources.textContent, 'Fonts de dades (7)', 'footer sources count must reflect 7 operators');

  // Verify theme toggle works via real shared/theme.js
  themeBtn.click();
  assert.equal(dom.documentElement.getAttribute('data-theme'), 'light');
  assert.equal(localStorage.getItem('arribo_theme'), 'light');

  // Summary pill
  assert.equal(summary.textContent, '7 operadors · 6 línies');

  // Polite announcement fired once
  assert.deepEqual(announcements, [
    { msg: "S'han carregat 7 operadors de transport i 6 línies.", priority: 'polite' }
  ]);

  // Split rendered cards for targeted assertions
  const html = grid.innerHTML;
  const cards = html.split('<article class="source-card">').slice(1);
  assert.equal(cards.length, 7, 'must render one <article class="source-card"> per operator');

  // Card 0: mataro (id === 'mataro' defaults to gps, XSS escaping, http & https linkify, plural lines, updatedAt)
  assert.ok(
    cards[0].includes('<h3 class="source-card-title">Mataró &lt;Bus&gt; &amp; &quot;Co&quot;</h3>'),
    'operator name must be HTML-escaped with real TransitUtils.esc'
  );
  assert.ok(
    cards[0].includes('<span class="source-card-tier">GPS en temps real</span>'),
    "op.id === 'mataro' without realtime must fall back to gps tier"
  );
  assert.ok(
    cards[0].includes('<a href="http://mataro.example/open" target="_blank" rel="noopener noreferrer">http://mataro.example/open</a>'),
    'linkify() must convert http:// URLs into safe external anchors'
  );
  assert.ok(
    cards[0].includes('(<a href="https://dades.example/feed?a=1&amp;b=2" target="_blank" rel="noopener noreferrer">https://dades.example/feed?a=1&amp;b=2</a>)'),
    'linkify() must convert https:// URLs inside parentheses without capturing ")" and keep & escaped'
  );
  assert.ok(
    cards[0].includes('&lt;script&gt;alert(1)&lt;/script&gt;') && !html.includes('<script>'),
    'XSS script tags in attribution must be escaped'
  );
  assert.ok(
    cards[0].includes('<span class="source-card-lines">2 línies</span>'),
    'lines without agencyId must count toward mataro with plural badge'
  );
  assert.ok(
    cards[0].includes('<span class="source-card-updated">Actualitzat 2026-10-01 &quot;&lt;b&gt;ok&lt;/b&gt;&quot;</span>'),
    'dataUpdatedAt must be rendered and HTML-escaped'
  );

  // Card 1: fgc (gtfsrt, singular line badge, no updatedAt)
  assert.ok(cards[1].includes('<span class="source-card-tier">GTFS-RT en temps real</span>'));
  assert.ok(cards[1].includes('<a href="https://dadesobertes.fgc.cat/gtfs" target="_blank" rel="noopener noreferrer">https://dadesobertes.fgc.cat/gtfs</a>'));
  assert.ok(cards[1].includes('<span class="source-card-lines">1 línia</span>'), 'singular count must use landing.linesOne');
  assert.ok(!cards[1].includes('source-card-updated'), 'absent dataUpdatedAt must omit .source-card-updated');

  // Card 2: moventis (predictions, whitespace attribution fallback to op.name, plural badge: 3)
  assert.ok(cards[2].includes('<span class="source-card-tier">Previsions en temps real</span>'));
  assert.ok(cards[2].includes('<p class="source-card-attribution">Moventis</p>'), 'blank attribution must fall back to op.name');
  assert.ok(cards[2].includes('<span class="source-card-lines">3 línies</span>'));

  // Card 3: estimated, 0 lines -> no line badge
  assert.ok(cards[3].includes('<span class="source-card-tier">Posició estimada</span>'));
  assert.ok(!cards[3].includes('source-card-lines'), 'zero lines must omit .source-card-lines');

  // Card 4: unofficial, 0 lines
  assert.ok(cards[4].includes('<span class="source-card-tier">Temps real (no oficial)</span>'));
  assert.ok(!cards[4].includes('source-card-lines'));

  // Card 5: default GTFS schedule, missing name falls back to escaped op.id
  assert.ok(cards[5].includes('<span class="source-card-tier">Horari GTFS</span>'));
  assert.ok(
    cards[5].includes('<h3 class="source-card-title">&lt;img src=x onerror=alert(1)&gt;</h3>') && !html.includes('<img '),
    'missing op.name must fall back to escaped op.id'
  );

  // Card 6: explicit gps
  assert.ok(cards[6].includes('<span class="source-card-tier">GPS en temps real</span>'));

  // Language switch: switch locale ca -> en and dispatch arribo:lang
  i18n.setLang('en');
  dom.doc.dispatchEvent({ type: 'arribo:lang' });
  await flushAsync();

  assert.equal(fetchCount, 1, 'arribo:lang must re-render cached catalog without re-fetching');
  assert.equal(announcements.length, 1, 'arribo:lang must not fire a duplicate polite announcement');
  assert.equal(summary.textContent, '7 operators · 6 lines', 'summary pill must update to English');
  assert.ok(grid.innerHTML.includes('<span class="source-card-tier">Live GPS</span>'));
  assert.ok(grid.innerHTML.includes('<span class="source-card-tier">Live GTFS-RT</span>'));
  assert.ok(grid.innerHTML.includes('<span class="source-card-tier">Live predictions</span>'));
  assert.ok(grid.innerHTML.includes('<span class="source-card-tier">Estimated position</span>'));
  assert.ok(grid.innerHTML.includes('<span class="source-card-tier">Live (unofficial)</span>'));
  assert.ok(grid.innerHTML.includes('<span class="source-card-tier">GTFS schedule</span>'));
  assert.ok(grid.innerHTML.includes('<span class="source-card-lines">1 line</span>'));
  assert.ok(grid.innerHTML.includes('<span class="source-card-lines">2 lines</span>'));
  assert.ok(grid.innerHTML.includes('<span class="source-card-lines">3 lines</span>'));
  assert.ok(grid.innerHTML.includes('Updated 2026-10-01 &quot;&lt;b&gt;ok&lt;/b&gt;&quot;'));
  assert.equal(footerSources.textContent, 'Data sources (7)', 'shared/theme.js arribo:lang listener must also re-render footer sources');

  ok('sources.js renders all 6 realtime tiers, mataro fallback, linkify(), XSS escaping, badges, dates, and arribo:lang re-renders');
}

async function testSourcesEmptyStateAndFallbacks() {
  // Empty operators state + arribo:lang re-render
  {
    let fetchCount = 0;
    const i18n = createI18nMock('ca');
    const { dom, sandbox, announcements } = createSharedSandbox({
      i18n,
      fetchImpl: async () => {
        fetchCount++;
        return { ok: true, json: async () => ({ operators: [], lines: [] }) };
      }
    });
    const grid = dom.makeEl('div', 'sources-operators-grid');
    const summary = dom.makeEl('span', 'sources-summary-pill');
    dom.body.appendChild(grid);
    dom.body.appendChild(summary);

    fl.runFilesInContext([fl.SOURCES_FILE], sandbox);
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushAsync();

    assert.equal(summary.textContent, '0 operadors · 0 línies');
    assert.equal(grid.innerHTML, '<div class="source-card"><p class="source-card-attribution">Cap operador actiu.</p></div>');
    assert.deepEqual(announcements, [{ msg: 'Cap operador actiu.', priority: 'polite' }]);

    i18n.setLang('en');
    dom.doc.dispatchEvent({ type: 'arribo:lang' });
    await flushAsync();
    assert.equal(fetchCount, 1, 'arribo:lang on empty catalog must not re-fetch');
    assert.equal(announcements.length, 1, 'arribo:lang on empty catalog must not re-announce');
    assert.equal(grid.innerHTML, '<div class="source-card"><p class="source-card-attribution">No active operators.</p></div>');
  }

  // HTTP 500 error with XSS payload in translated error message
  {
    const xssErr = 'Failed <img src=x onerror=alert(1)> & "quote"';
    const i18n = createI18nMock('en', { en: { 'sources.loadError': xssErr } });
    const { dom, sandbox, announcements } = createSharedSandbox({
      i18n,
      fetchImpl: async () => ({ ok: false, status: 500 })
    });
    const grid = dom.makeEl('div', 'sources-operators-grid');
    dom.body.appendChild(grid);

    fl.runFilesInContext([fl.SOURCES_FILE], sandbox);
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushAsync();

    assert.equal(
      grid.innerHTML,
      '<div class="source-card"><p class="source-card-attribution">Failed &lt;img src=x onerror=alert(1)&gt; &amp; &quot;quote&quot;</p></div>',
      'error message must be HTML-escaped with real TransitUtils.esc'
    );
    assert.deepEqual(announcements, [{ msg: xssErr, priority: 'polite' }]);
  }

  // Network rejection error fallback
  {
    const i18n = createI18nMock('en');
    const { dom, sandbox, announcements } = createSharedSandbox({
      i18n,
      fetchImpl: async () => { throw new Error('ECONNREFUSED'); }
    });
    const grid = dom.makeEl('div', 'sources-operators-grid');
    dom.body.appendChild(grid);

    fl.runFilesInContext([fl.SOURCES_FILE], sandbox);
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushAsync();

    assert.equal(grid.innerHTML, '<div class="source-card"><p class="source-card-attribution">Could not load data sources.</p></div>');
    assert.deepEqual(announcements, [{ msg: 'Could not load data sources.', priority: 'polite' }]);
  }

  // Null JSON payload treated as empty catalog error
  {
    const i18n = createI18nMock('ca');
    const { dom, sandbox, announcements } = createSharedSandbox({
      i18n,
      fetchImpl: async () => ({ ok: true, json: async () => null })
    });
    const grid = dom.makeEl('div', 'sources-operators-grid');
    dom.body.appendChild(grid);

    fl.runFilesInContext([fl.SOURCES_FILE], sandbox);
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushAsync();

    assert.equal(grid.innerHTML, '<div class="source-card"><p class="source-card-attribution">No s’han pogut carregar les fonts de dades.</p></div>');
    assert.deepEqual(announcements, [{ msg: 'No s’han pogut carregar les fonts de dades.', priority: 'polite' }]);
  }

  // Fallback strings when ArriboI18n is absent
  {
    const { dom, sandbox } = createSharedSandbox({
      i18n: undefined,
      fetchImpl: async () => ({
        ok: true,
        json: async () => ({
          operators: [{ id: 'mataro', name: 'Mataró Bus', dataUpdatedAt: '2026-10-01' }],
          lines: [{ id: '1' }]
        })
      })
    });
    const grid = dom.makeEl('div', 'sources-operators-grid');
    const summary = dom.makeEl('span', 'sources-summary-pill');
    dom.body.appendChild(grid);
    dom.body.appendChild(summary);

    fl.runFilesInContext([fl.SOURCES_FILE], sandbox);
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await flushAsync();

    assert.equal(summary.textContent, '1 operadors · 1 línies');
    assert.ok(grid.innerHTML.includes('GPS en temps real'));
    assert.ok(grid.innerHTML.includes('Actualitzat 01/10/2026'));
  }

  ok('sources.js handles empty catalogs, HTTP/network/null errors with XSS escaping, and missing ArriboI18n fallbacks');
}

async function testSourcesCanonicalCatalogRealtimeTokenParity() {
  // Verify every canonical catalogRealtime token emitted by Go is handled by sources.js.
  const canonicalCatalog = {
    operators: [
      { id: 'mataro', name: 'Mataró Bus', realtime: 'gps', attribution: 'Mataró' },
      { id: 'renfe_rodalies', name: 'Rodalies', realtime: 'positions', attribution: 'Renfe' },
      { id: 'fgc', name: 'FGC', realtime: 'positions', attribution: 'FGC' },
      { id: 'moventis', name: 'Moventis', realtime: 'estimated', attribution: 'Moventis' },
      { id: 'tmb', name: 'TMB Metro i Bus', realtime: 'predicted', attribution: 'TMB' },
      { id: 'tram_tbx', name: 'TRAM Trambaix', realtime: 'predicted', attribution: 'TRAM' },
      { id: 'amb', name: 'AMB Bus', realtime: 'predicted', attribution: 'AMB' },
      { id: 'emt_tarragona', name: 'EMT Tarragona', realtime: 'timetable', attribution: 'EMT' }
    ],
    lines: [
      { id: '1', agencyId: 'mataro' },
      { id: 'R1', agencyId: 'renfe_rodalies' },
      { id: 'S1', agencyId: 'fgc' },
      { id: 'C-10', agencyId: 'moventis' },
      { id: 'L1', agencyId: 'tmb' },
      { id: 'T1', agencyId: 'tram_tbx' },
      { id: 'M1', agencyId: 'amb' },
      { id: 'L8', agencyId: 'emt_tarragona' }
    ]
  };

  const i18n = createI18nMock('ca');
  const { dom, sandbox } = createSharedSandbox({
    i18n,
    fetchImpl: async () => ({ ok: true, json: async () => canonicalCatalog })
  });
  const grid = dom.makeEl('div', 'sources-operators-grid');
  const summary = dom.makeEl('span', 'sources-summary-pill');
  dom.body.appendChild(grid);
  dom.body.appendChild(summary);

  fl.runFilesInContext([fl.SOURCES_FILE], sandbox);
  dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
  await flushAsync();

  const cards = grid.innerHTML.split('<article class="source-card">').slice(1);
  assert.equal(cards.length, canonicalCatalog.operators.length);

  const expectedByTokenCa = {
    gps: 'GPS en temps real',
    positions: 'GTFS-RT en temps real',
    estimated: 'Posició estimada',
    predicted: 'Previsions en temps real',
    timetable: 'Horari GTFS'
  };
  canonicalCatalog.operators.forEach((op, idx) => {
    const wantLabel = expectedByTokenCa[op.realtime];
    assert.ok(
      cards[idx].includes(`<span class="source-card-tier">${wantLabel}</span>`),
      `operator ${op.id} (realtime=${op.realtime}) must render "${wantLabel}", got: ${cards[idx]}`
    );
    if (op.realtime !== 'timetable') {
      assert.ok(
        !cards[idx].includes('<span class="source-card-tier">Horari GTFS</span>'),
        `live operator ${op.id} (realtime=${op.realtime}) must never fall back to Horari GTFS`
      );
    }
  });

  // Verify English localization too
  i18n.setLang('en');
  dom.doc.dispatchEvent({ type: 'arribo:lang' });
  await flushAsync();
  const enCards = grid.innerHTML.split('<article class="source-card">').slice(1);
  assert.ok(enCards[1].includes('<span class="source-card-tier">Live GTFS-RT</span>'));
  assert.ok(enCards[4].includes('<span class="source-card-tier">Live predictions</span>'));
  assert.ok(enCards[7].includes('<span class="source-card-tier">GTFS schedule</span>'));

  ok('sources.js handles every canonical catalogRealtime token emitted by Go');
}

async function testSourcesDatesTiersOpenableAndLocaleCounts() {
  const openableLines = Array.from({ length: 10500 }, (_, i) => ({
    id: `L_${i}`,
    agencyId: i === 0 ? 'mataro' : (i < 4 ? 'fgc' : 'moventis')
  }));
  const nonOpenableLines = [
    { id: 'HIDDEN_MATARO', agencyId: 'mataro', openable: false },
    { id: 'HIDDEN_STATIC_1', agencyId: 'static_only', openable: false },
    { id: 'HIDDEN_STATIC_2', agencyId: 'static_only', openable: false }
  ];

  const catalog = {
    operators: [
      { id: 'mataro', name: 'Mataró Bus', dataUpdatedAt: '2026-04-09' },
      { id: 'fgc', name: 'FGC', realtime: 'gtfsrt', dataUpdatedAt: '2026-12-31' },
      { id: 'rodalies', name: 'Rodalies', realtime: 'positions', dataUpdatedAt: '2026-01-05' },
      { id: 'tmb', name: 'TMB', realtime: 'predicted', dataUpdatedAt: 'Q1 2026' },
      { id: 'amb', name: 'AMB', realtime: 'predictions' },
      { id: 'sagales', name: 'Sagalés', realtime: 'unofficial' },
      { id: 'moventis', name: 'Moventis', realtime: 'estimated' },
      { id: 'static_only', name: 'Static Op', realtime: 'timetable' },
      { id: 'unknown_rt', name: 'Unknown RT' }
    ],
    lines: [...openableLines, ...nonOpenableLines]
  };

  const i18n = createI18nMock('ca', {
    es: {
      'sources.summary': '{ops} operadores · {lines} líneas',
      'sources.updated': 'Actualizado {date}',
      'landing.linesOne': '{n} línea',
      'landing.linesMany': '{n} líneas'
    }
  });
  const { dom, sandbox, announcements } = createSharedSandbox({
    i18n,
    fetchImpl: async () => ({ ok: true, json: async () => catalog })
  });
  const grid = dom.makeEl('div', 'sources-operators-grid');
  const summary = dom.makeEl('span', 'sources-summary-pill');
  dom.body.appendChild(grid);
  dom.body.appendChild(summary);

  fl.runFilesInContext([fl.SOURCES_FILE], sandbox);
  dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
  await flushAsync();

  // Catalan: DD/MM/YYYY ISO dates, non-ISO passthrough, all 4 data-tier classes, openable:false exclusion, locale summary
  const caCards = grid.innerHTML.split('<article class="source-card">').slice(1);
  assert.equal(caCards.length, catalog.operators.length);

  // All 4 data-tier values
  const expectedTiers = [
    'is-gps',       // mataro default
    'is-gps',       // gtfsrt
    'is-gps',       // positions
    'is-live',      // predicted
    'is-live',      // predictions
    'is-live',      // unofficial
    'is-estimated', // estimated
    'is-static',    // timetable
    'is-static'     // unknown/empty
  ];
  expectedTiers.forEach((tier, idx) => {
    assert.ok(
      caCards[idx].includes(`<div class="source-card-meta" data-tier="${tier}">`),
      `operator ${catalog.operators[idx].id} must have data-tier="${tier}"`
    );
  });

  // ISO dates in Catalan (DD/MM/YYYY) and non-ISO passthrough
  assert.ok(caCards[0].includes('Actualitzat 09/04/2026'), 'Catalan ISO date must format as DD/MM/YYYY');
  assert.ok(caCards[1].includes('Actualitzat 31/12/2026'));
  assert.ok(caCards[2].includes('Actualitzat 05/01/2026'));
  assert.ok(caCards[3].includes('Actualitzat Q1 2026'), 'non-ISO dataUpdatedAt must pass through unchanged');

  // openable: false lines excluded from operator counts and summary pill
  assert.ok(caCards[0].includes('<span class="source-card-lines">1 línia</span>'), 'mataro must exclude openable:false line and count 1');
  assert.ok(caCards[1].includes('<span class="source-card-lines">3 línies</span>'), 'fgc must count 3 openable lines');
  assert.ok(!caCards[7].includes('source-card-lines'), 'operator with only openable:false lines must omit .source-card-lines');
  const expectedCaFmt = (10500).toLocaleString('ca-ES');
  assert.equal(summary.textContent, `9 operadors · ${expectedCaFmt} línies`);
  assert.deepEqual(announcements, [
    { msg: "S'han carregat 9 operadors de transport i 10500 línies.", priority: 'polite' }
  ]);

  // Spanish: DD/MM/YYYY ISO dates and es-ES multi-digit formatting
  i18n.setLang('es');
  dom.doc.dispatchEvent({ type: 'arribo:lang' });
  await flushAsync();
  const esCards = grid.innerHTML.split('<article class="source-card">').slice(1);
  assert.ok(esCards[0].includes('Actualizado 09/04/2026'), 'Spanish ISO date must format as DD/MM/YYYY');
  assert.ok(esCards[3].includes('Actualizado Q1 2026'), 'non-ISO date must pass through in Spanish');
  const expectedEsFmt = (10500).toLocaleString('es-ES');
  assert.equal(summary.textContent, `9 operadores · ${expectedEsFmt} líneas`);

  // English: MM/DD/YYYY ISO dates and en-GB multi-digit formatting
  i18n.setLang('en');
  dom.doc.dispatchEvent({ type: 'arribo:lang' });
  await flushAsync();
  const enCards = grid.innerHTML.split('<article class="source-card">').slice(1);
  assert.ok(enCards[0].includes('Updated 04/09/2026'), 'English ISO date must format as MM/DD/YYYY');
  assert.ok(enCards[1].includes('Updated 12/31/2026'));
  assert.ok(enCards[2].includes('Updated 01/05/2026'));
  assert.ok(enCards[3].includes('Updated Q1 2026'), 'non-ISO date must pass through in English');
  const expectedEnFmt = (10500).toLocaleString('en-GB');
  assert.equal(summary.textContent, `9 operators · ${expectedEnFmt} lines`);
  assert.notEqual(expectedEnFmt, expectedCaFmt, 'en-GB and ca-ES must produce distinct thousands formatting for 5-digit counts');

  ok('sources.js formats ISO dates by locale, emits all 4 data-tier classes, filters openable:false lines, and formats multi-digit summary counts');
}

async function main() {
  const unhandled = [];
  const onUnhandled = (err) => unhandled.push(err);
  process.on('unhandledRejection', onUnhandled);

  console.log('🧪 Running about.js and sources.js VM behavioral tests...');
  try {
    await testAboutHappyPath();
    await testAboutErrorAndMissingOperators();
    await testSourcesCatalogEscapingTiersAndLangRerender();
    await testSourcesEmptyStateAndFallbacks();
    await testSourcesCanonicalCatalogRealtimeTokenParity();
    await testSourcesDatesTiersOpenableAndLocaleCounts();
    await flushAsync();
    assert.deepEqual(unhandled, [], `Unexpected unhandled promise rejections: ${unhandled.map(String).join('; ')}`);
  } finally {
    process.off('unhandledRejection', onUnhandled);
  }

  console.log('🎉 ALL ABOUT & SOURCES VM TESTS PASSED!');
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
