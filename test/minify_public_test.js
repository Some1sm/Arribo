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

  console.log(`✓ ${result.files} assets minified: ${result.bytesBefore} -> ${result.bytesAfter} bytes`);
} finally {
  fs.rmSync(scratch, { recursive: true, force: true });
}
