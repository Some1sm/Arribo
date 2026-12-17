'use strict';

/**
 * scripts/lib/js_bundle.js
 *
 * Shared esbuild bundler for Arribo ES modules under public/js/.
 * Used by:
 *   - scripts/minify_public.js (production screen entrypoint bundling)
 *   - test/helpers/frontendLoader.cjs (Node VM test execution of ES modules)
 */

const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const esbuild = require('esbuild');

const ROOT = path.resolve(__dirname, '..', '..');
const VM_WORKER = path.join(__dirname, 'vm_bundle_worker.js');

const SCREEN_ENTRYPOINTS = [
  'js/screens/main/main-boot.js',
  'js/screens/planner/planner-boot.js',
  'js/screens/observatori/obs-boot.js',
  'js/screens/sources/sources.js',
  'js/screens/about/about.js'
];

const LAZY_LOCALE_MODULES = [
  'js/i18n/ca.js',
  'js/i18n/es.js',
  'js/i18n/en.js'
];

/**
 * Bundle a production screen entrypoint in `publicDir` into a standalone
 * minified ES module string, keeping locale dictionaries (ca/es/en) external
 * so they are shared across screens and non-default locales remain lazy-loaded.
 */
function bundleScreenEntry(publicDir, relEntry, opts = {}) {
  const absEntry = path.resolve(publicDir, relEntry);
  const result = esbuild.buildSync({
    entryPoints: [absEntry],
    bundle: true,
    format: 'esm',
    target: 'es2022',
    minify: opts.minify !== false,
    charset: 'utf8',
    legalComments: 'eof',
    write: false,
    external: ['/js/i18n/*', './ca.js']
  });
  return result.outputFiles[0].text.replace(
    /from\s*(["'])\.\/ca\.js\1/g,
    'from"/js/i18n/ca.js"'
  );
}

/**
 * Minify a single ES module file (used for lazy locale dictionaries).
 */
function minifyEsmFile(absFile) {
  const source = fs.readFileSync(absFile, 'utf8');
  const { code } = esbuild.transformSync(source, {
    loader: 'js',
    format: 'esm',
    target: 'es2022',
    minify: true,
    charset: 'utf8',
    legalComments: 'eof'
  });
  return { source, code };
}

/**
 * Parse/syntax-check an ES module file using esbuild.
 */
function checkEsmSyntax(code, filename) {
  esbuild.transformSync(code, {
    loader: 'js',
    format: 'esm',
    target: 'es2022',
    sourcefile: filename
  });
}

/**
 * Bundle one or more ES module files into an IIFE for Node `vm` test sandboxes.
 *
 * `externalGlobals` maps resolved absolute file paths to arrays of export names
 * that should be read dynamically from `globalThis` (so tests that pre-seed
 * mocks like `sandbox.TransitMap` or `sandbox.TransitUtils` before loading a
 * module keep their mocks).
 */
const vmBundleCache = new Map();

function bundleForVm(relFiles, opts = {}) {
  const absFiles = relFiles.map((f) => (path.isAbsolute(f) ? path.normalize(f) : path.resolve(ROOT, f)));
  const externalMap = opts.externalGlobals || null;
  const externalEntries = externalMap && externalMap.size > 0 ? [...externalMap.entries()].sort((a, b) => (a[0] < b[0] ? -1 : 1)) : [];
  const cacheKey = absFiles.join('|') + '||' + JSON.stringify(externalEntries);
  if (!opts.noCache && vmBundleCache.has(cacheKey)) {
    return vmBundleCache.get(cacheKey);
  }

  let code;
  if (externalEntries.length > 0) {
    code = execFileSync(process.execPath, [VM_WORKER], {
      input: JSON.stringify({ root: ROOT, absFiles, externalEntries }),
      encoding: 'utf8',
      maxBuffer: 32 * 1024 * 1024
    });
  } else {
    const lines = absFiles.map((abs, idx) => {
      const spec = JSON.stringify(abs);
      return `export * from ${spec};\nimport * as __m${idx} from ${spec};\nvoid __m${idx};`;
    });
    const virtualEntry = lines.join('\n');
    const result = esbuild.buildSync({
      stdin: {
        contents: virtualEntry,
        resolveDir: ROOT,
        sourcefile: 'vm-entry.js',
        loader: 'js'
      },
      bundle: true,
      format: 'iife',
      globalName: '__arriboVmExports',
      target: 'es2022',
      write: false
    });
    code = result.outputFiles[0].text;
  }

  if (!opts.noCache) vmBundleCache.set(cacheKey, code);
  return code;
}

module.exports = {
  SCREEN_ENTRYPOINTS,
  LAZY_LOCALE_MODULES,
  bundleScreenEntry,
  minifyEsmFile,
  checkEsmSyntax,
  bundleForVm
};
