'use strict';

/**
 * test/css_architecture_test.js
 *
 * Guards the modular CSS architecture invariants:
 *  1. public/css/base.css contains zero @import entries from screens/*.
 *  2. public/index.html loads base.css and index.css; fonts.html and sobre.html
 *     load only base.css; dades.html loads base.css + dades.css; plan.html loads
 *     base.css + plan.css — all pinned to sw.js VERSION.
 *  3. No stylesheet under public/css/ exceeds 500 lines.
 *  4. Every relative @import in public/css/*.css carries ?v=<VERSION> matching
 *     public/sw.js and passes sw.js's isVersionedAsset() predicate.
 *  5. bundleCss() resolves all 4 root CSS entrypoints with zero missing imports.
 *  6. public/css/index.css imports ./screens/responsive.css after base component
 *     and screen stylesheets and before landing-mode viewport overrides.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { bundleCss } = require('../scripts/lib/css_bundle');

const ROOT = path.resolve(__dirname, '..');
const CSS_DIR = path.join(ROOT, 'public', 'css');
const MAX_LINES = 500;
const ROOT_ENTRYPOINTS = ['base.css', 'index.css', 'dades.css', 'plan.css'];
const IMPORT_RE = /^[ \t]*@import[ \t]+(?:url\([ \t]*)?(?:"([^"]+)"|'([^']+)')[ \t]*\)?[ \t]*;[ \t]*$/gm;

const swSrc = fs.readFileSync(path.join(ROOT, 'public', 'sw.js'), 'utf8');
const swVerMatch = /const VERSION = '([^']+)';/.exec(swSrc);
assert.ok(swVerMatch, 'public/sw.js must define VERSION');
const VERSION = swVerMatch[1];

// Extract isVersionedAsset() from public/sw.js to verify real SW behavior.
const isVersionedMatch = /const isVersionedAsset = [\s\S]*?\n\};/.exec(swSrc);
assert.ok(isVersionedMatch, 'public/sw.js must define isVersionedAsset');
const swSandbox = { URL };
vm.runInNewContext(`const VERSION = ${JSON.stringify(VERSION)};\n${isVersionedMatch[0]}\nthis.isVersionedAsset = isVersionedAsset;`, swSandbox);
const { isVersionedAsset } = swSandbox;

function listAllCssFiles(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...listAllCssFiles(abs));
    else if (entry.isFile() && entry.name.endsWith('.css')) out.push(abs);
  }
  return out.sort();
}

console.log('🧪 Testing CSS architecture, line limits, and versioned @import rules...');

// 1. base.css contains zero screens/* imports.
{
  const baseCss = fs.readFileSync(path.join(CSS_DIR, 'base.css'), 'utf8');
  const screenImports = [...baseCss.matchAll(IMPORT_RE)]
    .map((m) => m[1] ?? m[2])
    .filter((spec) => /(?:^|\/)screens\//.test(spec));
  assert.deepEqual(screenImports, [], `base.css must not import screens/*: found ${screenImports.join(', ')}`);
  console.log('  ✓ public/css/base.css contains zero screens/* imports');
}

// 2. HTML page stylesheet links.
{
  const pageExpectations = [
    { page: 'index.html', expected: [`/css/base.css?v=${VERSION}`, `/css/index.css?v=${VERSION}`] },
    { page: 'dades.html', expected: [`/css/base.css?v=${VERSION}`, `/css/dades.css?v=${VERSION}`] },
    { page: 'plan.html', expected: [`/css/base.css?v=${VERSION}`, `/css/plan.css?v=${VERSION}`] },
    { page: 'fonts.html', expected: [`/css/base.css?v=${VERSION}`] },
    { page: 'sobre.html', expected: [`/css/base.css?v=${VERSION}`] }
  ];
  for (const { page, expected } of pageExpectations) {
    const html = fs.readFileSync(path.join(ROOT, 'public', page), 'utf8');
    const localLinks = [...html.matchAll(/<link\b[^>]*rel="stylesheet"[^>]*href="(\/css\/[^"]+)"[^>]*>/gi)]
      .map((m) => m[1]);
    assert.deepEqual(localLinks, expected, `${page} local CSS links must be ${expected.join(', ')}`);
  }
  console.log('  ✓ all 5 HTML pages load only their scoped CSS entrypoints at VERSION ' + VERSION);
}

// 3. No CSS file under public/css/ exceeds 500 lines.
{
  const allFiles = listAllCssFiles(CSS_DIR);
  const offenders = [];
  for (const abs of allFiles) {
    const content = fs.readFileSync(abs, 'utf8').replace(/\r\n/g, '\n');
    const lines = content.endsWith('\n') ? content.split('\n').length - 1 : content.split('\n').length;
    if (lines > MAX_LINES) {
      offenders.push(`${path.relative(ROOT, abs)} (${lines} lines)`);
    }
  }
  assert.deepEqual(offenders, [], `CSS files exceeding ${MAX_LINES} lines: ${offenders.join(', ')}`);
  console.log(`  ✓ all ${allFiles.length} CSS files under public/css/ are <= ${MAX_LINES} lines`);
}

// 4. Every relative @import in root entrypoints carries ?v=VERSION and passes isVersionedAsset().
{
  let totalImports = 0;
  for (const name of ROOT_ENTRYPOINTS) {
    const abs = path.join(CSS_DIR, name);
    const src = fs.readFileSync(abs, 'utf8');
    const specs = [...src.matchAll(IMPORT_RE)].map((m) => m[1] ?? m[2]);
    assert.ok(specs.length > 0, `public/css/${name} must declare at least one @import`);
    for (const spec of specs) {
      if (!/^\.{1,2}\//.test(spec)) continue;
      totalImports++;
      const resolvedUrl = new URL(spec, `https://arribo.example/css/${name}`);
      assert.equal(
        resolvedUrl.searchParams.get('v'),
        VERSION,
        `${name} @import "${spec}" must carry ?v=${VERSION}`
      );
      assert.equal(
        isVersionedAsset(resolvedUrl),
        true,
        `sw.js isVersionedAsset() must return true for ${resolvedUrl.pathname}${resolvedUrl.search}`
      );
    }
  }
  console.log(`  ✓ all ${totalImports} relative @import rules across ${ROOT_ENTRYPOINTS.length} entrypoints carry ?v=${VERSION} and pass isVersionedAsset()`);
}

// 5. bundleCss() resolves all 4 root entrypoints cleanly.
{
  for (const name of ROOT_ENTRYPOINTS) {
    const bundled = bundleCss(path.join(CSS_DIR, name));
    assert.ok(bundled.length > 0, `bundleCss(public/css/${name}) must be non-empty`);
    const withoutComments = bundled.replace(/\/\*[\s\S]*?\*\//g, '');
    assert.ok(!/(?:^|[;{}])\s*@import\b/i.test(withoutComments), `bundled ${name} must have zero remaining @import rules`);
  }
  console.log(`  ✓ bundleCss() resolves all ${ROOT_ENTRYPOINTS.length} root CSS entrypoints cleanly`);
}

// 6. index.css imports responsive.css after base component/screen sheets and before landing overrides.
{
  const indexCss = fs.readFileSync(path.join(CSS_DIR, 'index.css'), 'utf8');
  const indexImports = [...indexCss.matchAll(IMPORT_RE)]
    .map((m) => (m[1] ?? m[2]).split('?')[0]);
  const responsiveIdx = indexImports.indexOf('./screens/responsive.css');
  assert.ok(responsiveIdx >= 0, 'public/css/index.css must import ./screens/responsive.css');

  const mustPrecede = [
    './screens/command-strip.css',
    './components/network-map.css',
    './components/favorites-zone.css',
    './components/schematic.css',
    './screens/schedule-viewer-reorder.css'
  ];
  for (const spec of mustPrecede) {
    const idx = indexImports.indexOf(spec);
    assert.ok(idx >= 0, `public/css/index.css must import ${spec}`);
    assert.ok(
      responsiveIdx > idx,
      `public/css/index.css must import ./screens/responsive.css after ${spec} (got ${responsiveIdx} vs ${idx})`
    );
  }

  const mustFollow = [
    './screens/landing-desktop.css',
    './screens/landing-mobile.css'
  ];
  for (const spec of mustFollow) {
    const idx = indexImports.indexOf(spec);
    assert.ok(idx >= 0, `public/css/index.css must import ${spec}`);
    assert.ok(
      responsiveIdx < idx,
      `public/css/index.css must import ./screens/responsive.css before ${spec} (got ${responsiveIdx} vs ${idx})`
    );
  }

  console.log('  ✓ public/css/index.css imports ./screens/responsive.css after base sheets and before landing overrides');
}

console.log('🎉 ALL CSS ARCHITECTURE ASSERTIONS PASSED!');
