'use strict';

/**
 * scripts/lib/css_bundle.js
 *
 * Resolves the stylesheet's relative `@import` graph into one CSS string in
 * exact declaration order. `public/css/{base,dades,plan}.css` are entrypoints
 * that only import their modular slices, so anything that reads, tests or
 * minifies a stylesheet must bundle it first: the concatenated result is
 * byte-for-byte the cascade the single-file sheets declared before the split.
 *
 * - Relative specifiers (`./…`, `../…`) resolve against the importing file.
 *   An optional `?v=…` cache-busting query is stripped before resolving.
 * - Non-relative imports (absolute URLs, `url(https://…)`, …) are left as-is.
 * - Cycles and missing files throw with the offending path and importer.
 *
 * CommonJS, no dependencies.
 */

const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..', '..');

// `@import './x.css';`, `@import "./x.css?v=2";` and `@import url('./x.css');`
const IMPORT_RULE = /^[ \t]*@import[ \t]+(?:url\([ \t]*)?(?:"([^"]+)"|'([^']+)')[ \t]*\)?[ \t]*;[ \t]*$/;

function normalizeNewlines(text) {
  return text.replace(/\r\n?/g, '\n');
}

/**
 * Map a relative import specifier to an absolute file path. Returns null for
 * specifiers that are not relative (they are not ours to resolve).
 */
function resolveImportTarget(fromFile, specifier) {
  const clean = specifier.replace(/[?#].*$/, '');
  if (!/^\.{1,2}\//.test(clean)) return null;
  return path.resolve(path.dirname(fromFile), clean);
}

function displayPath(absFile) {
  const rel = path.relative(ROOT, absFile);
  return rel && !rel.startsWith('..') ? rel.split(path.sep).join('/') : absFile;
}

/**
 * Bundle `absFile` with its relative `@import`s inlined depth-first in exact
 * declaration order. `stack` tracks the active import chain for cycle
 * detection and must be omitted by callers.
 *
 * @param {string} absFile absolute path of the stylesheet to resolve
 * @param {Set<string>} [stack] internal active-import chain
 * @returns {string} CSS with `\n` line endings
 */
function resolveCssImports(absFile, stack = new Set()) {
  if (typeof absFile !== 'string' || absFile.length === 0) {
    throw new TypeError('resolveCssImports(filePath): filePath must be a non-empty string');
  }
  const target = path.resolve(absFile);
  if (stack.has(target)) {
    const chain = [...stack, target].map(displayPath).join(' -> ');
    throw new Error(`Circular CSS @import: ${chain}`);
  }

  let source;
  try {
    source = fs.readFileSync(target, 'utf8');
  } catch (err) {
    throw new Error(`Cannot read CSS file ${displayPath(target)}: ${err.message}`);
  }

  stack.add(target);
  try {
    const lines = normalizeNewlines(source).replace(/^\uFEFF/, '').split('\n');
    const out = [];
    for (const line of lines) {
      const match = IMPORT_RULE.exec(line);
      if (!match) {
        out.push(line);
        continue;
      }
      const specifier = match[1] ?? match[2];
      const imported = resolveImportTarget(target, specifier);
      if (!imported) {
        out.push(line);
        continue;
      }
      if (!fs.existsSync(imported)) {
        throw new Error(`Missing CSS @import "${specifier}" in ${displayPath(target)} (expected ${displayPath(imported)})`);
      }
      if (stack.has(imported)) {
        const chain = [...stack, imported].map(displayPath).join(' -> ');
        throw new Error(`Circular CSS @import: ${chain}`);
      }
      const inlined = resolveCssImports(imported, stack);
      // The @import occupied a whole line; its own trailing newline is the
      // separator that joins it to the next line, so drop one to avoid a blank
      // line at every module boundary.
      out.push(inlined.endsWith('\n') ? inlined.slice(0, -1) : inlined);
    }
    return out.join('\n');
  } finally {
    stack.delete(target);
  }
}

/**
 * Bundle a stylesheet given as an absolute path or a path relative to the
 * repository root.
 *
 * @param {string} filePath absolute path or repo-relative path
 * @returns {string} CSS with `\n` line endings
 */
function bundleCss(filePath) {
  if (typeof filePath !== 'string' || filePath.length === 0) {
    throw new TypeError('bundleCss(filePath): filePath must be a non-empty string');
  }
  const absFile = path.isAbsolute(filePath) ? path.normalize(filePath) : path.resolve(ROOT, filePath);
  return resolveCssImports(absFile);
}

module.exports = { bundleCss, resolveCssImports };
