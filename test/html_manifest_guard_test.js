'use strict';

/**
 * test/html_manifest_guard_test.js
 *
 * Ensures every .html file under public/ is registered in the shared manifest
 * in test/helpers/frontendLoader.cjs so cross-page suites never silently omit
 * new standalone pages, and guards /sobre accessibility invariants.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const fl = require('./helpers/frontendLoader.cjs');
const {
  parseLocalScriptPaths,
  findSharedScriptOrderErrors
} = require('../scripts/lib/html_scripts');

const ok = msg => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing HTML page manifest guard and /sobre accessibility invariants...');

// 1. Every .html file in public/ appears in HTML_PAGE_MANIFEST (and vice versa).
{
  const discovered = fl.listHtmlFiles();
  const registered = [...fl.HTML_PAGE_FILES].sort();

  const missingFromManifest = discovered.filter(f => !registered.includes(f));
  const missingOnDisk = registered.filter(f => !discovered.includes(f));

  assert.deepEqual(
    missingFromManifest,
    [],
    `Unindexed HTML files under public/ must be registered in test/helpers/frontendLoader.cjs HTML_PAGE_MANIFEST: ${missingFromManifest.join(', ')}`
  );
  assert.deepEqual(
    missingOnDisk,
    [],
    `HTML_PAGE_MANIFEST entries missing on disk: ${missingOnDisk.join(', ')}`
  );
  assert.deepEqual(discovered, registered, 'HTML_PAGE_FILES must match all .html files under public/');
  ok(`all ${discovered.length} public/*.html files are registered in HTML_PAGE_MANIFEST`);
}

// 2. Manifest entries declare valid routes, aliases, minI18nKeys, and existing static init scripts.
{
  const seenFiles = new Set();
  const seenRoutes = new Set();
  for (const entry of fl.HTML_PAGE_MANIFEST) {
    assert.ok(!seenFiles.has(entry.file), `duplicate manifest file: ${entry.file}`);
    seenFiles.add(entry.file);
    assert.ok(!seenRoutes.has(entry.canonicalRoute), `duplicate canonicalRoute: ${entry.canonicalRoute}`);
    seenRoutes.add(entry.canonicalRoute);
    assert.equal(entry.canonicalRoute, `/${entry.file.replace(/^public\//, '')}`, `${entry.file} canonicalRoute must match file path`);
    assert.ok(Array.isArray(entry.aliases) && entry.aliases.includes(entry.canonicalRoute), `${entry.file} aliases must include ${entry.canonicalRoute}`);
    assert.ok(Number.isInteger(entry.minI18nKeys) && entry.minI18nKeys > 0, `${entry.file} must specify positive minI18nKeys`);
    if (entry.staticInitScript) {
      assert.ok(
        fs.existsSync(path.resolve(fl.ROOT, entry.staticInitScript)),
        `${entry.file} staticInitScript must exist: ${entry.staticInitScript}`
      );
    }
  }
  assert.ok(
    fl.STATIC_PAGE_INIT_SCRIPTS.some(item => item.script === fl.SOURCES_FILE),
    'STATIC_PAGE_INIT_SCRIPTS must include sources.js'
  );
  assert.ok(
    fl.STATIC_PAGE_INIT_SCRIPTS.some(item => item.script === fl.ABOUT_FILE),
    'STATIC_PAGE_INIT_SCRIPTS must include about.js'
  );
  ok('HTML_PAGE_MANIFEST metadata and static init scripts are valid');
}

// 3. /sobre accessibility invariants: underlined inline link, no .btn-sm on social links, 40px mobile touch targets.
{
  const sobreHtml = fl.read('public/sobre.html');
  const landingMobileCss = fl.read('public/css/components/page-shell.css');

  const inlineRule = /\.about-inline-link\s*\{([^}]*)\}/.exec(landingMobileCss);
  assert.ok(inlineRule, '.about-inline-link rule must exist in page-shell.css');
  assert.match(inlineRule[1], /text-decoration\s*:\s*underline\s*;/, '.about-inline-link must have text-decoration: underline by default');
  assert.doesNotMatch(inlineRule[1], /text-decoration\s*:\s*none\s*;/, '.about-inline-link must not remove default underline');

  assert.match(
    landingMobileCss,
    /@media\s*\(max-width:\s*768px\)\s*\{[\s\S]*?\.about-mail-btn\s*\{[^}]*min-height\s*:\s*40px\s*;/,
    'page-shell.css must enforce min-height: 40px on .about-mail-btn for mobile viewports'
  );

  const socialBlock = /<div class="about-social-row">([\s\S]*?)<\/div>/.exec(sobreHtml);
  assert.ok(socialBlock, 'public/sobre.html must contain .about-social-row');
  const socialLinks = [...socialBlock[1].matchAll(/<a\b[^>]*class="([^"]*)"[^>]*>/g)].map(m => m[1]);
  assert.equal(socialLinks.length, 3, 'public/sobre.html must have 3 social links');
  for (const cls of socialLinks) {
    assert.ok(!/\bbtn-sm\b/.test(cls), `social link must not use .btn-sm (got "${cls}")`);
    assert.ok(/\bbtn\b/.test(cls) && /\babout-mail-btn\b/.test(cls), `social link must use .btn and .about-mail-btn (got "${cls}")`);
  }

  // Raw Catalan fallback mailto hrefs and data-i18n-href attributes stay intact.
  assert.match(
    sobreHtml,
    /href="mailto:suport@arribo\.cat\?subject=Incid%C3%A8ncia%20Arribo!"\s+data-i18n-href="about\.supportMailto"/,
    'public/sobre.html support mailto link must keep Catalan fallback href and data-i18n-href'
  );
  assert.match(
    sobreHtml,
    /href="mailto:contacte@arribo\.cat\?subject=Contacte%20Arribo!"\s+data-i18n-href="about\.generalMailto"/,
    'public/sobre.html general mailto link must keep Catalan fallback href and data-i18n-href'
  );

  ok('/sobre inline link underline, social button touch targets, and mailto i18n wiring verified');
}

// 4. Derived frontendLoader.cjs groups are non-empty, match HTML order, and cover every non-locale script in public/js/.
{
  const derivedGroups = {
    SHARED_UTILS_FILES: { files: fl.SHARED_UTILS_FILES, page: 'public/index.html' },
    MAP_FILES: { files: fl.MAP_FILES, page: 'public/index.html' },
    NETWORK_MAP_FILES: { files: fl.NETWORK_MAP_FILES, page: 'public/index.html' },
    OBSERVATORI_CORE_FILES: { files: fl.OBSERVATORI_CORE_FILES, page: 'public/dades.html' },
    PLANNER_CORE_FILES: { files: fl.PLANNER_CORE_FILES, page: 'public/plan.html' },
    MAIN_APP_CORE_FILES: { files: fl.MAIN_APP_CORE_FILES, page: 'public/index.html' }
  };

  for (const [name, { files, page }] of Object.entries(derivedGroups)) {
    assert.ok(Array.isArray(files) && files.length > 0, `${name} must be a non-empty derived array`);
    const pageScripts = fl.getPageScripts(page);
    const pageOrder = pageScripts.filter((s) => files.includes(s));
    assert.deepEqual(files, pageOrder, `${name} must match the exact script order in ${page}`);
  }

  for (const pageFile of fl.HTML_PAGE_FILES) {
    const scripts = fl.HTML_PAGE_SCRIPTS[pageFile];
    assert.ok(Array.isArray(scripts) && scripts.length > 0, `HTML_PAGE_SCRIPTS[${pageFile}] must be non-empty`);
    assert.deepEqual(fl.getPageScripts(pageFile), [...scripts], `getPageScripts(${pageFile}) must match HTML_PAGE_SCRIPTS`);
  }

  const coveredByLoader = new Set([
    ...fl.SHARED_UTILS_FILES,
    ...fl.MAP_FILES,
    ...fl.NETWORK_MAP_FILES,
    ...fl.OBSERVATORI_CORE_FILES,
    fl.OBSERVATORI_BOOT_FILE,
    ...fl.PLANNER_CORE_FILES,
    fl.PLANNER_BOOT_FILE,
    ...fl.MAIN_APP_CORE_FILES,
    fl.MAIN_APP_BOOT_FILE,
    fl.STORAGE_FILE,
    fl.REQUESTS_FILE,
    fl.PWA_FILE,
    fl.I18N_ENGINE_FILE,
    fl.STOP_FEATURES_FILE,
    fl.JOURNEYS_FILE,
    fl.JOURNEY_CONTROLS_FILE,
    fl.OPERATORS_FILE,
    fl.SOURCES_FILE,
    fl.ABOUT_FILE
  ]);

  const nonLocaleJsFiles = fl.listJsFiles().filter(
    (rel) => !/^public\/js\/i18n\/[^/]+\/[^/]+\.js$/.test(rel)
  );
  const uncoveredByLoader = nonLocaleJsFiles.filter((rel) => !coveredByLoader.has(rel));
  assert.deepEqual(
    uncoveredByLoader,
    [],
    `Non-locale scripts under public/js/ must be covered by frontendLoader.cjs exports: ${uncoveredByLoader.join(', ')}`
  );
  ok(`all ${Object.keys(derivedGroups).length} derived frontendLoader.cjs groups are non-empty and cover all ${nonLocaleJsFiles.length} non-locale scripts`);
}

// 5. Cross-page shared script order and HTML-to-disk coverage audit (plus self-tests).
function walkJsFiles(rootDir) {
  const jsRoot = path.join(rootDir, 'public', 'js');
  if (!fs.existsSync(jsRoot)) return [];
  const out = [];
  function walk(dir) {
    const entries = fs.readdirSync(dir, { withFileTypes: true })
      .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    for (const entry of entries) {
      const abs = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(abs);
      else if (entry.isFile() && entry.name.endsWith('.js')) {
        out.push(path.relative(rootDir, abs).split(path.sep).join('/'));
      }
    }
  }
  walk(jsRoot);
  return out;
}

function auditHtmlScriptCoverageAndOrder(rootDir, htmlFiles) {
  const errors = [];
  const pageEntries = [];
  const referencedInHtml = new Set();

  for (const htmlRel of htmlFiles) {
    const html = fs.readFileSync(path.join(rootDir, htmlRel), 'utf8');
    const scripts = parseLocalScriptPaths(html);
    if (scripts.length === 0) {
      errors.push(`${htmlRel} has no local <script defer src="/js/..."> tags`);
    }
    pageEntries.push({ page: htmlRel, scripts });
    for (const scriptRel of scripts) {
      referencedInHtml.add(scriptRel);
      if (!fs.existsSync(path.join(rootDir, scriptRel))) {
        errors.push(`${htmlRel} references missing script: ${scriptRel}`);
      }
    }
  }

  errors.push(...findSharedScriptOrderErrors(pageEntries));

  // On-demand secondary locales (es/en) are loaded dynamically by the i18n engine;
  // every other script under public/js/ must be referenced by at least one HTML page.
  const diskJsFiles = walkJsFiles(rootDir).filter(
    (rel) => !/^public\/js\/i18n\/[^/]+\/(?:es|en)\.js$/.test(rel)
  );
  for (const rel of diskJsFiles) {
    if (!referencedInHtml.has(rel)) {
      errors.push(`Orphaned script not loaded by any HTML page: ${rel}`);
    }
  }

  return errors;
}

{
  const repoErrors = auditHtmlScriptCoverageAndOrder(fl.ROOT, fl.HTML_PAGE_FILES);
  assert.deepEqual(
    repoErrors,
    [],
    `HTML script coverage/order violations:\n- ${repoErrors.join('\n- ')}`
  );
  ok('all 5 public/*.html pages agree on shared script order and have zero orphaned public/js/ files');
}

// 6. Self-tests for cross-page script order divergence and orphaned public/js/ detection.
{
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-html-guard-'));
  const writeFixture = (rel, content) => {
    const abs = path.join(tmpDir, rel);
    fs.mkdirSync(path.dirname(abs), { recursive: true });
    fs.writeFileSync(abs, content, 'utf8');
  };
  try {
    writeFixture('public/js/shared/pwa.js', '(function () {})();\n');
    writeFixture('public/js/shared/requests.js', '(function () {})();\n');
    writeFixture('public/js/screens/a/page-a.js', '(function () {})();\n');
    writeFixture('public/js/screens/b/page-b.js', '(function () {})();\n');
    writeFixture('public/js/i18n/common/es.js', '(function () {})();\n');
    writeFixture(
      'public/a.html',
      [
        '  <script defer src="/js/shared/pwa.js?v=1"></script>',
        '  <script defer src="/js/shared/requests.js?v=1"></script>',
        '  <script defer src="/js/screens/a/page-a.js?v=1"></script>',
        ''
      ].join('\n')
    );
    writeFixture(
      'public/b.html',
      [
        '  <script defer src="/js/shared/pwa.js?v=1"></script>',
        '  <script defer src="/js/shared/requests.js?v=1"></script>',
        '  <script defer src="/js/screens/b/page-b.js?v=1"></script>',
        ''
      ].join('\n')
    );

    const fixturePages = ['public/a.html', 'public/b.html'];
    assert.deepEqual(auditHtmlScriptCoverageAndOrder(tmpDir, fixturePages), [], 'clean fixture must pass');

    // 6a. Cross-page shared script order divergence must fail
    writeFixture(
      'public/b.html',
      [
        '  <script defer src="/js/shared/requests.js?v=1"></script>',
        '  <script defer src="/js/shared/pwa.js?v=1"></script>',
        '  <script defer src="/js/screens/b/page-b.js?v=1"></script>',
        ''
      ].join('\n')
    );
    const orderErrs = auditHtmlScriptCoverageAndOrder(tmpDir, fixturePages);
    assert.ok(
      orderErrs.some((e) => e.includes('Cross-page shared script order mismatch') && e.includes('public/b.html')),
      `expected cross-page order mismatch error, got: ${orderErrs.join('; ')}`
    );

    // Restore clean b.html
    writeFixture(
      'public/b.html',
      [
        '  <script defer src="/js/shared/pwa.js?v=1"></script>',
        '  <script defer src="/js/shared/requests.js?v=1"></script>',
        '  <script defer src="/js/screens/b/page-b.js?v=1"></script>',
        ''
      ].join('\n')
    );

    // 6b. Orphaned public/js/ file not referenced by any HTML page must fail
    writeFixture('public/js/shared/orphan-module.js', '(function () {})();\n');
    const orphanErrs = auditHtmlScriptCoverageAndOrder(tmpDir, fixturePages);
    assert.ok(
      orphanErrs.some((e) => e.includes('Orphaned script') && e.includes('public/js/shared/orphan-module.js')),
      `expected orphaned script error, got: ${orphanErrs.join('; ')}`
    );

    ok('self-tests fail on cross-page shared script order divergence and orphaned public/js/ files');
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

console.log('🎉 ALL HTML MANIFEST GUARD ASSERTIONS PASSED!');
