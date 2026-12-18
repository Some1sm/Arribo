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
const PRESERVED_LOCALES = [
  'js/i18n/common/en.js',
  'js/i18n/common/es.js',
  'js/i18n/dades/en.js',
  'js/i18n/dades/es.js',
  'js/i18n/dades-incidents/en.js',
  'js/i18n/dades-incidents/es.js',
  'js/i18n/dades-signal/en.js',
  'js/i18n/dades-signal/es.js',
  'js/i18n/main/en.js',
  'js/i18n/main/es.js',
  'js/i18n/main-line/en.js',
  'js/i18n/main-line/es.js',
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

function createSwHarness(swSrc, { failUrl = null } = {}) {
  const cacheStore = new Map();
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
    assert.equal(result.bundles, PAGES.length, 'must emit 5 per-page JS bundles');
    assert.equal(
      result.files,
      PAGES.length + PRESERVED_LOCALES.length + cssFiles.length,
      'must count 5 bundles + 10 preserved split locales + 4 css files'
    );
    assert.ok(result.bytesAfter < result.bytesBefore, 'minified total must be smaller');

    // 1. Verify each page bundle and rewritten HTML script tags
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
      assert.equal(copyLocal.length, 1, `${page}.html must load exactly 1 local JS bundle`);
      assert.match(
        copyLocal[0],
        new RegExp(`^/js/bundles/${page}\\.bundle\\.js\\?v=[^&]+$`),
        `${page}.html must reference /js/bundles/${page}.bundle.js?v=...`
      );
      if (copyExternal.length > 0) {
        assert.ok(
          copyScripts.indexOf(copyExternal[0]) < copyScripts.indexOf(copyLocal[0]),
          `${page}.html must keep external scripts before the local bundle`
        );
      }

      const bundleRel = `js/bundles/${page}.bundle.js`;
      const bundlePath = path.join(copy, ...bundleRel.split('/'));
      assert.ok(fs.existsSync(bundlePath), `missing emitted bundle ${bundleRel}`);
      const bundleCode = fs.readFileSync(bundlePath, 'utf8');
      const combinedSource = sourceLocal
        .map((src) => fs.readFileSync(path.join(SOURCE, src.split('?')[0].replace(/^\/+/, '')), 'utf8'))
        .join('\n;\n');

      assert.ok(bundleCode.length < combinedSource.length, `${bundleRel} must shrink`);
      new vm.Script(bundleCode, { filename: bundleRel });

      for (const src of sourceLocal) {
        const relPath = src.split('?')[0].replace(/^\/+/, '');
        const original = fs.readFileSync(path.join(SOURCE, relPath), 'utf8');
        for (const [, name] of original.matchAll(TOP_LEVEL)) {
          assert.ok(hasWord(bundleCode, name), `${bundleRel} must keep top-level name ${name} from ${relPath}`);
        }
      }
    }

    // 2. Verify preserved locale files and removal of superseded individual JS files
    const remainingJs = listJsFiles(copy).sort();
    const expectedJs = [
      ...PAGES.map((page) => `js/bundles/${page}.bundle.js`),
      ...PRESERVED_LOCALES
    ].sort();
    assert.deepEqual(remainingJs, expectedJs, 'only page bundles and es/en locale files must remain under js/');

    for (const rel of PRESERVED_LOCALES) {
      const original = fs.readFileSync(path.join(SOURCE, ...rel.split('/')), 'utf8');
      const minified = fs.readFileSync(path.join(copy, ...rel.split('/')), 'utf8');
      assert.ok(minified.length < original.length, `${rel} must shrink`);
      new vm.Script(minified, { filename: rel });
    }

    // 3. Verify CSS bundling/minification and subdirectory cleanup
    for (const rel of cssFiles) {
      const minified = fs.readFileSync(path.join(copy, ...rel.split('/')), 'utf8');
      const bundled = bundleCss(path.join(SOURCE, ...rel.split('/')));
      assert.ok(minified.length < bundled.length, `${rel} must shrink relative to bundled CSS`);
      const withoutComments = minified.replace(/\/\*[\s\S]*?\*\//g, '');
      assert.ok(!/(?:^|[;{}])\s*@import\b/i.test(withoutComments), `${rel} must not contain active @import`);
    }
    const remainingCssDirs = fs.readdirSync(path.join(copy, 'css'), { withFileTypes: true }).filter((e) => e.isDirectory());
    assert.equal(remainingCssDirs.length, 0, 'CSS module subdirectories must be removed from the minified copy');

    // 4. Verify manifest.webmanifest stays byte-identical
    assert.ok(
      fs.readFileSync(path.join(copy, 'manifest.webmanifest')).equals(fs.readFileSync(path.join(SOURCE, 'manifest.webmanifest'))),
      'manifest.webmanifest must stay byte-identical'
    );

    // 5. Verify generated sw.js precache entries, disk parity, fault isolation, and WARM_LOCALE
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
      `/js/bundles/index.bundle.js?v=${swVer}`
    ]);
    assert.deepEqual(optionalAssets, [
      `/js/bundles/dades.bundle.js?v=${swVer}`,
      `/js/bundles/fonts.bundle.js?v=${swVer}`,
      `/js/bundles/plan.bundle.js?v=${swVer}`,
      `/js/bundles/sobre.bundle.js?v=${swVer}`
    ]);

    for (const url of [...staticAssets, ...optionalAssets]) {
      const diskPath = path.join(copy, url.split('?')[0].replace(/^\/+/, ''));
      assert.ok(fs.existsSync(diskPath), `precached sw.js asset must exist on disk: ${url}`);
    }

    // Happy-path SW install + offline boot + WARM_LOCALE
    {
      const sw = createSwHarness(swSrc);
      await sw.install();
      const shell = sw.cacheStore.get(swCacheName);
      for (const url of [...staticAssets, ...optionalAssets]) {
        assert.ok(shell.has(url), `sw.js install must cache ${url}`);
      }

      await sw.message({ type: 'WARM_LOCALE', lang: 'es' });
      await sw.message({ type: 'WARM_LOCALE', lang: 'en' });
      sw.setOnline(false);
      for (const lang of ['es', 'en']) {
        for (const ns of ['common', 'main', 'main-line']) {
          const res = await sw.swFetch(`/js/i18n/${ns}/${lang}.js?v=${swVer}`);
          assert.equal(res.status, 200, `WARM_LOCALE ${ns}/${lang} must serve 200 offline`);
        }
      }
      const bundleRes = await sw.swFetch(`/js/bundles/index.bundle.js?v=${swVer}`);
      assert.equal(bundleRes.status, 200, 'index.bundle.js must serve 200 offline');
    }

    // Transient failure on a secondary bundle must NOT abort SW install
    {
      const sw = createSwHarness(swSrc, { failUrl: `/js/bundles/plan.bundle.js?v=${swVer}` });
      await sw.install();
      const shell = sw.cacheStore.get(swCacheName);
      for (const url of staticAssets) {
        assert.ok(shell.has(url), `core asset ${url} must be cached despite secondary bundle failure`);
      }
      assert.ok(!shell.has(`/js/bundles/plan.bundle.js?v=${swVer}`), 'failed secondary bundle must be skipped');
      assert.ok(shell.has(`/js/bundles/dades.bundle.js?v=${swVer}`), 'other secondary bundles must still cache');
    }

    // Failure on a critical home shell asset must still abort SW install atomically
    {
      const sw = createSwHarness(swSrc, { failUrl: `/js/bundles/index.bundle.js?v=${swVer}` });
      await assert.rejects(() => sw.install(), /network-fail/);
    }

    // 6. Safeguard: refusing to overwrite source public/
    assert.throws(() => minifyPublicDir(SOURCE), /refusing to minify the source public\/ directory/);

    console.log(`✓ ${result.bundles} bundles + ${PRESERVED_LOCALES.length} locales + ${cssFiles.length} CSS minified: ${result.bytesBefore} -> ${result.bytesAfter} bytes`);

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

  } finally {
    fs.rmSync(scratch, { recursive: true, force: true });
  }

  assert.throws(() => minifyPublicDir(SOURCE), /refusing to minify the source public\/ directory/);
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
