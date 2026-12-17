'use strict';

/**
 * test/minify_public_test.js
 *
 * The Docker image serves esbuild-minified copies of public/js and public/css
 * (scripts/minify_public.js). On a temporary copy of public/, verifies that every
 * file shrinks, every script still parses, every top-level name the pages share
 * survives unrenamed, HTML/sw.js/manifest stay byte-identical, and that the
 * source public/ directory is refused.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const vm = require('node:vm');
const { minifyPublicDir } = require('../scripts/minify_public');
const { bundleCss } = require('../scripts/lib/css_bundle');
const fl = require('./helpers/frontendLoader.cjs');

const SOURCE = path.join(__dirname, '..', 'public');
const TOP_LEVEL = /^(?:async\s+)?(?:class|function\*?|const|let|var)\s+([A-Za-z_$][\w$]*)/gm;

function byName(a, b) {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

function assets(root) {
  const out = [];
  function walkJs(dir, prefix) {
    for (const entry of fs.readdirSync(path.join(root, dir), { withFileTypes: true }).sort(byName)) {
      const rel = path.join(prefix, entry.name);
      if (entry.isDirectory()) walkJs(rel, rel);
      else if (entry.isFile() && entry.name.endsWith('.js')) out.push(rel);
    }
  }
  walkJs('js', 'js');
  for (const entry of fs.readdirSync(path.join(root, 'css'), { withFileTypes: true }).sort(byName)) {
    if (entry.isFile() && entry.name.endsWith('.css')) {
      out.push(path.join('css', entry.name));
    }
  }
  return out;
}

function hasWord(code, name) {
  const escaped = name.replace(/\$/g, '\\$');
  return new RegExp(`(?<![\\w$])${escaped}(?![\\w$])`).test(code);
}

const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-minify-'));
try {
  const copy = path.join(scratch, 'public');
  fs.cpSync(SOURCE, copy, { recursive: true });

  const files = assets(SOURCE);
  const result = minifyPublicDir(copy);
  assert.equal(result.files, files.length, 'every js/css asset must be minified');
  assert.ok(result.bytesAfter < result.bytesBefore, 'minified total must be smaller');

  for (const rel of files) {
    const minified = fs.readFileSync(path.join(copy, rel), 'utf8');
    if (rel.endsWith('.js')) {
      const original = fs.readFileSync(path.join(SOURCE, rel), 'utf8');
      assert.ok(minified.length < original.length, `${rel} must shrink`);
      new vm.Script(minified, { filename: rel });
      for (const [, name] of original.matchAll(TOP_LEVEL)) {
        assert.ok(hasWord(minified, name), `${rel} must keep top-level name ${name}`);
      }
    } else {
      const bundled = bundleCss(path.join(SOURCE, rel));
      assert.ok(minified.length < bundled.length, `${rel} must shrink relative to bundled CSS`);
      const withoutComments = minified.replace(/\/\*[\s\S]*?\*\//g, '');
      assert.ok(!/(?:^|[;{}])\s*@import\b/i.test(withoutComments), `${rel} must not contain active @import`);
    }
  }

  const remainingCssDirs = fs.readdirSync(path.join(copy, 'css'), { withFileTypes: true }).filter((e) => e.isDirectory());
  assert.equal(remainingCssDirs.length, 0, 'CSS module subdirectories must be removed from the minified copy');

  const untouchedFiles = [
    ...fl.HTML_PAGE_FILES.map(f => f.replace(/^public\//, '')),
    'sw.js',
    'manifest.webmanifest'
  ];
  for (const rel of untouchedFiles) {
    assert.ok(
      fs.readFileSync(path.join(copy, rel)).equals(fs.readFileSync(path.join(SOURCE, rel))),
      `${rel} must stay byte-identical`
    );
  }

  assert.throws(() => minifyPublicDir(SOURCE), /refusing to minify the source public\/ directory/);

  console.log(`✓ ${result.files} assets minified: ${result.bytesBefore} -> ${result.bytesAfter} bytes`);
} finally {
  fs.rmSync(scratch, { recursive: true, force: true });
}
