'use strict';

/**
 * test/minify_public_test.js
 *
 * The Docker image serves esbuild-bundled and minified copies of public/js
 * and public/css (scripts/minify_public.js). On a temporary copy of public/,
 * verifies that the 5 screen entrypoints + lazy locale dictionaries bundle and
 * parse cleanly, intermediate JS modules and CSS subdirectories are removed,
 * total size shrinks, HTML/sw.js/manifest stay byte-identical, and that the
 * source public/ directory is refused.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { minifyPublicDir } = require('../scripts/minify_public');
const { bundleCss } = require('../scripts/lib/css_bundle');
const { SCREEN_ENTRYPOINTS, LAZY_LOCALE_MODULES, checkEsmSyntax } = require('../scripts/lib/js_bundle');

const SOURCE = path.join(__dirname, '..', 'public');

function byName(a, b) {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

function cssEntrypoints(root) {
  return fs.readdirSync(path.join(root, 'css'), { withFileTypes: true })
    .sort(byName)
    .filter((entry) => entry.isFile() && entry.name.endsWith('.css'))
    .map((entry) => path.join('css', entry.name));
}

function listJsRel(root) {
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

const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-minify-'));
try {
  const copy = path.join(scratch, 'public');
  fs.cpSync(SOURCE, copy, { recursive: true });

  const cssFiles = cssEntrypoints(SOURCE);
  const expectedJs = [...SCREEN_ENTRYPOINTS, ...LAZY_LOCALE_MODULES].sort();
  const result = minifyPublicDir(copy);
  assert.equal(result.files, expectedJs.length + cssFiles.length, 'every screen bundle, lazy locale, and CSS entrypoint must be processed');
  assert.ok(result.bytesAfter < result.bytesBefore, 'minified total must be smaller');

  assert.deepEqual(listJsRel(copy).sort(), expectedJs, 'only bundled screen entrypoints and lazy locales should remain under js/');

  for (const rel of expectedJs) {
    const minified = fs.readFileSync(path.join(copy, rel), 'utf8');
    assert.ok(minified.length > 0, `${rel} must be non-empty`);
    checkEsmSyntax(minified, rel);
  }

  for (const rel of LAZY_LOCALE_MODULES) {
    const original = fs.readFileSync(path.join(SOURCE, rel), 'utf8');
    const minified = fs.readFileSync(path.join(copy, rel), 'utf8');
    assert.ok(minified.length < original.length, `${rel} must shrink`);
  }

  for (const rel of cssFiles) {
    const minified = fs.readFileSync(path.join(copy, rel), 'utf8');
    const bundled = bundleCss(path.join(SOURCE, rel));
    assert.ok(minified.length < bundled.length, `${rel} must shrink relative to bundled CSS`);
    const withoutComments = minified.replace(/\/\*[\s\S]*?\*\//g, '');
    assert.ok(!/(?:^|[;{}])\s*@import\b/i.test(withoutComments), `${rel} must not contain active @import`);
  }

  const remainingCssDirs = fs.readdirSync(path.join(copy, 'css'), { withFileTypes: true }).filter((e) => e.isDirectory());
  assert.equal(remainingCssDirs.length, 0, 'CSS module subdirectories must be removed from the minified copy');

  for (const rel of ['index.html', 'plan.html', 'dades.html', 'fonts.html', 'sobre.html', 'sw.js', 'manifest.webmanifest']) {
    assert.ok(
      fs.readFileSync(path.join(copy, rel)).equals(fs.readFileSync(path.join(SOURCE, rel))),
      `${rel} must stay byte-identical`
    );
  }

  assert.throws(() => minifyPublicDir(SOURCE), /refusing to minify the source public\/ directory/);

  console.log(`✓ ${result.files} assets bundled/minified: ${result.bytesBefore} -> ${result.bytesAfter} bytes`);
} finally {
  fs.rmSync(scratch, { recursive: true, force: true });
}
