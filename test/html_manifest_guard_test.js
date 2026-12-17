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
const path = require('node:path');
const fl = require('./helpers/frontendLoader.cjs');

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
  const landingMobileCss = fl.read('public/css/screens/landing-mobile.css');

  const inlineRule = /\.about-inline-link\s*\{([^}]*)\}/.exec(landingMobileCss);
  assert.ok(inlineRule, '.about-inline-link rule must exist in landing-mobile.css');
  assert.match(inlineRule[1], /text-decoration\s*:\s*underline\s*;/, '.about-inline-link must have text-decoration: underline by default');
  assert.doesNotMatch(inlineRule[1], /text-decoration\s*:\s*none\s*;/, '.about-inline-link must not remove default underline');

  assert.match(
    landingMobileCss,
    /@media\s*\(max-width:\s*768px\)\s*\{[\s\S]*?\.about-mail-btn\s*\{[^}]*min-height\s*:\s*40px\s*;/,
    'landing-mobile.css must enforce min-height: 40px on .about-mail-btn for mobile viewports'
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

console.log('🎉 ALL HTML MANIFEST GUARD ASSERTIONS PASSED!');
