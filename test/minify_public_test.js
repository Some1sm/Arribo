'use strict';

/**
 * test/minify_public_test.js
 *
 * The Docker image serves esbuild-bundled and minified copies of public/js and
 * public/css (scripts/minify_public.js). On a temporary copy of public/, verifies:
 * - each HTML page's ordered local scripts are bundled into js/bundles/<page>.js,
 *   shrink, parse cleanly, and preserve every top-level global name;
 * - js/i18n/{ca,es,en}.js remain minified on disk for dynamic locale switching
 *   and WARM_LOCALE, while folded individual JS files are removed;
 * - CSS entrypoints inline @import slices, shrink, and drop CSS subdirectories;
 * - rewritten HTML pages load their single local bundle and rewritten sw.js
 *   precaches < 10 entries and installs cleanly offline with zero 404s;
 * - manifest.webmanifest stays byte-identical and source public/ is refused.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const vm = require('node:vm');
const { minifyPublicDir } = require('../scripts/minify_public');
const { bundleCss } = require('../scripts/lib/css_bundle');

const SOURCE = path.join(__dirname, '..', 'public');
const TOP_LEVEL = /^(?:async\s+)?(?:class|function\*?|const|let|var)\s+([A-Za-z_$][\w$]*)/gm;
const LOCAL_DEFER_SCRIPT_RE = /<script\s+defer\s+src="(\/js\/[^"?]+\.js)(\?[^"]*)?"><\/script>/g;
const HTML_PAGES = ['index.html', 'plan.html', 'dades.html', 'fonts.html', 'sobre.html'];
const RUNTIME_LOCALES = ['js/i18n/ca.js', 'js/i18n/es.js', 'js/i18n/en.js'];

function byName(a, b) {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

function listRelFiles(root, subDir, ext) {
  const out = [];
  function walk(dir, prefix) {
    for (const entry of fs.readdirSync(path.join(root, dir), { withFileTypes: true }).sort(byName)) {
      const rel = path.posix.join(prefix, entry.name);
      if (entry.isDirectory()) walk(path.join(dir, entry.name), rel);
      else if (entry.isFile() && entry.name.endsWith(ext)) out.push(rel);
    }
  }
  walk(subDir, subDir);
  return out;
}

function hasWord(code, name) {
  const escaped = name.replace(/\$/g, '\\$');
  return new RegExp(`(?<![\\w$])${escaped}(?![\\w$])`).test(code);
}

async function verifyBuiltSw(builtRoot) {
  const swPath = path.join(builtRoot, 'sw.js');
  const swCode = fs.readFileSync(swPath, 'utf8');
  new vm.Script(swCode, { filename: 'dist/public/sw.js' });

  const swVer = swCode.match(/const VERSION = '([^']+)';/)?.[1];
  const swCacheName = swCode.match(/const CACHE_NAME = '([^']+)';/)?.[1];
  assert.ok(swVer && swCacheName, 'built sw.js must retain VERSION and CACHE_NAME');

  const cacheStore = new Map();
  const listeners = {};
  let online = true;

  const keyOf = req => {
    const raw = typeof req === 'string' ? req : req.url;
    const u = new URL(raw, 'https://arribo.example');
    return u.pathname + u.search;
  };

  const fetchMock = async req => {
    const k = keyOf(req);
    if (!online) throw new Error(`offline:${k}`);
    const pathname = new URL(k, 'https://arribo.example').pathname;
    const diskPath = path.join(builtRoot, pathname.replace(/^\//, ''));
    if (!fs.existsSync(diskPath) || !fs.statSync(diskPath).isFile()) {
      return new Response('Not Found', { status: 404 });
    }
    const body = fs.readFileSync(diskPath);
    return new Response(body, { status: 200 });
  };

  const sandbox = {
    URL,
    Response,
    Headers,
    location: { origin: 'https://arribo.example' },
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
          async keys() { return [...map.keys()].map(k => ({ url: `https://arribo.example${k}` })); }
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
  vm.runInContext(swCode, sandbox, { filename: 'dist/public/sw.js' });

  let installDone;
  listeners.install({ waitUntil(p) { installDone = p; } });
  await installDone;

  const shell = cacheStore.get(swCacheName);
  assert.ok(shell, 'built sw.js install must populate CACHE_NAME');
  assert.ok(shell.size < 10, `production STATIC_SHELL_ASSETS must have < 10 entries, got ${shell.size}`);
  assert.deepEqual([...shell.keys()], [
    '/index.html',
    '/manifest.webmanifest',
    '/icons/icon-192.png',
    '/icons/icon-512.png',
    `/css/base.css?v=${swVer}`,
    `/js/bundles/index.js?v=${swVer}`
  ]);

  // WARM_LOCALE must succeed for es and en against built dist/public
  for (const lang of ['es', 'en']) {
    let warmDone;
    listeners.message({ data: { type: 'WARM_LOCALE', lang }, waitUntil(p) { warmDone = p; } });
    await warmDone;
    assert.ok(shell.has(`/js/i18n/${lang}.js?v=${swVer}`), `WARM_LOCALE must cache /js/i18n/${lang}.js?v=${swVer}`);
  }

  // Offline fetch of home shell + warmed locales must return HTTP 200
  online = false;
  for (const asset of [`/css/base.css?v=${swVer}`, `/js/bundles/index.js?v=${swVer}`, `/js/i18n/es.js?v=${swVer}`, `/js/i18n/en.js?v=${swVer}`]) {
    let resPromise = null;
    listeners.fetch({
      request: { method: 'GET', url: `https://arribo.example${asset}`, mode: 'cors' },
      respondWith(p) { resPromise = p; }
    });
    const res = await resPromise;
    assert.ok(res && res.status === 200, `built sw.js must serve ${asset} offline with HTTP 200`);
  }
}

async function run() {
  const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-minify-'));
  try {
    const copy = path.join(scratch, 'public');
    fs.cpSync(SOURCE, copy, { recursive: true });

    const cssEntrypoints = fs.readdirSync(path.join(SOURCE, 'css'), { withFileTypes: true })
      .sort(byName)
      .filter((entry) => entry.isFile() && entry.name.endsWith('.css'))
      .map((entry) => `css/${entry.name}`);

    const result = minifyPublicDir(copy);
    assert.equal(result.bundles.length, HTML_PAGES.length, 'each HTML page must produce a JS bundle');
    assert.equal(result.files, HTML_PAGES.length + RUNTIME_LOCALES.length + cssEntrypoints.length, 'output file count must match bundles + locales + CSS entrypoints');
    assert.ok(result.bytesAfter < result.bytesBefore, 'minified total must be smaller');

    // Verify each HTML page's JS bundle and rewritten script tags
    for (const htmlRel of HTML_PAGES) {
      const pageName = path.basename(htmlRel, '.html');
      const bundleRel = `js/bundles/${pageName}.js`;
      const origHtml = fs.readFileSync(path.join(SOURCE, htmlRel), 'utf8');
      const origScripts = [...origHtml.matchAll(LOCAL_DEFER_SCRIPT_RE)].map(m => m[1].replace(/^\//, ''));
      assert.ok(origScripts.length > 0, `${htmlRel} must reference local scripts`);

      const bundleCode = fs.readFileSync(path.join(copy, bundleRel), 'utf8');
      const rawTotal = origScripts.reduce((sum, rel) => sum + fs.readFileSync(path.join(SOURCE, rel), 'utf8').length, 0);
      assert.ok(bundleCode.length < rawTotal, `${bundleRel} must shrink relative to concatenated sources`);
      new vm.Script(bundleCode, { filename: bundleRel });

      for (const rel of origScripts) {
        const origSrc = fs.readFileSync(path.join(SOURCE, rel), 'utf8');
        for (const [, name] of origSrc.matchAll(TOP_LEVEL)) {
          assert.ok(hasWord(bundleCode, name), `${bundleRel} must keep top-level name ${name} from ${rel}`);
        }
      }

      const builtHtml = fs.readFileSync(path.join(copy, htmlRel), 'utf8');
      const builtLocalScripts = [...builtHtml.matchAll(LOCAL_DEFER_SCRIPT_RE)].map(m => m[1]);
      assert.deepEqual(builtLocalScripts, [`/${bundleRel}`], `${htmlRel} must reference only /${bundleRel}`);
    }

    // Verify runtime locale files remain minified and parseable, and folded JS files are removed
    for (const rel of RUNTIME_LOCALES) {
      const orig = fs.readFileSync(path.join(SOURCE, rel), 'utf8');
      const min = fs.readFileSync(path.join(copy, rel), 'utf8');
      assert.ok(min.length < orig.length, `${rel} must shrink`);
      new vm.Script(min, { filename: rel });
    }
    const remainingJs = listRelFiles(copy, 'js', '.js').sort();
    const expectedJs = [
      ...HTML_PAGES.map(h => `js/bundles/${path.basename(h, '.html')}.js`),
      ...RUNTIME_LOCALES
    ].sort();
    assert.deepEqual(remainingJs, expectedJs, 'dist/public/js must contain only page bundles and runtime i18n locales');

    // Verify CSS entrypoints are bundled and minified, with subdirectories removed
    for (const rel of cssEntrypoints) {
      const minified = fs.readFileSync(path.join(copy, rel), 'utf8');
      const bundled = bundleCss(path.join(SOURCE, rel));
      assert.ok(minified.length < bundled.length, `${rel} must shrink relative to bundled CSS`);
      const withoutComments = minified.replace(/\/\*[\s\S]*?\*\//g, '');
      assert.ok(!/(?:^|[;{}])\s*@import\b/i.test(withoutComments), `${rel} must not contain active @import`);
    }
    const remainingCssDirs = fs.readdirSync(path.join(copy, 'css'), { withFileTypes: true }).filter((e) => e.isDirectory());
    assert.equal(remainingCssDirs.length, 0, 'CSS module subdirectories must be removed from the minified copy');

    // Verify built sw.js precache manifest and runtime behavior
    await verifyBuiltSw(copy);

    assert.ok(
      fs.readFileSync(path.join(copy, 'manifest.webmanifest')).equals(fs.readFileSync(path.join(SOURCE, 'manifest.webmanifest'))),
      'manifest.webmanifest must stay byte-identical'
    );

    assert.throws(() => minifyPublicDir(SOURCE), /refusing to minify the source public\/ directory/);

    console.log(`✓ ${result.files} assets built (${result.bundles.length} JS bundles): ${result.bytesBefore} -> ${result.bytesAfter} bytes`);
  } finally {
    fs.rmSync(scratch, { recursive: true, force: true });
  }
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
