'use strict';

/**
 * scripts/lib/css_bundle.js
 *
 * Resolves the stylesheet's relative `@import` graph into one CSS string in
 * exact declaration order. `web/src/styles/{base,index,dades,plan}.css` are entrypoints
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

// Simple `@import` statement after stripping block comments:
// `@import './x.css';`, `@import "./x.css?v=2";`, `@import url('./x.css');`, `@import url(./x.css);`
const IMPORT_STATEMENT = /^@import\s*(?:url\(\s*(?:"([^"]*)"|'([^']*)'|([^\s"'()]+))\s*\)|"([^"]*)"|'([^']*)')([\s\S]*?);?\s*$/i;
const CHARSET_STATEMENT = /^@charset\s+(?:"([^"]*)"|'([^']*)')\s*;$/i;

function normalizeNewlines(text) {
  return text.replace(/\r\n?/g, '\n');
}

/**
 * Strip `/* ... *\/` block comments outside quoted CSS strings, replacing each
 * comment with a single space so adjacent tokens never glue together.
 */
function stripCssComments(text) {
  let out = '';
  let i = 0;
  while (i < text.length) {
    const ch = text[i];
    if (ch === '"' || ch === "'") {
      const quote = ch;
      out += ch;
      i++;
      while (i < text.length) {
        const c = text[i];
        out += c;
        i++;
        if (c === '\\' && i < text.length) {
          out += text[i];
          i++;
          continue;
        }
        if (c === quote || c === '\n') break;
      }
      continue;
    }
    if (ch === '/' && text[i + 1] === '*') {
      const end = text.indexOf('*/', i + 2);
      out += ' ';
      i = end === -1 ? text.length : end + 2;
      continue;
    }
    out += ch;
    i++;
  }
  return out;
}

/**
 * Scan `text` for `@import` and `@charset` at-rules outside strings and
 * `/* ... *\/` block comments, recording exact byte spans and 1-based lines.
 */
function scanAtRules(text) {
  const rules = [];
  let line = 1;
  let i = 0;

  while (i < text.length) {
    const ch = text[i];
    if (ch === '\n') {
      line++;
      i++;
      continue;
    }
    if (ch === '"' || ch === "'") {
      const quote = ch;
      i++;
      while (i < text.length) {
        const c = text[i];
        i++;
        if (c === '\\' && i < text.length) {
          if (text[i] === '\n') line++;
          i++;
          continue;
        }
        if (c === '\n') {
          line++;
          break;
        }
        if (c === quote) break;
      }
      continue;
    }
    if (ch === '/' && text[i + 1] === '*') {
      i += 2;
      while (i < text.length) {
        if (text[i] === '\n') line++;
        if (text[i] === '*' && text[i + 1] === '/') {
          i += 2;
          break;
        }
        i++;
      }
      continue;
    }
    if (ch === '@' && (i === 0 || !/[A-Za-z0-9_-]/.test(text[i - 1]))) {
      const identMatch = /^[A-Za-z0-9_-]+/.exec(text.slice(i + 1));
      const kind = identMatch ? identMatch[0].toLowerCase() : '';
      if (kind === 'import' || kind === 'charset') {
        const start = i;
        const startLine = line;
        let j = i + 1 + identMatch[0].length;
        let parenDepth = 0;
        let terminated = false;

        while (j < text.length) {
          const c = text[j];
          if (c === '\n') {
            line++;
            j++;
            continue;
          }
          if (c === '"' || c === "'") {
            const quote = c;
            j++;
            while (j < text.length) {
              const sc = text[j];
              j++;
              if (sc === '\\' && j < text.length) {
                if (text[j] === '\n') line++;
                j++;
                continue;
              }
              if (sc === '\n') {
                line++;
                break;
              }
              if (sc === quote) break;
            }
            continue;
          }
          if (c === '/' && text[j + 1] === '*') {
            j += 2;
            while (j < text.length) {
              if (text[j] === '\n') line++;
              if (text[j] === '*' && text[j + 1] === '/') {
                j += 2;
                break;
              }
              j++;
            }
            continue;
          }
          if (c === '(') {
            parenDepth++;
            j++;
            continue;
          }
          if (c === ')') {
            if (parenDepth > 0) parenDepth--;
            j++;
            continue;
          }
          if (c === ';' && parenDepth === 0) {
            terminated = true;
            j++;
            break;
          }
          if (c === '{' && parenDepth === 0) {
            break;
          }
          j++;
        }

        rules.push({
          kind,
          start,
          end: j,
          line: startLine,
          raw: text.slice(start, j),
          terminated
        });
        i = j;
        continue;
      }
    }
    i++;
  }

  return rules;
}

function parseImportRule(raw, terminated) {
  const cleaned = stripCssComments(raw).trim();
  const match = IMPORT_STATEMENT.exec(cleaned);
  if (!match) {
    return { specifier: null, trailing: cleaned, terminated };
  }
  const specifier = match[1] ?? match[2] ?? match[3] ?? match[4] ?? match[5];
  const trailing = match[6].trim();
  return { specifier, trailing, terminated };
}

/**
 * Map a relative import specifier to an absolute file path. Returns null for
 * specifiers that are not relative (external/absolute URLs are left as-is).
 */
function resolveImportTarget(fromFile, specifier) {
  const clean = specifier.replace(/[?#].*$/, '').trim();
  if (!clean) return null;
  if (/^(?:[a-z][a-z0-9+.-]*:|\/\/|\/)/i.test(clean)) return null;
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
 * @param {{ charset: string | null }} [state] internal root bundle state
 * @returns {string} CSS with `\n` line endings
 */
function resolveCssImports(absFile, stack = new Set(), state = null) {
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

  const isRoot = state === null;
  const bundleState = state || { charset: null };

  stack.add(target);
  try {
    const normalized = normalizeNewlines(source).replace(/^\uFEFF/, '');
    const rules = scanAtRules(normalized);
    const out = [];
    let cursor = 0;

    for (const rule of rules) {
      if (rule.kind === 'charset') {
        const cleaned = stripCssComments(rule.raw).trim();
        const match = CHARSET_STATEMENT.exec(cleaned);
        if (!match) {
          out.push(normalized.slice(cursor, rule.end));
          cursor = rule.end;
          continue;
        }
        if (!bundleState.charset) {
          const encoding = match[1] ?? match[2];
          bundleState.charset = `@charset "${encoding}";`;
        }
        let prefix = normalized.slice(cursor, rule.start);
        const lastNl = prefix.lastIndexOf('\n');
        const beforeOnLine = prefix.slice(lastNl + 1);
        const onlyIndentBefore = /^[ \t]*$/.test(beforeOnLine);
        if (onlyIndentBefore) {
          prefix = prefix.slice(0, lastNl + 1);
        }
        out.push(prefix);

        let nextCursor = rule.end;
        if (onlyIndentBefore) {
          const rest = normalized.slice(nextCursor);
          const trailingLine = /^[ \t]*\n/.exec(rest);
          if (trailingLine) {
            nextCursor += trailingLine[0].length;
          }
        }
        cursor = nextCursor;
        continue;
      }

      const parsed = parseImportRule(rule.raw, rule.terminated);
      if (parsed.specifier === null) {
        throw new Error(`Unsupported CSS @import in ${displayPath(target)}:${rule.line}: ${rule.raw.trim()}`);
      }

      const imported = resolveImportTarget(target, parsed.specifier);
      if (!imported) {
        out.push(normalized.slice(cursor, rule.end));
        cursor = rule.end;
        continue;
      }

      if (!parsed.terminated || parsed.trailing.length > 0) {
        throw new Error(
          `Unsupported relative CSS @import in ${displayPath(target)}:${rule.line} ("${rule.raw.trim()}"): conditions such as media, layer(), and supports() cannot be inlined`
        );
      }

      if (!fs.existsSync(imported)) {
        throw new Error(`Missing CSS @import "${parsed.specifier}" in ${displayPath(target)}:${rule.line} (expected ${displayPath(imported)})`);
      }
      if (stack.has(imported)) {
        const chain = [...stack, imported].map(displayPath).join(' -> ');
        throw new Error(`Circular CSS @import: ${chain}`);
      }

      let prefix = normalized.slice(cursor, rule.start);
      const lastNl = prefix.lastIndexOf('\n');
      if (/^[ \t]*$/.test(prefix.slice(lastNl + 1))) {
        prefix = prefix.slice(0, lastNl + 1);
      }
      out.push(prefix);

      const inlined = resolveCssImports(imported, stack, bundleState);
      // The @import occupied a whole line; its own trailing newline is the
      // separator that joins it to the next line, so drop one to avoid a blank
      // line at every module boundary.
      out.push(inlined.endsWith('\n') ? inlined.slice(0, -1) : inlined);
      cursor = rule.end;
    }

    out.push(normalized.slice(cursor));
    const joined = out.join('');
    if (isRoot && bundleState.charset) {
      return `${bundleState.charset}\n${joined}`;
    }
    return joined;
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
