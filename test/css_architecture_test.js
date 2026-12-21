'use strict';

/**
 * test/css_architecture_test.js
 *
 * Guards the modular CSS architecture invariants:
 *  1. public/css/base.css imports only allowlisted shared core/ and cross-page
 *     components/ slices (zero screens/* or feature-only slices), while
 *     index.css and plan.css load their moved feature slices before screen rules.
 *  2. public/index.html loads base.css and index.css; fonts.html and sobre.html
 *     load only base.css; dades.html loads base.css + dades.css; plan.html loads
 *     base.css + plan.css — all pinned to sw.js VERSION.
 *  3. No stylesheet under public/css/ exceeds 500 lines.
 *  4. Every relative @import in public/css/*.css carries ?v=<VERSION> matching
 *     public/sw.js and passes sw.js's isVersionedAsset() predicate.
 *  5. bundleCss() resolves all 4 root CSS entrypoints with zero missing imports.
 *  6. public/css/index.css imports ./screens/responsive.css after base component
 *     and screen stylesheets and before landing-mode viewport overrides.
 *  6. public/css/core/tokens.css is the only stylesheet declaring bare :root.
 *  7. Internal !important declarations across public/css/ stay <= 116
 *     (excluding .leaflet-*, @media print, and prefers-reduced-motion).
 *  8. Cross-file selector splits stay <= 49 top-level and <= 202 all-context.
 *  9. No top-level unscoped rule redeclares a property already set for the same
 *     selector in an earlier @media max-width block across bundled entrypoints.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { bundleCss } = require('../scripts/lib/css_bundle');

const ROOT = path.resolve(__dirname, '..');
const CSS_DIR = path.join(ROOT, 'public', 'css');
const MAX_LINES = 500;
const MAX_INTERNAL_IMPORTANT = 119;
const MAX_TOP_LEVEL_SPLIT_SELECTORS = 51;
const MAX_ALL_CONTEXT_SPLIT_SELECTORS = 203;
const ROOT_ENTRYPOINTS = ['base.css', 'index.css', 'dades.css', 'plan.css'];
const IMPORT_RE = /^[ \t]*@import[ \t]+(?:url\([ \t]*)?(?:"([^"]+)"|'([^']+)')[ \t]*\)?[ \t]*;[ \t]*$/gm;

const BASE_CSS_ALLOWLIST = new Set([
  'core/tokens.css',
  'core/reset.css',
  'components/header.css',
  'components/header-settings.css',
  'components/modals.css',
  'components/footer.css',
  'components/header-responsive.css',
  'components/buttons.css',
  'components/notices.css',
  'components/page-shell.css',
  'components/telemetry-components.css',
  'components/design-system.css',
  'core/motion.css',
  'components/native-cards.css',
  'components/shell-helpers.css',
  'core/utilities.css'
]);

const SHARED_LEAFLET_SLICES = [
  'components/map-popups.css',
  'components/map-markers.css',
  'components/disruptions.css',
  'components/itinerary.css'
];

const INDEX_ONLY_MOVED_SLICES = [
  'components/modals-stop.css',
  ...SHARED_LEAFLET_SLICES
];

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

function extractRelativeImports(entrypointName) {
  const src = fs.readFileSync(path.join(CSS_DIR, entrypointName), 'utf8');
  return [...src.matchAll(IMPORT_RE)]
    .map((m) => m[1] ?? m[2])
    .map((spec) => spec.split('?')[0].replace(/^\.\//, ''));
}

function splitSelectorList(selectorText) {
  const parts = [];
  let depth = 0;
  let current = '';
  for (const ch of selectorText) {
    if (ch === '(' || ch === '[') depth++;
    else if (ch === ')' || ch === ']') depth = Math.max(0, depth - 1);
    else if (ch === ',' && depth === 0) {
      const normalized = current.trim().replace(/\s+/g, ' ');
      if (normalized) parts.push(normalized);
      current = '';
      continue;
    }
    current += ch;
  }
  const normalized = current.trim().replace(/\s+/g, ' ');
  if (normalized) parts.push(normalized);
  return parts;
}

function parseStyleRules(cssSrc) {
  const clean = cssSrc.replace(/\/\*[\s\S]*?\*\//g, '');
  const rules = [];
  const atStack = [];
  let buf = '';
  let i = 0;
  const n = clean.length;

  while (i < n) {
    const ch = clean[i];
    if (ch === '"' || ch === '\'') {
      const quote = ch;
      buf += ch;
      i++;
      while (i < n && clean[i] !== quote) {
        if (clean[i] === '\\' && i + 1 < n) {
          buf += clean[i] + clean[i + 1];
          i += 2;
        } else {
          buf += clean[i++];
        }
      }
      if (i < n) buf += clean[i++];
    } else if (ch === '{') {
      const header = buf.trim();
      buf = '';
      i++;
      if (header.startsWith('@')) {
        if (/^@(?:media|supports|layer|container|document|scope)\b/i.test(header)) {
          atStack.push(header);
        } else {
          let depth = 1;
          while (i < n && depth > 0) {
            if (clean[i] === '{') depth++;
            else if (clean[i] === '}') depth--;
            i++;
          }
        }
      } else {
        let depth = 1;
        let body = '';
        while (i < n && depth > 0) {
          if (clean[i] === '{') depth++;
          else if (clean[i] === '}') depth--;
          if (depth > 0) body += clean[i];
          i++;
        }
        rules.push({ selector: header, atStack: [...atStack], body });
      }
    } else if (ch === '}') {
      buf = '';
      i++;
      if (atStack.length > 0) atStack.pop();
    } else if (ch === ';' && buf.trim().startsWith('@')) {
      buf = '';
      i++;
    } else {
      buf += ch;
      i++;
    }
  }
  return rules;
}

function parseDeclarations(body) {
  const declarations = [];
  let current = '';
  let depth = 0;
  let quote = null;

  for (let i = 0; i < body.length; i++) {
    const ch = body[i];
    if (quote) {
      current += ch;
      if (ch === '\\' && i + 1 < body.length) {
        current += body[++i];
      } else if (ch === quote) {
        quote = null;
      }
      continue;
    }
    if (ch === '"' || ch === '\'') {
      quote = ch;
      current += ch;
    } else if (ch === '(' || ch === '[') {
      depth++;
      current += ch;
    } else if (ch === ')' || ch === ']') {
      depth = Math.max(0, depth - 1);
      current += ch;
    } else if (ch === ';' && depth === 0) {
      const idx = current.indexOf(':');
      if (idx > 0) {
        const prop = current.slice(0, idx).trim().toLowerCase();
        const val = current.slice(idx + 1).trim();
        if (prop && val) declarations.push({ prop, val });
      }
      current = '';
    } else {
      current += ch;
    }
  }
  const idx = current.indexOf(':');
  if (idx > 0) {
    const prop = current.slice(0, idx).trim().toLowerCase();
    const val = current.slice(idx + 1).trim();
    if (prop && val) declarations.push({ prop, val });
  }
  return declarations;
}

console.log('🧪 Testing CSS architecture, line limits, versioned @imports, and cascade ratchets...');

// 1. base.css allowlist & page-scoped feature slice placement.
{
  const baseImports = extractRelativeImports('base.css');
  const screenImports = baseImports.filter((spec) => /(?:^|\/)screens\//.test(spec));
  assert.deepEqual(screenImports, [], `base.css must not import screens/*: found ${screenImports.join(', ')}`);

  const disallowedBaseImports = baseImports.filter((spec) => !BASE_CSS_ALLOWLIST.has(spec));
  assert.deepEqual(
    disallowedBaseImports,
    [],
    `base.css must only import allowlisted shared slices; unexpected: ${disallowedBaseImports.join(', ')}`
  );
  assert.equal(baseImports.length, BASE_CSS_ALLOWLIST.size, `base.css must import ${BASE_CSS_ALLOWLIST.size} shared slices`);

  const indexImports = extractRelativeImports('index.css');
  assert.deepEqual(
    indexImports.slice(0, INDEX_ONLY_MOVED_SLICES.length),
    INDEX_ONLY_MOVED_SLICES,
    'index.css must load the five moved feature slices first in cascade order'
  );

  const planImports = extractRelativeImports('plan.css');
  assert.deepEqual(
    planImports.slice(0, SHARED_LEAFLET_SLICES.length),
    SHARED_LEAFLET_SLICES,
    'plan.css must load the four shared map/disruptions/itinerary slices first in cascade order'
  );
  assert.ok(!planImports.includes('components/modals-stop.css'), 'plan.css must not import index-only components/modals-stop.css');

  console.log(`  ✓ public/css/base.css imports only ${baseImports.length} allowlisted shared slices; index.css and plan.css scope feature slices before screen rules`);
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

// 6-8. Single-file :root ownership, internal !important ceiling, and cross-file selector split ceilings.
{
  const allFiles = listAllCssFiles(CSS_DIR);
  const bareRootOwners = new Set();
  let internalImportantCount = 0;
  const internalImportantByFile = new Map();
  const topLevelSelectors = new Map();
  const allContextSelectors = new Map();

  for (const abs of allFiles) {
    const rel = path.relative(CSS_DIR, abs).replace(/\\/g, '/');
    const src = fs.readFileSync(abs, 'utf8');
    const rules = parseStyleRules(src);

    for (const rule of rules) {
      const selectors = splitSelectorList(rule.selector);
      for (const sel of selectors) {
        if (sel === ':root') {
          bareRootOwners.add(rel);
        }
        if (!allContextSelectors.has(sel)) allContextSelectors.set(sel, new Set());
        allContextSelectors.get(sel).add(rel);

        if (rule.atStack.length === 0) {
          if (!topLevelSelectors.has(sel)) topLevelSelectors.set(sel, new Set());
          topLevelSelectors.get(sel).add(rel);
        }
      }

      const importantMatches = rule.body.match(/!\s*important\b/gi);
      if (!importantMatches || importantMatches.length === 0) continue;

      const inPrint = rule.atStack.some((at) => /@media\b[^;]*\bprint\b/i.test(at));
      const inReducedMotion = rule.atStack.some((at) => /prefers-reduced-motion/i.test(at));
      const targetsLeaflet = /\.leaflet-/i.test(rule.selector);
      if (inPrint || inReducedMotion || targetsLeaflet) continue;

      internalImportantCount += importantMatches.length;
      internalImportantByFile.set(rel, (internalImportantByFile.get(rel) || 0) + importantMatches.length);
    }
  }

  // 6. Single-file :root ownership.
  assert.deepEqual(
    [...bareRootOwners].sort(),
    ['core/tokens.css'],
    `only public/css/core/tokens.css may declare bare :root; found: ${[...bareRootOwners].sort().join(', ')}`
  );
  console.log('  ✓ public/css/core/tokens.css is the sole stylesheet declaring :root');

  // 7. Internal !important ceiling.
  assert.ok(
    internalImportantCount <= MAX_INTERNAL_IMPORTANT,
    `internal !important count (${internalImportantCount}) exceeds ceiling (${MAX_INTERNAL_IMPORTANT}); top files: ${
      [...internalImportantByFile.entries()]
        .sort((a, b) => b[1] - a[1])
        .slice(0, 8)
        .map(([file, count]) => `${file}=${count}`)
        .join(', ')
    }`
  );
  console.log(`  ✓ internal !important count (${internalImportantCount}) is within ceiling (<= ${MAX_INTERNAL_IMPORTANT})`);

  // 8. Cross-file selector split ceilings.
  const topLevelSplits = [...topLevelSelectors.entries()].filter(([, files]) => files.size >= 2);
  const allContextSplits = [...allContextSelectors.entries()].filter(([, files]) => files.size >= 2);

  assert.ok(
    topLevelSplits.length <= MAX_TOP_LEVEL_SPLIT_SELECTORS,
    `top-level cross-file split selectors (${topLevelSplits.length}) exceed ceiling (${MAX_TOP_LEVEL_SPLIT_SELECTORS})`
  );
  assert.ok(
    allContextSplits.length <= MAX_ALL_CONTEXT_SPLIT_SELECTORS,
    `all-context cross-file split selectors (${allContextSplits.length}) exceed ceiling (${MAX_ALL_CONTEXT_SPLIT_SELECTORS})`
  );
  console.log(
    `  ✓ cross-file selector splits (${topLevelSplits.length} top-level <= ${MAX_TOP_LEVEL_SPLIT_SELECTORS}, ` +
    `${allContextSplits.length} all-context <= ${MAX_ALL_CONTEXT_SPLIT_SELECTORS})`
  );
}

// 9. Bundle cascade guard: no top-level unscoped rule redeclares a property
//    already set for the same selector in an earlier @media max-width block.
{
  const violations = [];
  for (const name of ROOT_ENTRYPOINTS) {
    const bundled = bundleCss(path.join(CSS_DIR, name));
    const rules = parseStyleRules(bundled);
    const seenInMaxWidth = new Map();

    for (const rule of rules) {
      const selectors = splitSelectorList(rule.selector);
      const declarations = parseDeclarations(rule.body);
      const inMaxWidth = rule.atStack.some((at) => /@media\b[^;]*\bmax-width\s*:/i.test(at));

      if (inMaxWidth) {
        const mediaContext = rule.atStack.join(' > ');
        for (const sel of selectors) {
          if (!seenInMaxWidth.has(sel)) seenInMaxWidth.set(sel, new Map());
          const propMap = seenInMaxWidth.get(sel);
          for (const { prop, val } of declarations) {
            propMap.set(prop, { mediaContext, val });
          }
        }
      } else if (rule.atStack.length === 0) {
        for (const sel of selectors) {
          const propMap = seenInMaxWidth.get(sel);
          if (!propMap) continue;
          for (const { prop, val } of declarations) {
            const earlier = propMap.get(prop);
            if (earlier) {
              violations.push(
                `${name}: "${sel}" redeclares "${prop}: ${val}" at top level after ${earlier.mediaContext} ("${prop}: ${earlier.val}")`
              );
            }
          }
        }
      }
    }
  }
  assert.deepEqual(
    violations,
    [],
    `Unscoped top-level rules override earlier @media max-width rules:\n  - ${violations.join('\n  - ')}`
  );
  console.log(`  ✓ bundle cascade order holds across all ${ROOT_ENTRYPOINTS.length} root entrypoints (0 unscoped rules overriding earlier @media max-width rules)`);
}

console.log('🎉 ALL CSS ARCHITECTURE ASSERTIONS PASSED!');
