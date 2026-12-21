'use strict';

/**
 * test/boot_prefs_test.js
 *
 * Verifies CSP-safe synchronous <head> bootstrap (public/js/shared/boot-prefs.js),
 * unified <meta name="theme-color"> across all 5 HTML shells, runtime theme-color
 * sync in theme.js and app-core.js, non-Catalan preload links, and bounded 200 ms
 * fail-open i18n paint gate cleared by ArriboI18n.ready or timeout.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const esbuild = require('esbuild');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function createMeta(content, media) {
  const attrs = new Map([['name', 'theme-color'], ['content', content]]);
  if (media) attrs.set('media', media);
  let removed = false;
  return {
    get content() { return attrs.get('content') || ''; },
    set content(v) { attrs.set('content', String(v)); },
    get removed() { return removed; },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    removeAttribute(k) { attrs.delete(k); },
    remove() { removed = true; }
  };
}

function createBootHarness(opts = {}) {
  const storage = new Map(Object.entries(opts.storage || {}));
  const metas = opts.metas || [
    createMeta('#111315', '(prefers-color-scheme: dark)'),
    createMeta('#f3f4f6', '(prefers-color-scheme: light)')
  ];
  const headAppended = [];
  const timers = [];

  const rootAttrs = new Map();
  if (opts.namespaces !== undefined) {
    rootAttrs.set('data-i18n-namespaces', opts.namespaces);
  }
  const dataset = new Proxy({}, {
    get(_target, prop) {
      if (typeof prop !== 'string') return undefined;
      const attr = 'data-' + prop.replace(/[A-Z]/g, c => `-${c.toLowerCase()}`);
      return rootAttrs.has(attr) ? rootAttrs.get(attr) : undefined;
    },
    set(_target, prop, value) {
      const attr = 'data-' + prop.replace(/[A-Z]/g, c => `-${c.toLowerCase()}`);
      rootAttrs.set(attr, String(value));
      return true;
    },
    deleteProperty(_target, prop) {
      const attr = 'data-' + prop.replace(/[A-Z]/g, c => `-${c.toLowerCase()}`);
      rootAttrs.delete(attr);
      return true;
    }
  });

  const documentElement = {
    lang: 'ca',
    dataset,
    getAttribute(k) { return rootAttrs.has(k) ? rootAttrs.get(k) : null; },
    setAttribute(k, v) { rootAttrs.set(k, String(v)); },
    removeAttribute(k) { rootAttrs.delete(k); }
  };

  const doc = {
    readyState: 'loading',
    documentElement,
    currentScript: {
      src: opts.scriptSrc ?? 'https://arribo.cat/js/shared/boot-prefs.js?v=9.4.259',
      getAttribute: k => (k === 'src' ? (opts.scriptSrc ?? '/js/shared/boot-prefs.js?v=9.4.259') : null)
    },
    head: {
      append(...nodes) { headAppended.push(...nodes); },
      appendChild(node) { headAppended.push(node); return node; }
    },
    createElement(tag) {
      return { tagName: tag.toUpperCase(), rel: '', as: '', href: '', src: '', async: false };
    },
    querySelectorAll(sel) {
      if (sel === 'meta[name=theme-color]' || sel === 'meta[name="theme-color"]') {
        return metas.filter(m => !m.removed);
      }
      return [];
    },
    querySelector(sel) {
      const all = this.querySelectorAll(sel);
      return all.length ? all[0] : null;
    },
    addEventListener() {},
    dispatchEvent() {}
  };

  const sandbox = {
    document: doc,
    localStorage: opts.throwStorage
      ? { getItem() { throw new Error('storage denied'); }, setItem() { throw new Error('storage denied'); } }
      : {
          getItem(k) { return storage.has(k) ? storage.get(k) : null; },
          setItem(k, v) { storage.set(k, String(v)); }
        },
    navigator: {
      languages: opts.languages ?? ['ca-ES'],
      language: opts.language ?? 'ca-ES'
    },
    matchMedia: q => ({
      matches: Boolean(opts.prefersLight && q.includes('light')),
      addEventListener() {}
    }),
    setTimeout(fn, delay) {
      const entry = { fn, delay, cleared: false };
      timers.push(entry);
      return entry;
    },
    clearTimeout(entry) {
      if (entry) entry.cleared = true;
    },
    CustomEvent: class CustomEvent { constructor(type, init) { this.type = type; this.detail = init?.detail; } },
    Promise,
    Set,
    Array,
    Object,
    String,
    RegExp,
    Boolean,
    console
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(fl.read(fl.BOOT_PREFS_FILE), sandbox, { filename: fl.BOOT_PREFS_FILE });

  return { sandbox, doc, documentElement, rootAttrs, metas, headAppended, timers, storage };
}

async function run() {
  console.log('🧪 Testing synchronous head bootstrap, theme-color sync, and locale preload...');

  // 1. All 5 HTML shells: sync boot-prefs.js in <head> before stylesheets, no hardcoded data-theme="dark", unified theme-color
  const swSrc = fl.read('public/sw.js');
  const swVer = swSrc.match(/const VERSION = '([^']+)';/)?.[1];
  assert.ok(swVer, 'public/sw.js must define VERSION');

  for (const page of fl.HTML_PAGE_FILES) {
    const html = fl.read(page);
    const htmlTag = html.match(/<html\b[^>]*>/)?.[0] || '';
    assert.ok(!/data-theme=/.test(htmlTag), `${page} must not hardcode data-theme on <html>`);

    const headMatch = html.match(/<head>([\s\S]*?)<\/head>/i);
    assert.ok(headMatch, `${page} must have a <head>`);
    const head = headMatch[1];

    const bootTag = `<script src="/js/shared/boot-prefs.js?v=${swVer}"></script>`;
    const bootIdx = head.indexOf(bootTag);
    assert.ok(bootIdx >= 0, `${page} <head> must synchronously load ${bootTag}`);
    assert.ok(!head.includes(`defer src="/js/shared/boot-prefs.js`), `${page} must not defer boot-prefs.js`);

    const firstStylesheetIdx = head.search(/<link\b[^>]*rel=["']stylesheet["'][^>]*>/i);
    assert.ok(firstStylesheetIdx > bootIdx, `${page} must load boot-prefs.js before all stylesheet links`);

    assert.ok(
      head.includes('<meta name="theme-color" content="#111315" media="(prefers-color-scheme: dark)">'),
      `${page} must declare dark theme-color #111315`
    );
    assert.ok(
      head.includes('<meta name="theme-color" content="#f3f4f6" media="(prefers-color-scheme: light)">'),
      `${page} must declare light theme-color #f3f4f6`
    );
    assert.ok(!head.includes('content="#10b981"'), `${page} must not hardcode #10b981 theme-color`);
  }
  ok('all 5 HTML shells load synchronous boot-prefs.js before stylesheets with unified theme-color and neutral <html>');

  // 2. Minified size < 1 KB and tokens.css paint-gate rule present
  const bootSrc = fl.read(fl.BOOT_PREFS_FILE);
  const { code: minifiedBoot } = esbuild.transformSync(bootSrc, { loader: 'js', minify: true, charset: 'utf8' });
  assert.ok(Buffer.byteLength(minifiedBoot) < 1024, `boot-prefs.js must be under 1 KB minified (got ${Buffer.byteLength(minifiedBoot)} bytes)`);
  const tokensCss = fl.read('public/css/core/tokens.css');
  assert.match(tokensCss, /html\[data-i18n-pending="1"\]\s+\[data-i18n\]\s*\{[^}]*visibility:\s*hidden/, 'tokens.css must hide [data-i18n] while data-i18n-pending="1"');
  ok(`boot-prefs.js minifies to ${Buffer.byteLength(minifiedBoot)} bytes (< 1024) and tokens.css defines paint gate`);

  // 3. Theme resolution priority, prefers-color-scheme fallback, storage error resilience, and theme-color sync
  {
    const hLight = createBootHarness({ storage: { arribo_theme: 'light' }, namespaces: 'common main' });
    assert.equal(hLight.documentElement.dataset.theme, 'light');
    assert.equal(hLight.rootAttrs.get('data-theme'), 'light');
    assert.equal(hLight.metas.filter(m => !m.removed).length, 1, 'should consolidate to single active theme-color meta');
    assert.equal(hLight.metas[0].content, '#f3f4f6');
    assert.equal(hLight.metas[0].getAttribute('media'), null);

    const hLegacy1 = createBootHarness({ storage: { bad_amb_theme: 'light' } });
    assert.equal(hLegacy1.documentElement.dataset.theme, 'light');
    assert.equal(hLegacy1.metas[0].content, '#f3f4f6');

    const hLegacy2 = createBootHarness({ storage: { 'transit-theme': 'light' } });
    assert.equal(hLegacy2.documentElement.dataset.theme, 'light');

    const hOsLight = createBootHarness({ prefersLight: true });
    assert.equal(hOsLight.documentElement.dataset.theme, 'light');
    assert.equal(hOsLight.metas[0].content, '#f3f4f6');

    const hDefaultDark = createBootHarness({ prefersLight: false });
    assert.equal(hDefaultDark.documentElement.dataset.theme, 'dark');
    assert.equal(hDefaultDark.metas[0].content, '#111315');

    const hStorageErr = createBootHarness({ throwStorage: true, prefersLight: true });
    assert.equal(hStorageErr.documentElement.dataset.theme, 'light');
    assert.equal(hStorageErr.documentElement.lang, 'ca');
  }
  ok('boot-prefs.js resolves theme keys, OS fallback, storage errors, and theme-color before DOMContentLoaded');

  // 4. Locale resolution, preload links, and 200 ms fail-open paint gate
  {
    const hCa = createBootHarness({ storage: { arribo_lang: 'ca' }, namespaces: 'common main' });
    assert.equal(hCa.documentElement.lang, 'ca');
    assert.equal(hCa.rootAttrs.get('data-i18n-pending'), undefined, 'Catalan must not set data-i18n-pending');
    assert.equal(hCa.headAppended.length, 0, 'Catalan must not append preload links');
    assert.equal(hCa.timers.length, 0, 'Catalan must not schedule fail-open timer');

    const hEs = createBootHarness({
      storage: { arribo_lang: 'es' },
      namespaces: 'common plan invalid_ns common',
      scriptSrc: 'https://arribo.cat/js/shared/boot-prefs.js?v=9.4.259'
    });
    assert.equal(hEs.documentElement.lang, 'es');
    assert.equal(hEs.rootAttrs.get('data-i18n-pending'), '1');
    assert.deepEqual(
      hEs.headAppended.map(l => ({ rel: l.rel, as: l.as, href: l.href })),
      [
        { rel: 'preload', as: 'script', href: '/js/i18n/common/es.js?v=9.4.259' },
        { rel: 'preload', as: 'script', href: '/js/i18n/plan/es.js?v=9.4.259' }
      ]
    );
    assert.equal(hEs.timers.length, 1);
    assert.equal(hEs.timers[0].delay, 200);
    // Simulate 200 ms fail-open timeout when slow network stalls
    hEs.timers[0].fn();
    assert.equal(hEs.rootAttrs.get('data-i18n-pending'), undefined, '200 ms fail-open timer must clear data-i18n-pending');

    const hEnNav = createBootHarness({
      languages: ['fr-FR', 'en-GB'],
      namespaces: 'common dades',
      scriptSrc: 'https://arribo.cat/js/shared/boot-prefs.js?v=9.4.259'
    });
    assert.equal(hEnNav.documentElement.lang, 'en');
    assert.equal(hEnNav.rootAttrs.get('data-i18n-pending'), '1');
    assert.deepEqual(
      hEnNav.headAppended.map(l => l.href),
      ['/js/i18n/common/en.js?v=9.4.259', '/js/i18n/dades/en.js?v=9.4.259']
    );
  }
  ok('boot-prefs.js resolves locale, emits versioned preload links for es/en only, and fails open at 200 ms');

  // 5. ArriboI18n.ready clears data-i18n-pending on apply and on load failure
  {
    const h = createBootHarness({ storage: { arribo_lang: 'es' }, namespaces: 'common main' });
    assert.equal(h.rootAttrs.get('data-i18n-pending'), '1');

    // Run real public/js/i18n/i18n.js in the same sandbox
    h.doc.currentScript = { getAttribute: () => '/js/i18n/i18n.js?v=9.4.259', src: 'https://arribo.cat/js/i18n/i18n.js?v=9.4.259' };
    const injected = [];
    h.doc.head.appendChild = node => { injected.push(node); return node; };
    vm.runInContext(fl.read(fl.I18N_ENGINE_FILE), h.sandbox, { filename: fl.I18N_ENGINE_FILE });

    assert.equal(injected.length, 2, 'public/js/i18n/i18n.js must request both common and main es scripts');
    assert.equal(h.rootAttrs.get('data-i18n-pending'), '1', 'data-i18n-pending stays set until locale scripts load');

    for (const script of injected) {
      h.sandbox.ArriboI18n._register('es', { 'common.skipToContent': 'Saltar al contenido' });
      script.onload();
    }
    await h.sandbox.ArriboI18n.ready;
    assert.equal(h.rootAttrs.get('data-i18n-pending'), undefined, 'ArriboI18n.ready must clear data-i18n-pending after apply()');

    // Also verify failed locale fetch clears data-i18n-pending immediately
    const hFail = createBootHarness({ storage: { arribo_lang: 'en' }, namespaces: 'common' });
    hFail.doc.currentScript = { getAttribute: () => '/js/i18n/i18n.js?v=9.4.259', src: 'https://arribo.cat/js/i18n/i18n.js?v=9.4.259' };
    const failInjected = [];
    hFail.doc.head.appendChild = node => { failInjected.push(node); return node; };
    vm.runInContext(fl.read(fl.I18N_ENGINE_FILE), hFail.sandbox, { filename: fl.I18N_ENGINE_FILE });
    failInjected.forEach(s => s.onerror());
    await hFail.sandbox.ArriboI18n.ready;
    assert.equal(hFail.rootAttrs.get('data-i18n-pending'), undefined, 'failed locale fetch must clear data-i18n-pending immediately');
  }
  ok('ArriboI18n.ready clears data-i18n-pending on successful apply() and on fetch error');

  // 6. Runtime theme toggles in theme.js (setStoredTheme) and app-core.js (setTheme) sync meta[name="theme-color"]
  {
    const metas = [
      createMeta('#111315', '(prefers-color-scheme: dark)'),
      createMeta('#f3f4f6', '(prefers-color-scheme: light)')
    ];
    const attrs = new Map();
    const store = new Map();
    const ctx = {
      document: {
        documentElement: {
          setAttribute(k, v) { attrs.set(k, v); },
          getAttribute(k) { return attrs.get(k) || null; },
          removeAttribute(k) { attrs.delete(k); }
        },
        querySelectorAll(sel) { return sel === 'meta[name="theme-color"]' ? metas.filter(m => !m.removed) : []; },
        querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
        getElementById() { return null; },
        addEventListener() {}
      },
      localStorage: {
        getItem: k => store.get(k) || null,
        setItem: (k, v) => store.set(k, String(v)),
        removeItem: k => store.delete(k)
      },
      matchMedia: () => ({ matches: false, addEventListener() {} }),
      addEventListener() {},
      console
    };
    ctx.window = ctx;
    ctx.globalThis = ctx;
    fl.loadSharedUtils(ctx);

    ctx.TransitUtils.setStoredTheme('light');
    assert.equal(attrs.get('data-theme'), 'light');
    assert.equal(metas[0].content, '#f3f4f6');
    assert.equal(metas[0].getAttribute('media'), null);
    assert.equal(metas[1].removed, true);

    ctx.TransitUtils.setStoredTheme('dark');
    assert.equal(attrs.get('data-theme'), 'dark');
    assert.equal(metas[0].content, '#111315');

    // Also test app-core.js setTheme(theme, false) (OS theme change without save)
    vm.runInContext(fl.read('public/js/screens/main/app-core.js'), ctx, { filename: 'public/js/screens/main/app-core.js' });
    const appStub = { currentTheme: 'dark', updateThemeButton() {}, _syncThemeMeta: ctx.TransitApp.prototype._syncThemeMeta };
    ctx.TransitApp.prototype.setTheme.call(appStub, 'light', false);
    assert.equal(attrs.get('data-theme'), 'light');
    assert.equal(metas[0].content, '#f3f4f6');
    ctx.TransitApp.prototype.setTheme.call(appStub, 'dark', true);
    assert.equal(metas[0].content, '#111315');
  }
  ok('theme.js setStoredTheme and app-core.js setTheme sync <meta name="theme-color"> immediately');

  console.log('🎉 ALL BOOT-PREFS, THEME-COLOR & LOCALE PRELOAD TESTS PASSED!');
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
