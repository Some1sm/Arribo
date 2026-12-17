'use strict';

/**
 * scripts/minify_public.js
 *
 * Bundles and minifies a COPY of public/ in place:
 *   - Bundles each of the 5 ES module screen entrypoints with esbuild
 *     (format: 'esm', bundle: true, minify: true) into its entrypoint path.
 *   - Minifies the lazy locale dictionaries (public/js/i18n/{ca,es,en}.js).
 *   - Removes unbundled intermediate JS modules from the copy.
 *   - Bundles and minifies top-level *.css entrypoints and removes CSS subdirs.
 *
 * HTML files, sw.js and the manifest are left untouched. The repository's own
 * public/ directory is refused, so readable sources are never overwritten.
 *
 * Usage: node scripts/minify_public.js <publicDir>
 */

const fs = require('node:fs');
const path = require('node:path');
const esbuild = require('esbuild');
const { bundleCss } = require('./lib/css_bundle');
const {
  SCREEN_ENTRYPOINTS,
  LAZY_LOCALE_MODULES,
  bundleScreenEntry,
  minifyEsmFile,
  checkEsmSyntax
} = require('./lib/js_bundle');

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

function pruneEmptyDirs(dir) {
  if (!fs.existsSync(dir)) return;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      const sub = path.join(dir, entry.name);
      pruneEmptyDirs(sub);
      if (fs.readdirSync(sub).length === 0) fs.rmdirSync(sub);
    }
  }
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
  const allJsFiles = listJsTargets(root);
  const cssTargets = listCssEntrypoints(root);
  if (allJsFiles.length === 0 && cssTargets.length === 0) {
    throw new Error('no js/css files found to minify');
  }

  let bytesBefore = 0;
  let bytesAfter = 0;
  for (const file of allJsFiles) {
    bytesBefore += fs.statSync(file).size;
  }

  const keptJsFiles = new Set();
  const bundledOutputs = new Map();
  let jsOutputCount = 0;

  for (const relEntry of SCREEN_ENTRYPOINTS) {
    const absEntry = path.resolve(root, relEntry);
    if (!fs.existsSync(absEntry)) continue;
    const code = bundleScreenEntry(root, relEntry, { minify: true });
    checkEsmSyntax(code, absEntry);
    bundledOutputs.set(absEntry, code);
    keptJsFiles.add(absEntry);
    jsOutputCount++;
  }

  for (const relLocale of LAZY_LOCALE_MODULES) {
    const absLocale = path.resolve(root, relLocale);
    if (!fs.existsSync(absLocale)) continue;
    const { code } = minifyEsmFile(absLocale);
    checkEsmSyntax(code, absLocale);
    bundledOutputs.set(absLocale, code);
    keptJsFiles.add(absLocale);
    jsOutputCount++;
  }

  for (const [absFile, code] of bundledOutputs) {
    fs.writeFileSync(absFile, code);
    bytesAfter += Buffer.byteLength(code);
  }

  for (const file of allJsFiles) {
    if (!keptJsFiles.has(path.resolve(file))) {
      fs.rmSync(file, { force: true });
    }
  }
  pruneEmptyDirs(path.join(root, 'js'));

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

  return { files: jsOutputCount + cssTargets.length, bytesBefore, bytesAfter };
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
