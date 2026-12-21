'use strict';

/**
 * test/minify_public_test.js
 *
 * The Docker image serves esbuild-minified copies of public/js and public/css
 * (scripts/minify_public.js). On a temporary copy of public/, verifies that:
 *  - Each HTML page's local scripts are bundled into js/bundles/<page>.bundle.js,
 *    shrink, parse cleanly, and retain all top-level names.
 *  - Each HTML page is rewritten to reference only 1 local JS bundle while
 *    preserving external scripts (such as Leaflet).
 *  - On-demand locale files (js/i18n/es.js, js/i18n/en.js) stay minified and
 *    reachable while superseded individual JS files and empty dirs are removed.
 *  - Top-level CSS entrypoints bundle/minify and CSS subdirectories are removed.
 *  - Generated sw.js lists the emitted production bundles (all existing on disk),
 *    isolates secondary bundle fetch failures on install, keeps atomic core shell
 *    install, and preserves WARM_LOCALE for es/en.
 *  - manifest.webmanifest stays byte-identical and source public/ is refused.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const vm = require('node:vm');
const { minifyPublicDir } = require('../scripts/minify_public');
const { bundleCss } = require('../scripts/lib/css_bundle');

const SOURCE = path.join(__dirname, '..', 'public');
const PAGES = ['dades', 'fonts', 'index', 'plan', 'sobre'];
const SHARED_CHUNKS = ['common', 'feature-map'];
const FEATURE_MAP_PAGES = new Set(['index', 'plan']);
const MAX_TOTAL_BUNDLE_BYTES = 910 * 1024;
const PRESERVED_LOCALES = [
  'js/i18n/common/en.js',
  'js/i18n/common/es.js',
  'js/i18n/dades/en.js',
  'js/i18n/dades/es.js',
  'js/i18n/main/en.js',
  'js/i18n/main/es.js',
  'js/i18n/plan/en.js',
  'js/i18n/plan/es.js',
  'js/i18n/static/en.js',
  'js/i18n/static/es.js'
];
const TOP_LEVEL = /^(?:async\s+)?(?:class|function\*?|const|let|var)\s+([A-Za-z_$][\w$]*)/gm;

function byName(a, b) {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

function listJsFiles(root) {
  const out = [];
  function walk(dir, prefix) {
    for (const entry of fs.readdirSync(path.join(root, dir), { withFileTypes: true }).sort(byName)) {
      const rel = path.posix.join(prefix, entry.name);
      if (entry.isDirectory()) walk(path.join(dir, entry.name), rel);
      else if (entry.isFile() && entry.name.endsWith('.js')) out.push(rel);
    }
  }
  walk('js', 'js');
  return out;
}

function listCssFiles(root) {
  return fs.readdirSync(path.join(root, 'css'), { withFileTypes: true })
    .sort(byName)
    .filter((entry) => entry.isFile() && entry.name.endsWith('.css'))
    .map((entry) => path.posix.join('css', entry.name));
}

function parseScriptTags(html) {
  return [...html.matchAll(/<script\b[^>]*\bsrc="([^"]+)"[^>]*><\/script>/g)].map((m) => m[1]);
}

function hasWord(code, name) {
  const escaped = name.replace(/\$/g, '\\$');
  return new RegExp(`(?<![\\w$])${escaped}(?![\\w$])`).test(code);
}

function createSwHarness(swSrc, { initialCaches = {}, failUrl = null } = {}) {
  const cacheStore = new Map();
  for (const [name, entries] of Object.entries(initialCaches)) {
    cacheStore.set(name, new Map(Object.entries(entries)));
  }
  let online = true;
  const listeners = {};
  const origin = 'https://arribo.example';

  const keyOf = (req) => {
    const raw = typeof req === 'string' ? req : req.url;
    const u = new URL(raw, origin);
    return u.pathname + u.search;
  };

  const fetchMock = async (req) => {
    const k = keyOf(req);
    if (!online) throw new Error(`offline:${k}`);
    if (failUrl && k === failUrl) throw new Error(`network-fail:${k}`);
    return new Response(`net:${k}`, { status: 200, headers: { 'Content-Type': 'text/plain' } });
  };

  const sandbox = {
    URL,
    Response,
    Headers,
    location: { origin },
    caches: {
      async open(name) {
        if (!cacheStore.has(name)) cacheStore.set(name, new Map());
        const map = cacheStore.get(name);
        return {
          async add(url) {
            const res = await fetchMock(url);
            if (!res.ok) throw new Error(`http-${res.status}:${url}`);
            map.set(keyOf(url), res);
          },
          async addAll(urls) {
            const staged = [];
            for (const url of urls) {
              const res = await fetchMock(url);
              if (!res.ok) throw new Error(`http-${res.status}:${url}`);
              staged.push([keyOf(url), res]);
            }
            for (const [k, res] of staged) map.set(k, res);
          },
          async put(req, res) { map.set(keyOf(req), res); },
          async match(req) { return map.get(keyOf(req)) || undefined; },
          async delete(req) { map.delete(keyOf(req)); },
          async keys() { return [...map.keys()].map((k) => ({ url: `${origin}${k}` })); }
        };
      },
      async keys() { return [...cacheStore.keys()]; },
      async delete(name) { cacheStore.delete(name); }
    },
    fetch: fetchMock,
    addEventListener(type, fn) { listeners[type] = fn; },
    skipWaiting() {},
    clients: { claim: async () => {} }
  };
  sandbox.self = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(swSrc, sandbox, { filename: 'dist/public/sw.js' });

  return {
    cacheStore,
    setOnline(val) { online = val; },
    async install() {
      let waitPromise;
      listeners.install({ waitUntil(p) { waitPromise = p; } });
      await waitPromise;
    },
    async activate() {
      let waitPromise;
      listeners.activate({ waitUntil(p) { waitPromise = p; } });
      await waitPromise;
    },
    async message(data) {
      let waitPromise;
      listeners.message({ data, waitUntil(p) { waitPromise = p; } });
      if (waitPromise) await waitPromise;
    },
    async swFetch(pathAndQuery, mode = 'cors') {
      let responsePromise = null;
      const waitPromises = [];
      listeners.fetch({
        request: { method: 'GET', url: `${origin}${pathAndQuery}`, mode },
        respondWith(p) { responsePromise = p; },
        waitUntil(p) { waitPromises.push(Promise.resolve(p)); }
      });
      const response = responsePromise ? await responsePromise : null;
      if (waitPromises.length) await Promise.all(waitPromises);
      return response;
    }
  };
}

async function run() {
  const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-minify-'));
  try {
    const copy = path.join(scratch, 'public');
    fs.cpSync(SOURCE, copy, { recursive: true });

    const cssFiles = listCssFiles(SOURCE);
    const result = minifyPublicDir(copy);
    const expectedBundleCount = SHARED_CHUNKS.length + PAGES.length;
    assert.equal(result.bundles, expectedBundleCount, 'must emit 2 shared chunks + 5 per-page JS bundles');
    assert.equal(
      result.files,
      expectedBundleCount + PRESERVED_LOCALES.length + cssFiles.length,
      'must count 7 bundles + 10 preserved split locales + 4 css files'
    );
    assert.ok(result.bytesAfter < result.bytesBefore, 'minified total must be smaller');

    // Compute expected shared scripts from source HTML pages
    const pageSourceLocal = {};
    for (const page of PAGES) {
      const sourceHtml = fs.readFileSync(path.join(SOURCE, `${page}.html`), 'utf8');
      pageSourceLocal[page] = parseScriptTags(sourceHtml)
        .filter((s) => s.startsWith('/js/'))
        .map((s) => s.split('?')[0]);
    }
    const commonScripts = pageSourceLocal.index.filter((u) => PAGES.every((p) => pageSourceLocal[p].includes(u)));
    const featureMapScripts = pageSourceLocal.index.filter(
      (u) => !commonScripts.includes(u) && pageSourceLocal.plan.includes(u)
    );
    assert.equal(commonScripts.length, 11, 'all 5 pages must share 11 common scripts');
    assert.equal(featureMapScripts.length, 8, 'index and plan must share 8 feature-map scripts');

    // 1. Verify emitted shared chunks exist, shrink, parse cleanly, and total bundle size < 900 KB
    const bundleCodeByName = {};
    let totalBundleBytes = 0;
    for (const name of [...SHARED_CHUNKS, ...PAGES]) {
      const bundleRel = `js/bundles/${name}.bundle.js`;
      const bundlePath = path.join(copy, ...bundleRel.split('/'));
      assert.ok(fs.existsSync(bundlePath), `missing emitted bundle ${bundleRel}`);
      const code = fs.readFileSync(bundlePath, 'utf8');
      new vm.Script(code, { filename: bundleRel });
      bundleCodeByName[name] = code;
      totalBundleBytes += Buffer.byteLength(code);
    }
    assert.ok(
      totalBundleBytes < MAX_TOTAL_BUNDLE_BYTES,
      `total emitted JS bundles must be under 910 KB (got ${totalBundleBytes} bytes)`
    );

    const commonRaw = commonScripts
      .map((u) => fs.readFileSync(path.join(SOURCE, u.replace(/^\/+/, '')), 'utf8'))
      .join('\n;\n');
    const featureMapRaw = featureMapScripts
      .map((u) => fs.readFileSync(path.join(SOURCE, u.replace(/^\/+/, '')), 'utf8'))
      .join('\n;\n');
    assert.ok(bundleCodeByName.common.length < commonRaw.length, 'common.bundle.js must shrink');
    assert.ok(bundleCodeByName['feature-map'].length < featureMapRaw.length, 'feature-map.bundle.js must shrink');

    // Verify zero duplication of shared scripts across bundles
    for (const marker of ['TransitUtils=', 'ArriboConnectivity=', 'ArriboI18n=']) {
      assert.ok(bundleCodeByName.common.includes(marker), `common.bundle.js must define ${marker}`);
      assert.ok(!bundleCodeByName['feature-map'].includes(marker), `feature-map.bundle.js must not duplicate ${marker}`);
      for (const page of PAGES) {
        assert.ok(!bundleCodeByName[page].includes(marker), `${page}.bundle.js must not duplicate ${marker}`);
      }
    }
    for (const marker of ['class TransitMap', 'function snapStopToPolyline']) {
      assert.ok(bundleCodeByName['feature-map'].includes(marker), `feature-map.bundle.js must define ${marker}`);
      assert.ok(!bundleCodeByName.common.includes(marker), `common.bundle.js must not duplicate ${marker}`);
      for (const page of PAGES) {
        assert.ok(!bundleCodeByName[page].includes(marker), `${page}.bundle.js must not duplicate ${marker}`);
      }
    }
    assert.ok(bundleCodeByName['feature-map'].includes('TransitRequest=class'), 'feature-map.bundle.js must define TransitRequest=class');
    assert.ok(!bundleCodeByName.common.includes('TransitRequest=class'), 'common.bundle.js must not duplicate TransitRequest=class');
    for (const page of ['index', 'plan', 'fonts', 'sobre']) {
      assert.ok(!bundleCodeByName[page].includes('TransitRequest=class'), `${page}.bundle.js must not duplicate TransitRequest=class`);
    }
    assert.ok(bundleCodeByName.dades.includes('TransitRequest=class'), 'dades.bundle.js includes TransitRequest=class (does not load feature-map)');

    // 2. Verify each page's rewritten HTML script tags, ordering, shrinking, and top-level declarations
    for (const page of PAGES) {
      const sourceHtml = fs.readFileSync(path.join(SOURCE, `${page}.html`), 'utf8');
      const copyHtml = fs.readFileSync(path.join(copy, `${page}.html`), 'utf8');
      const sourceScripts = parseScriptTags(sourceHtml);
      const sourceExternal = sourceScripts.filter((s) => !s.startsWith('/js/'));
      const sourceLocal = sourceScripts.filter((s) => s.startsWith('/js/'));
      assert.ok(sourceLocal.length >= 13, `${page}.html source should have multiple local scripts`);

      const copyScripts = parseScriptTags(copyHtml);
      const copyExternal = copyScripts.filter((s) => !s.startsWith('/js/'));
      const copyLocal = copyScripts.filter((s) => s.startsWith('/js/'));

      assert.deepEqual(copyExternal, sourceExternal, `${page}.html must preserve external <script> tags`);

      const expectedChunks = FEATURE_MAP_PAGES.has(page)
        ? ['common', 'feature-map', page]
        : ['common', page];
      assert.equal(copyLocal.length, expectedChunks.length, `${page}.html must load ${expectedChunks.length} local JS chunks`);

      const versions = new Set();
      for (let i = 0; i < expectedChunks.length; i++) {
        const chunk = expectedChunks[i];
        const m = copyLocal[i].match(new RegExp(`^/js/bundles/${chunk}\\.bundle\\.js\\?v=([^&]+)$`));
        assert.ok(m, `${page}.html chunk #${i} must reference /js/bundles/${chunk}.bundle.js?v=... (got ${copyLocal[i]})`);
        versions.add(m[1]);
      }
      assert.equal(versions.size, 1, `${page}.html local chunks must share matching ?v= query parameter`);

      if (copyExternal.length > 0) {
        assert.ok(
          copyScripts.indexOf(copyExternal[copyExternal.length - 1]) < copyScripts.indexOf(copyLocal[0]),
          `${page}.html must keep external scripts before local bundles`
        );
      }

      const remainingScripts = pageSourceLocal[page].filter(
        (u) => !commonScripts.includes(u) && (!FEATURE_MAP_PAGES.has(page) || !featureMapScripts.includes(u))
      );
      const remainingRaw = remainingScripts
        .map((u) => fs.readFileSync(path.join(SOURCE, u.replace(/^\/+/, '')), 'utf8'))
        .join('\n;\n');
      assert.ok(bundleCodeByName[page].length < remainingRaw.length, `js/bundles/${page}.bundle.js must shrink`);

      const loadedCode = expectedChunks.map((chunk) => bundleCodeByName[chunk]).join('\n;\n');
      for (const src of sourceLocal) {
        const relPath = src.split('?')[0].replace(/^\/+/, '');
        const original = fs.readFileSync(path.join(SOURCE, relPath), 'utf8');
        for (const [, name] of original.matchAll(TOP_LEVEL)) {
          assert.ok(hasWord(loadedCode, name), `${page}.html loaded chunks must keep top-level name ${name} from ${relPath}`);
        }
      }
    }

    // 2b. Verify synchronous Catalan page dictionary registration across common.bundle.js + sobre.bundle.js
    {
      const injectedScripts = [];
      const docListeners = [];
      const docEl = {
        lang: 'ca',
        dataset: { i18nNamespaces: 'common static' },
        classList: { toggle() {}, contains() { return false; } },
        getAttribute(name) { return name === 'data-i18n-namespaces' ? 'common static' : null; }
      };
      const head = { appendChild(el) { injectedScripts.push(el); return el; } };
      const documentObj = {
        readyState: 'loading',
        currentScript: { getAttribute: () => '/js/bundles/common.bundle.js?v=test' },
        documentElement: docEl,
        head,
        body: null,
        createElement: (tag) => ({ tagName: tag.toUpperCase(), setAttribute() {}, addEventListener() {} }),
        querySelector: () => null,
        querySelectorAll: () => [],
        addEventListener: (type, fn) => { docListeners.push({ type, fn }); },
        dispatchEvent: () => {}
      };
      const sandbox = {
        document: documentObj,
        navigator: { languages: ['ca-ES'], language: 'ca-ES', onLine: true },
        localStorage: { getItem: () => null, setItem() {} },
        matchMedia: () => ({ matches: false, addEventListener() {} }),
        addEventListener() {},
        CustomEvent: class CustomEvent { constructor(type, init) { this.type = type; this.detail = init?.detail; } },
        console,
        setTimeout,
        clearTimeout,
        Promise,
        URL,
        Array,
        Object,
        String,
        Boolean,
        RegExp
      };
      sandbox.window = sandbox;
      sandbox.globalThis = sandbox;
      vm.createContext(sandbox);
      vm.runInContext(bundleCodeByName.common, sandbox, { filename: 'js/bundles/common.bundle.js' });
      vm.runInContext(bundleCodeByName.sobre, sandbox, { filename: 'js/bundles/sobre.bundle.js' });
      assert.equal(sandbox.ArriboI18n.lang, 'ca');
      assert.equal(injectedScripts.length, 0, 'split common + sobre Catalan bundles must trigger 0 extra network fetches');
      assert.notEqual(
        sandbox.ArriboI18n.t('lang.label'),
        'lang.label',
        'common Catalan keys must resolve synchronously from common.bundle.js'
      );
      assert.notEqual(
        sandbox.ArriboI18n.t('sources.empty'),
        'sources.empty',
        'page Catalan keys must resolve synchronously from sobre.bundle.js before DOMContentLoaded'
      );
    }

    // 3. Verify preserved locale files and removal of superseded individual JS files
    const remainingJs = listJsFiles(copy);
    const expectedJs = [
      ...SHARED_CHUNKS.map((chunk) => `js/bundles/${chunk}.bundle.js`),
      ...PAGES.map((page) => `js/bundles/${page}.bundle.js`),
      ...PRESERVED_LOCALES
    ].sort();
    assert.deepEqual(remainingJs, expectedJs, 'only shared chunks, page bundles, and es/en locale files must remain under js/');

    for (const rel of PRESERVED_LOCALES) {
      const original = fs.readFileSync(path.join(SOURCE, ...rel.split('/')), 'utf8');
      const minified = fs.readFileSync(path.join(copy, ...rel.split('/')), 'utf8');
      assert.ok(minified.length < original.length, `${rel} must shrink`);
      new vm.Script(minified, { filename: rel });
    }

    // 4. Verify CSS bundling/minification and subdirectory cleanup
    for (const rel of cssFiles) {
      const minified = fs.readFileSync(path.join(copy, ...rel.split('/')), 'utf8');
      const bundled = bundleCss(path.join(SOURCE, ...rel.split('/')));
      assert.ok(minified.length < bundled.length, `${rel} must shrink relative to bundled CSS`);
      const withoutComments = minified.replace(/\/\*[\s\S]*?\*\//g, '');
      assert.ok(!/(?:^|[;{}])\s*@import\b/i.test(withoutComments), `${rel} must not contain active @import`);
    }
    const remainingCssDirs = fs.readdirSync(path.join(copy, 'css'), { withFileTypes: true }).filter((e) => e.isDirectory());
    assert.equal(remainingCssDirs.length, 0, 'CSS module subdirectories must be removed from the minified copy');

    // 5. Verify manifest.webmanifest stays byte-identical
    assert.ok(
      fs.readFileSync(path.join(copy, 'manifest.webmanifest')).equals(fs.readFileSync(path.join(SOURCE, 'manifest.webmanifest'))),
      'manifest.webmanifest must stay byte-identical'
    );

    // 6. Verify generated sw.js precache entries, disk parity, fault isolation, and WARM_LOCALE
    const swSrc = fs.readFileSync(path.join(copy, 'sw.js'), 'utf8');
    new vm.Script(swSrc, { filename: 'dist/public/sw.js' });
    const swVer = swSrc.match(/const VERSION = '([^']+)';/)?.[1];
    const swCacheName = swSrc.match(/const CACHE_NAME = '([^']+)';/)?.[1];
    assert.ok(swVer && swCacheName, 'generated sw.js must preserve VERSION and CACHE_NAME');
    assert.ok(!swSrc.includes('screens/main/app-core'), 'generated sw.js must not list unbundled individual scripts');

    // Extract evaluated STATIC_SHELL_ASSETS and OPTIONAL_SHELL_ASSETS
    const evalCtx = { self: { addEventListener() {} } };
    vm.createContext(evalCtx);
    vm.runInContext(
      `${swSrc}\nthis.__STATIC__ = STATIC_SHELL_ASSETS; this.__OPTIONAL__ = OPTIONAL_SHELL_ASSETS;`,
      evalCtx
    );
    const staticAssets = Array.from(evalCtx.__STATIC__);
    const optionalAssets = Array.from(evalCtx.__OPTIONAL__);

    assert.deepEqual(staticAssets, [
      '/index.html',
      '/manifest.webmanifest',
      '/icons/icon-192.png',
      '/icons/icon-512.png',
      `/css/base.css?v=${swVer}`,
      `/css/index.css?v=${swVer}`,
      `/js/bundles/common.bundle.js?v=${swVer}`,
      `/js/bundles/feature-map.bundle.js?v=${swVer}`,
      `/js/bundles/index.bundle.js?v=${swVer}`
    ]);
    assert.deepEqual(optionalAssets, [
      '/dades.html',
      '/fonts.html',
      '/plan.html',
      '/sobre.html',
      `/css/dades.css?v=${swVer}`,
      `/css/plan.css?v=${swVer}`,
      `/js/bundles/dades.bundle.js?v=${swVer}`,
      `/js/bundles/fonts.bundle.js?v=${swVer}`,
      `/js/bundles/plan.bundle.js?v=${swVer}`,
      `/js/bundles/sobre.bundle.js?v=${swVer}`
    ]);

    for (const url of [...staticAssets, ...optionalAssets]) {
      const diskPath = path.join(copy, url.split('?')[0].replace(/^\/+/, ''));
      assert.ok(fs.existsSync(diskPath), `precached sw.js asset must exist on disk: ${url}`);
    }

    // Happy-path SW install + activate upgrade + cold offline routes/CSS/bundles + WARM_LOCALE
    {
      const prevCacheName = 'arribo-mataro-cache-v253';
      const sw = createSwHarness(swSrc, {
        initialCaches: {
          [prevCacheName]: { '/index.html': new Response('prev-shell', { status: 200 }) }
        }
      });
      await sw.install();
      await sw.activate();
      assert.ok(!sw.cacheStore.has(prevCacheName), 'activate must evict previous arribo-mataro-cache-* version');
      const shell = sw.cacheStore.get(swCacheName);
      for (const url of [...staticAssets, ...optionalAssets]) {
        assert.ok(shell.has(url), `sw.js install must cache ${url}`);
      }

      const allNamespaces = ['common', 'main', 'plan', 'dades', 'static'];
      await sw.message({ type: 'WARM_LOCALE', lang: 'es', namespaces: allNamespaces });
      await sw.message({ type: 'WARM_LOCALE', lang: 'en', namespaces: allNamespaces });
      sw.setOnline(false);
      for (const route of ['/', '/plan', '/com-anar-hi', '/dades', '/fonts', '/sobre']) {
        const navRes = await sw.swFetch(route, 'navigate');
        assert.equal(navRes.status, 200, `cold offline navigate to ${route} must serve 200`);
      }
      for (const cssUrl of [`/css/plan.css?v=${swVer}`, `/css/dades.css?v=${swVer}`]) {
        const cssRes = await sw.swFetch(cssUrl);
        assert.equal(cssRes.status, 200, `${cssUrl} must serve 200 offline`);
      }
      for (const lang of ['es', 'en']) {
        for (const ns of allNamespaces) {
          const res = await sw.swFetch(`/js/i18n/${ns}/${lang}.js?v=${swVer}`);
          assert.equal(res.status, 200, `WARM_LOCALE ${ns}/${lang} must serve 200 offline`);
        }
      }
      for (const chunk of ['common', 'feature-map', 'index', 'plan', 'dades', 'fonts', 'sobre']) {
        const bundleRes = await sw.swFetch(`/js/bundles/${chunk}.bundle.js?v=${swVer}`);
        assert.equal(bundleRes.status, 200, `${chunk}.bundle.js must serve 200 offline`);
      }
    }

    // Transient failure on any optional secondary asset must NOT abort SW install
    for (const failedOptional of ['/plan.html', `/css/plan.css?v=${swVer}`, `/js/bundles/plan.bundle.js?v=${swVer}`]) {
      const sw = createSwHarness(swSrc, { failUrl: failedOptional });
      await sw.install();
      const shell = sw.cacheStore.get(swCacheName);
      for (const url of staticAssets) {
        assert.ok(shell.has(url), `core asset ${url} must be cached despite ${failedOptional} failure`);
      }
      assert.ok(!shell.has(failedOptional), `failed optional asset ${failedOptional} must be skipped`);
      assert.ok(shell.has(`/js/bundles/dades.bundle.js?v=${swVer}`), 'other optional assets must still cache');
    }

    // Failure on any critical home shell chunk must still abort SW install atomically
    for (const criticalChunk of ['common', 'feature-map', 'index']) {
      const sw = createSwHarness(swSrc, { failUrl: `/js/bundles/${criticalChunk}.bundle.js?v=${swVer}` });
      await assert.rejects(() => sw.install(), /network-fail/, `SW install must fail atomically if ${criticalChunk}.bundle.js fails`);
    }

    // 7. Safeguard: refusing to overwrite source public/
    assert.throws(() => minifyPublicDir(SOURCE), /refusing to minify the source public\/ directory/);

    console.log(
      `✓ ${result.bundles} bundles (${totalBundleBytes} bytes) + ${PRESERVED_LOCALES.length} locales + ` +
      `${cssFiles.length} CSS minified: ${result.bytesBefore} -> ${result.bytesAfter} bytes`
    );

    // Unit tests for scripts/lib/css_bundle.js edge cases
    const bundleDir = path.join(scratch, 'css-bundle-cases');
  fs.mkdirSync(bundleDir, { recursive: true });
  fs.writeFileSync(path.join(bundleDir, 'a.css'), '@charset "UTF-8";\n.a { color: red; }\n');
  fs.writeFileSync(path.join(bundleDir, 'b.css'), '@charset \'UTF-8\';\n.b { color: blue; }\n');
  fs.writeFileSync(path.join(bundleDir, 'c.css'), '.c { color: green; }\n');

  // Commented-out @import (single- and multi-line), license comments, trailing comments,
  // unquoted url(), duplicate @charset, and external @import pass-through.
  const entryOk = path.join(bundleDir, 'entry-ok.css');
  fs.writeFileSync(entryOk, [
    '@charset "UTF-8";',
    '/*! License header */',
    '/* @import "./does-not-exist.css"; */',
    '/*',
    ' * @import "./also-missing.css";',
    ' */',
    '@import "https://fonts.example/inter.css" screen;',
    '@import url(http://cdn.example/reset.css) layer(ext);',
    '@import "./a.css"; /* trailing comment */',
    '@import url(./b.css);',
    '@import url( ./c.css?v=2 ); /* with query */',
    '.entry::before { content: "@import \'./ignored-string.css\';"; }',
    ''
  ].join('\n'));

  const bundledOk = bundleCss(entryOk);
  assert.ok(bundledOk.startsWith('@charset "UTF-8";\n'), 'hoisted @charset must appear at the very top');
  assert.equal((bundledOk.match(/@charset\b/gi) || []).length, 1, 'duplicate @charset rules must be deduplicated');
  assert.ok(bundledOk.includes('/*! License header */'), 'license comments must be preserved');
  assert.ok(bundledOk.includes('.a { color: red; }'), 'trailing-comment @import must be inlined');
  assert.ok(bundledOk.includes('.b { color: blue; }'), 'unquoted url() @import must be inlined');
  assert.ok(bundledOk.includes('.c { color: green; }'), 'unquoted url() with spaces and query must be inlined');
  assert.ok(bundledOk.includes('@import "https://fonts.example/inter.css" screen;'), 'https external @import must pass through untouched');
  assert.ok(bundledOk.includes('@import url(http://cdn.example/reset.css) layer(ext);'), 'http external @import must pass through untouched');
  assert.ok(bundledOk.includes('content: "@import \'./ignored-string.css\';"'), '@import inside CSS string must be ignored');

  // Hoisting @charset from an imported slice when entrypoint omits it
  const entryNoCharset = path.join(bundleDir, 'entry-no-charset.css');
  fs.writeFileSync(entryNoCharset, '.pre { margin: 0; }\n@import "./a.css";\n');
  const bundledHoisted = bundleCss(entryNoCharset);
  assert.ok(bundledHoisted.startsWith('@charset "UTF-8";\n'), '@charset from imported slice must be hoisted to line 1');
  assert.equal((bundledHoisted.match(/@charset\b/gi) || []).length, 1, 'no mid-file @charset may remain');

  // Fail-fast errors with file path and line number on unsupported relative @import syntax
  const unsupportedCases = [
    { name: 'media', file: 'bad-media.css', line: 3, src: '/* header */\n.x {}\n@import "./a.css" screen and (min-width: 600px);\n' },
    { name: 'layer()', file: 'bad-layer.css', line: 2, src: '/* header */\n@import "./a.css" layer(base);\n' },
    { name: 'supports()', file: 'bad-supports.css', line: 4, src: '/*\n * comment\n */\n@import url(./a.css) supports(display: grid);\n' }
  ];
  for (const tc of unsupportedCases) {
    const badFile = path.join(bundleDir, tc.file);
    fs.writeFileSync(badFile, tc.src);
    assert.throws(
      () => bundleCss(badFile),
      err => err instanceof Error &&
        err.message.includes(tc.file) &&
        err.message.includes(`:${tc.line}`),
      `Unsupported ${tc.name} relative @import must throw with file path and line number`
    );
  }

  // Regression fixtures for dynamic discovery and fail-fast validation
  function writeFixtureFile(root, rel, content) {
    const full = path.join(root, ...rel.split('/'));
    fs.mkdirSync(path.dirname(full), { recursive: true });
    fs.writeFileSync(full, content);
  }

  function makeMinimalSw(namespacesLine = '') {
    return [
      "const CACHE_NAME = 'arribo-test-v1';",
      "const VERSION = '1.0.0';",
      namespacesLine,
      'const STATIC_SHELL_ASSETS = [',
      "  '/index.html'",
      '];',
      "self.addEventListener('install', event => {",
      '  event.waitUntil(caches.open(CACHE_NAME).then(cache => cache.addAll(STATIC_SHELL_ASSETS)));',
      '});',
      ''
    ].join('\n');
  }

  // 8a. Missing required es.js / en.js locale file fails fast
  for (const missingLang of ['es', 'en']) {
    const fx = path.join(scratch, `missing-locale-${missingLang}`);
    fs.cpSync(SOURCE, fx, { recursive: true });
    fs.unlinkSync(path.join(fx, 'js', 'i18n', 'common', `${missingLang}.js`));
    assert.throws(
      () => minifyPublicDir(fx),
      new RegExp(`missing required locale file: js/i18n/common/${missingLang}\\.js`),
      `missing ${missingLang}.js locale file must fail fast`
    );
  }

  // 8b. New locale namespace discovered dynamically when i18n/i18n.js and sw.js match
  {
    const fx = path.join(scratch, 'new-namespace-ok');
    fs.cpSync(SOURCE, fx, { recursive: true });
    writeFixtureFile(fx, 'js/i18n/alerts/ca.js', 'window.ALERTS_CA = { title: "Alertes" };\n');
    writeFixtureFile(fx, 'js/i18n/alerts/es.js', 'window.ALERTS_ES = { title: "Alertas" };\n');
    writeFixtureFile(fx, 'js/i18n/alerts/en.js', 'window.ALERTS_EN = { title: "Alerts" };\n');
    const i18nPath = path.join(fx, ...'js/i18n/i18n.js'.split('/'));
    fs.writeFileSync(
      i18nPath,
      fs.readFileSync(i18nPath, 'utf8').replace(
        "const ALLOWED_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static'];",
        "const ALLOWED_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static', 'alerts'];"
      )
    );
    const swPath = path.join(fx, 'sw.js');
    fs.writeFileSync(
      swPath,
      fs.readFileSync(swPath, 'utf8').replace(
        "const ALLOWED_I18N_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static'];",
        "const ALLOWED_I18N_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static', 'alerts'];"
      )
    );
    minifyPublicDir(fx);
    assert.ok(fs.existsSync(path.join(fx, 'js', 'i18n', 'alerts', 'es.js')), 'new namespace es.js must be preserved');
    assert.ok(fs.existsSync(path.join(fx, 'js', 'i18n', 'alerts', 'en.js')), 'new namespace en.js must be preserved');
    assert.ok(!fs.existsSync(path.join(fx, 'js', 'i18n', 'alerts', 'ca.js')), 'unreferenced ca.js must still be pruned');
  }

  // 8c. Namespace mismatch against i18n/i18n.js ALLOWED_NAMESPACES fails fast
  {
    const fx = path.join(scratch, 'namespace-mismatch-i18n');
    fs.cpSync(SOURCE, fx, { recursive: true });
    writeFixtureFile(fx, 'js/i18n/extra/es.js', 'window.EXTRA_ES = {};\n');
    writeFixtureFile(fx, 'js/i18n/extra/en.js', 'window.EXTRA_EN = {};\n');
    assert.throws(
      () => minifyPublicDir(fx),
      /i18n namespace mismatch in js\/i18n\/i18n\.js.*missing from ALLOWED_NAMESPACES: extra/,
      'unlisted namespace in js/i18n/ must fail against i18n/i18n.js ALLOWED_NAMESPACES'
    );
  }

  // 8d. Namespace mismatch against sw.js ALLOWED_I18N_NAMESPACES fails fast
  {
    const fx = path.join(scratch, 'namespace-mismatch-sw');
    fs.cpSync(SOURCE, fx, { recursive: true });
    writeFixtureFile(fx, 'js/i18n/extra/es.js', 'window.EXTRA_ES = {};\n');
    writeFixtureFile(fx, 'js/i18n/extra/en.js', 'window.EXTRA_EN = {};\n');
    const i18nPath = path.join(fx, ...'js/i18n/i18n.js'.split('/'));
    fs.writeFileSync(
      i18nPath,
      fs.readFileSync(i18nPath, 'utf8').replace(
        "const ALLOWED_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static'];",
        "const ALLOWED_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static', 'extra'];"
      )
    );
    assert.throws(
      () => minifyPublicDir(fx),
      /i18n namespace mismatch in sw\.js.*missing from ALLOWED_I18N_NAMESPACES: extra/,
      'unlisted namespace in sw.js must fail against ALLOWED_I18N_NAMESPACES'
    );
  }

  // 8e. Minimal fixture without i18n/i18n.js or sw.js skips cross-check cleanly while enforcing es/en completeness
  {
    const fxOk = path.join(scratch, 'minimal-locale-ok');
    writeFixtureFile(fxOk, 'index.html', '<!doctype html><script defer src="/js/boot.js"></script>\n');
    writeFixtureFile(fxOk, 'js/boot.js', 'function boot() { return 1; }\n');
    writeFixtureFile(fxOk, 'js/i18n/widget/es.js', 'window.WIDGET_ES = { ok: true };\n');
    writeFixtureFile(fxOk, 'js/i18n/widget/en.js', 'window.WIDGET_EN = { ok: true };\n');
    const res = minifyPublicDir(fxOk);
    assert.equal(res.bundles, 1);
    assert.ok(fs.existsSync(path.join(fxOk, 'js', 'i18n', 'widget', 'es.js')));
    assert.ok(fs.existsSync(path.join(fxOk, 'js', 'i18n', 'widget', 'en.js')));

    const fxMissing = path.join(scratch, 'minimal-locale-missing');
    writeFixtureFile(fxMissing, 'index.html', '<!doctype html><script defer src="/js/boot.js"></script>\n');
    writeFixtureFile(fxMissing, 'js/boot.js', 'function boot() { return 1; }\n');
    writeFixtureFile(fxMissing, 'js/i18n/widget/es.js', 'window.WIDGET_ES = { ok: true };\n');
    assert.throws(
      () => minifyPublicDir(fxMissing),
      /missing required locale file: js\/i18n\/widget\/en\.js/,
      'minimal fixture must still fail when a discovered locale dir lacks en.js'
    );
  }

  // 8f. Reordered defer attributes and single-quoted src are bundled; external scripts stay untouched
  {
    const fx = path.join(scratch, 'reordered-scripts');
    writeFixtureFile(fx, 'index.html', [
      '<!doctype html>',
      '<html><body>',
      '  <script defer src="https://cdn.example/leaflet.js" integrity="sha256-abc" crossorigin=""></script>',
      '  <script src="/js/a.js?v=7" defer></script>',
      "  <script src='/js/b.js?v=7' defer></script>",
      "  <script defer src='/js/c.js?v=7'></script>",
      '</body></html>',
      ''
    ].join('\n'));
    writeFixtureFile(fx, 'js/a.js', 'const ALPHA = 1;\n');
    writeFixtureFile(fx, 'js/b.js', 'const BETA = 2;\n');
    writeFixtureFile(fx, 'js/c.js', 'const GAMMA = ALPHA + BETA;\n');
    minifyPublicDir(fx);

    const rewritten = fs.readFileSync(path.join(fx, 'index.html'), 'utf8');
    assert.ok(
      rewritten.includes('<script defer src="https://cdn.example/leaflet.js" integrity="sha256-abc" crossorigin=""></script>'),
      'external script tag must remain untouched'
    );
    assert.deepEqual(
      parseScriptTags(rewritten),
      ['https://cdn.example/leaflet.js', '/js/bundles/index.bundle.js?v=7'],
      'reordered defer and single-quoted local scripts must be bundled into index.bundle.js'
    );
    const bundleCode = fs.readFileSync(path.join(fx, 'js', 'bundles', 'index.bundle.js'), 'utf8');
    assert.ok(bundleCode.includes('ALPHA') && bundleCode.includes('BETA') && bundleCode.includes('GAMMA'));
  }

  // 8g. Unbundled local script tags (missing defer, async, type="module") fail fast before pruning
  for (const tc of [
    { name: 'no-defer', tag: '<script src="/js/extra.js?v=1"></script>' },
    { name: 'async', tag: '<script async src="/js/extra.js?v=1"></script>' },
    { name: 'module', tag: '<script defer type="module" src="/js/extra.js?v=1"></script>' }
  ]) {
    const fx = path.join(scratch, `unbundled-${tc.name}`);
    writeFixtureFile(fx, 'index.html', [
      '<!doctype html>',
      '  <script defer src="/js/main.js?v=1"></script>',
      `  ${tc.tag}`,
      ''
    ].join('\n'));
    writeFixtureFile(fx, 'js/main.js', 'const MAIN = 1;\n');
    writeFixtureFile(fx, 'js/extra.js', 'const EXTRA = 2;\n');
    assert.throws(
      () => minifyPublicDir(fx),
      /index\.html retains unbundled or dangling local script: \/js\/extra\.js\?v=1/,
      `unbundled local script (${tc.name}) must fail fast`
    );
    assert.ok(
      fs.existsSync(path.join(fx, 'js', 'extra.js')),
      `unbundled script (${tc.name}) must fail before pruneSupersededJs deletes files`
    );
  }

  // 8h. Newly added secondary HTML page and CSS entrypoint are discovered in sw.js OPTIONAL_SHELL_ASSETS
  {
    const fx = path.join(scratch, 'dynamic-sw-assets');
    writeFixtureFile(fx, 'index.html', '<!doctype html><script defer src="/js/common.js?v=1"></script><script defer src="/js/home.js?v=1"></script>\n');
    writeFixtureFile(fx, 'beta.html', '<!doctype html><script defer src="/js/common.js?v=1"></script><script defer src="/js/beta.js?v=1"></script>\n');
    writeFixtureFile(fx, 'alpha.html', '<!doctype html><script defer src="/js/common.js?v=1"></script><script defer src="/js/alpha.js?v=1"></script>\n');
    writeFixtureFile(fx, 'js/common.js', 'const COMMON = 1;\n');
    writeFixtureFile(fx, 'js/home.js', 'const HOME = 1;\n');
    writeFixtureFile(fx, 'js/alpha.js', 'const ALPHA = 1;\n');
    writeFixtureFile(fx, 'js/beta.js', 'const BETA = 1;\n');
    writeFixtureFile(fx, 'css/base.css', 'body { margin: 0; }\n');
    writeFixtureFile(fx, 'css/index.css', '.home { color: red; }\n');
    writeFixtureFile(fx, 'css/zeta.css', '.zeta { color: blue; }\n');
    writeFixtureFile(fx, 'css/alpha.css', '.alpha { color: green; }\n');
    writeFixtureFile(fx, 'sw.js', makeMinimalSw());

    minifyPublicDir(fx);

    const generatedSw = fs.readFileSync(path.join(fx, 'sw.js'), 'utf8');
    const ctx = { self: { addEventListener() {} } };
    vm.createContext(ctx);
    vm.runInContext(
      `${generatedSw}\nthis.__STATIC__ = STATIC_SHELL_ASSETS; this.__OPTIONAL__ = OPTIONAL_SHELL_ASSETS;`,
      ctx
    );
    assert.deepEqual(Array.from(ctx.__STATIC__), [
      '/index.html',
      '/css/base.css?v=1.0.0',
      '/css/index.css?v=1.0.0',
      '/js/bundles/common.bundle.js?v=1.0.0',
      '/js/bundles/index.bundle.js?v=1.0.0'
    ]);
    assert.deepEqual(Array.from(ctx.__OPTIONAL__), [
      '/alpha.html',
      '/beta.html',
      '/css/alpha.css?v=1.0.0',
      '/css/zeta.css?v=1.0.0',
      '/js/bundles/alpha.bundle.js?v=1.0.0',
      '/js/bundles/beta.bundle.js?v=1.0.0'
    ]);
  }

  } finally {
    fs.rmSync(scratch, { recursive: true, force: true });
  }

  assert.throws(() => minifyPublicDir(SOURCE), /refusing to minify the source public\/ directory/);
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
