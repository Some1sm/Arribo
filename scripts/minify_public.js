'use strict';

/**
 * scripts/minify_public.js
 *
 * Minifies a COPY of public/ in place: every *.js inside <dir>/js (recursively)
 * and the top-level *.css entrypoints inside <dir>/css (with @import slices
 * bundled via css_bundle.js before minifying, and CSS module subdirectories
 * removed afterwards). HTML files, sw.js and the manifest are left untouched.
 * The repository's own public/ directory is refused, so the readable sources
 * are never overwritten. Used by the Dockerfile asset stage.
 *
 * esbuild's transform API keeps top-level names (classes, functions, globals)
 * unrenamed, which the pages rely on because they share them across scripts.
 *
 * Usage: node scripts/minify_public.js <publicDir>
 */

const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const esbuild = require('esbuild');
const { bundleCss } = require('./lib/css_bundle');

const SOURCE_PUBLIC = path.resolve(__dirname, '..', 'public');

function samePath(a, b) {
  return process.platform === 'win32' ? a.toLowerCase() === b.toLowerCase() : a === b;
}

function byName(a, b) {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

function listJsTargets(root) {
  const targets = [];
  const jsDir = path.join(root, 'js');
  if (!fs.existsSync(jsDir)) return targets;
  function walk(dir) {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true }).sort(byName)) {
      const file = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(file);
      else if (entry.isFile() && entry.name.endsWith('.js')) targets.push(file);
    }
  }
  walk(jsDir);
  return targets;
}

function listCssEntrypoints(root) {
  const cssDir = path.join(root, 'css');
  if (!fs.existsSync(cssDir)) return [];
  return fs.readdirSync(cssDir, { withFileTypes: true })
    .sort(byName)
    .filter((entry) => entry.isFile() && entry.name.endsWith('.css'))
    .map((entry) => path.join(cssDir, entry.name));
}

function removeCssSubdirs(root) {
  const cssDir = path.join(root, 'css');
  if (!fs.existsSync(cssDir)) return;
  for (const entry of fs.readdirSync(cssDir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      fs.rmSync(path.join(cssDir, entry.name), { recursive: true, force: true });
    }
  }
}

function minifyPublicDir(dir) {
  const root = path.resolve(dir);
  if (samePath(root, SOURCE_PUBLIC)) {
    throw new Error('refusing to minify the source public/ directory; pass a copy');
  }
  const jsTargets = listJsTargets(root);
  const cssTargets = listCssEntrypoints(root);
  if (jsTargets.length === 0 && cssTargets.length === 0) {
    throw new Error('no js/css files found to minify');
  }

  let bytesBefore = 0;
  let bytesAfter = 0;
  for (const file of jsTargets) {
    const source = fs.readFileSync(file, 'utf8');
    const { code } = esbuild.transformSync(source, {
      loader: 'js',
      minify: true,
      charset: 'utf8',
      legalComments: 'eof'
    });
    new vm.Script(code, { filename: file });
    fs.writeFileSync(file, code);
    bytesBefore += Buffer.byteLength(source);
    bytesAfter += Buffer.byteLength(code);
  }

  for (const file of cssTargets) {
    const expanded = bundleCss(file);
    const { code } = esbuild.transformSync(expanded, {
      loader: 'css',
      minify: true,
      charset: 'utf8',
      legalComments: 'eof'
    });
    fs.writeFileSync(file, code);
    bytesBefore += Buffer.byteLength(expanded);
    bytesAfter += Buffer.byteLength(code);
  }
  removeCssSubdirs(root);

  return { files: jsTargets.length + cssTargets.length, bytesBefore, bytesAfter };
}

if (require.main === module) {
  const dir = process.argv[2];
  if (!dir) {
    console.error('Usage: node scripts/minify_public.js <publicDir>');
    process.exit(2);
  }
  try {
    const { files, bytesBefore, bytesAfter } = minifyPublicDir(dir);
    console.log(`[minify] ${files} files: ${bytesBefore} -> ${bytesAfter} bytes`);
  } catch (err) {
    console.error(`[minify] ${err.message}`);
    process.exit(1);
  }
}

module.exports = { minifyPublicDir };
