'use strict';

/**
 * test/frontend_architecture_test.js
 *
 * Enforces ratcheting frontend architecture guardrails against
 * scripts/frontend_guardrail_baseline.json using only built-in Node.js modules:
 *  1. No JS files directly under public/js/*.js (must live in subdirectories).
 *  2. Non-baseline JS and CSS files under public/ must not exceed 500 lines.
 *  3. Baseline oversized files may never grow past their recorded ceiling.
 *  4. Baseline files that shrink by more than 20 lines below their ceiling fail
 *     so teams ratchet scripts/frontend_guardrail_baseline.json down permanently.
 *  5. No new classic script under public/js/ may leak top-level lexical bindings
 *     (const/let/var/function/class outside an IIFE).
 *  6. No new hardcoded public/js/... loads or reads under test/ outside the
 *     ratcheting directTestScriptAllowlist in scripts/frontend_guardrail_baseline.json.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const BASELINE_REL = 'scripts/frontend_guardrail_baseline.json';
const BASELINE_PATH = path.join(ROOT, BASELINE_REL);

function countLines(text) {
  if (!text) return 0;
  return text.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n').length;
}

function walkFiles(rootDir, subDir, ext) {
  const start = path.join(rootDir, subDir);
  if (!fs.existsSync(start)) return [];
  const out = [];
  function walk(dir) {
    const entries = fs.readdirSync(dir, { withFileTypes: true })
      .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    for (const entry of entries) {
      const abs = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(abs);
      } else if (entry.isFile() && entry.name.endsWith(ext)) {
        out.push(path.relative(rootDir, abs).split(path.sep).join('/'));
      }
    }
  }
  walk(start);
  return out;
}

const REGEX_PRECEDING_KEYWORDS = new Set([
  'return', 'case', 'throw', 'in', 'of', 'typeof', 'void', 'delete',
  'new', 'else', 'do', 'yield', 'await'
]);

const REGEX_PRECEDING_PUNCT = new Set([
  '(', '[', '{', ',', ';', ':', '=', '!', '?', '&', '|', '^', '~',
  '+', '-', '*', '%', '<', '>'
]);

/**
 * Comment-, string-, template-, and regex-aware scanner that returns the names
 * of any top-level lexical declarations (`const`, `let`, `var`, `function`,
 * `async function`, `class`) at brace/paren/bracket depth 0.
 */
function findTopLevelBindings(source) {
  const src = source.replace(/\r\n/g, '\n');
  const len = src.length;
  const bindings = [];

  let i = 0;
  let braceDepth = 0;
  let parenDepth = 0;
  let bracketDepth = 0;
  const templateBraceStack = [];
  let prevToken = '';
  let prevTokenType = 'punct'; // 'ident' | 'number' | 'punct' | 'string'
  let expectingBinding = false;
  let pendingAsync = false;

  const isIdentStart = ch => (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch === '_' || ch === '$';
  const isIdentPart = ch => isIdentStart(ch) || (ch >= '0' && ch <= '9');

  function canStartRegex() {
    if (prevTokenType === 'ident') return REGEX_PRECEDING_KEYWORDS.has(prevToken);
    if (prevTokenType === 'punct') return prevToken === '' || prevToken === '=>' || REGEX_PRECEDING_PUNCT.has(prevToken);
    return false;
  }

  function skipTemplateSegment() {
    while (i < len) {
      const ch = src[i];
      if (ch === '\\') {
        i += 2;
        continue;
      }
      if (ch === '`') {
        i++;
        prevToken = '`';
        prevTokenType = 'string';
        return;
      }
      if (ch === '$' && src[i + 1] === '{') {
        i += 2;
        braceDepth++;
        templateBraceStack.push(braceDepth);
        prevToken = '{';
        prevTokenType = 'punct';
        return;
      }
      i++;
    }
  }

  while (i < len) {
    const ch = src[i];

    // Whitespace
    if (ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r' || ch === '\f' || ch === '\v') {
      i++;
      continue;
    }

    // Line comment
    if (ch === '/' && src[i + 1] === '/') {
      i += 2;
      while (i < len && src[i] !== '\n') i++;
      continue;
    }

    // Block comment
    if (ch === '/' && src[i + 1] === '*') {
      i += 2;
      while (i < len && !(src[i] === '*' && src[i + 1] === '/')) i++;
      i += 2;
      continue;
    }

    // Single or double quoted string
    if (ch === '\'' || ch === '"') {
      const quote = ch;
      i++;
      while (i < len) {
        if (src[i] === '\\') {
          i += 2;
          continue;
        }
        if (src[i] === quote) {
          i++;
          break;
        }
        i++;
      }
      expectingBinding = false;
      pendingAsync = false;
      prevToken = quote;
      prevTokenType = 'string';
      continue;
    }

    // Template literal
    if (ch === '`') {
      i++;
      expectingBinding = false;
      pendingAsync = false;
      skipTemplateSegment();
      continue;
    }

    // Regex literal
    if (ch === '/' && canStartRegex()) {
      i++;
      let inClass = false;
      while (i < len) {
        const rc = src[i];
        if (rc === '\\') {
          i += 2;
          continue;
        }
        if (rc === '[') {
          inClass = true;
          i++;
          continue;
        }
        if (rc === ']') {
          inClass = false;
          i++;
          continue;
        }
        if (rc === '/' && !inClass) {
          i++;
          while (i < len && isIdentPart(src[i])) i++;
          break;
        }
        if (rc === '\n') break;
        i++;
      }
      expectingBinding = false;
      pendingAsync = false;
      prevToken = '/';
      prevTokenType = 'string';
      continue;
    }

    // Identifiers and keywords
    if (isIdentStart(ch)) {
      const start = i;
      i++;
      while (i < len && isIdentPart(src[i])) i++;
      const word = src.slice(start, i);
      const atTopLevel = braceDepth === 0 && parenDepth === 0 && bracketDepth === 0;

      if (atTopLevel) {
        if (expectingBinding) {
          bindings.push(word);
          expectingBinding = false;
          pendingAsync = false;
        } else if (pendingAsync) {
          if (word === 'function') {
            expectingBinding = true;
          }
          pendingAsync = false;
        } else if (prevToken !== '.') {
          if (word === 'const' || word === 'let' || word === 'var' || word === 'function' || word === 'class') {
            expectingBinding = true;
          } else if (word === 'async') {
            pendingAsync = true;
          }
        }
      } else {
        expectingBinding = false;
        pendingAsync = false;
      }

      prevToken = word;
      prevTokenType = 'ident';
      continue;
    }

    // Numbers
    if (ch >= '0' && ch <= '9') {
      i++;
      while (i < len && (isIdentPart(src[i]) || src[i] === '.')) i++;
      expectingBinding = false;
      pendingAsync = false;
      prevToken = '0';
      prevTokenType = 'number';
      continue;
    }

    // Destructuring top-level declaration: `const { a } = ...` or `const [a] = ...`
    if (expectingBinding && (ch === '{' || ch === '[')) {
      bindings.push('<destructured>');
      expectingBinding = false;
    }
    if (ch !== '*') {
      // `function* foo()` keeps expectingBinding true across `*`
      if (expectingBinding && prevToken !== 'function') expectingBinding = false;
    }
    pendingAsync = false;

    // Two-char arrow operator for regex detection
    if (ch === '=' && src[i + 1] === '>') {
      i += 2;
      prevToken = '=>';
      prevTokenType = 'punct';
      continue;
    }

    if (ch === '{') {
      braceDepth++;
    } else if (ch === '}') {
      if (templateBraceStack.length > 0 && templateBraceStack[templateBraceStack.length - 1] === braceDepth) {
        templateBraceStack.pop();
        braceDepth = Math.max(0, braceDepth - 1);
        i++;
        skipTemplateSegment();
        continue;
      }
      braceDepth = Math.max(0, braceDepth - 1);
    } else if (ch === '(') {
      parenDepth++;
    } else if (ch === ')') {
      parenDepth = Math.max(0, parenDepth - 1);
    } else if (ch === '[') {
      bracketDepth++;
    } else if (ch === ']') {
      bracketDepth = Math.max(0, bracketDepth - 1);
    }

    prevToken = ch;
    prevTokenType = 'punct';
    i++;
  }

  return bindings;
}

function stripJsComments(source) {
  return source
    .replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, ' '))
    .replace(/(^|[^:\\])\/\/[^\n]*/g, '$1');
}

/**
 * Scans a test file for direct hardcoded `public/js/...` loads or reads
 * (bypassing frontendLoader.cjs group loaders) and returns a sorted map of
 * `{ [scriptPath]: count }`.
 */
function findDirectTestScriptRefs(source) {
  const clean = stripJsComments(source);
  const counts = {};
  const add = (scriptRel) => {
    counts[scriptRel] = (counts[scriptRel] || 0) + 1;
  };

  for (const m of clean.matchAll(/\b(?:fl\.)?read\(\s*['"`](public\/js\/[^'"`\s$]+\.js)['"`]\s*\)/g)) {
    add(m[1]);
  }
  for (const m of clean.matchAll(/\b(?:fs\.)?readFileSync\([^)]*['"`](public\/js\/[^'"`\s$]+\.js)['"`][^)]*\)/g)) {
    add(m[1]);
  }
  for (const m of clean.matchAll(/\b(?:fl\.)?(?:runFilesInContext|readConcat)\(\s*\[([\s\S]*?)\]/g)) {
    for (const s of m[1].matchAll(/['"`](public\/js\/[^'"`\s$]+\.js)['"`]/g)) {
      add(s[1]);
    }
  }

  return Object.fromEntries(Object.keys(counts).sort().map((k) => [k, counts[k]]));
}

function auditFrontendArchitecture(rootDir, baseline) {
  const errors = [];
  const maxLines = baseline.maxLines ?? 500;
  const ratchetMargin = baseline.ratchetMargin ?? 20;
  const jsCaps = baseline.jsMaxLines || {};
  const cssCaps = baseline.cssMaxLines || {};
  const allowedTopLevel = new Set(baseline.topLevelBindingScripts || []);

  const jsFiles = walkFiles(rootDir, 'public/js', '.js');
  const cssFiles = walkFiles(rootDir, 'public/css', '.css');

  // 1. Disallow root-level public/js/*.js files.
  for (const rel of jsFiles) {
    if (/^public\/js\/[^/]+\.js$/.test(rel)) {
      errors.push(
        `Root-level JS file disallowed: ${rel}. Place scripts inside a subdirectory (public/js/{i18n,shared,features,screens}/).`
      );
    }
  }

  // 2 & 3. Enforce line caps and ratcheting on JS and CSS files.
  function checkSizeGroup(files, caps, label) {
    const seen = new Set(files);

    for (const rel of files) {
      const actual = countLines(fs.readFileSync(path.join(rootDir, rel), 'utf8'));
      if (Object.hasOwn(caps, rel)) {
        const cap = caps[rel];
        if (actual > cap) {
          errors.push(
            `${label} baseline file grew: ${rel} has ${actual} lines (baseline ceiling: ${cap}). ` +
            'Split or trim this file instead of raising the baseline.'
          );
        } else if (cap - actual > ratchetMargin) {
          const hint = actual <= maxLines
            ? `remove "${rel}" from ${BASELINE_REL} (now <= ${maxLines} lines)`
            : `lower "${rel}" in ${BASELINE_REL} from ${cap} to ${actual}`;
          errors.push(
            `${label} baseline ratchet required: ${rel} dropped to ${actual} lines ` +
            `(more than ${ratchetMargin} lines below ceiling ${cap}); ${hint}.`
          );
        }
      } else if (actual > maxLines) {
        errors.push(
          `New oversized ${label} file: ${rel} has ${actual} lines (limit: ${maxLines}). ` +
          'Split into smaller modules <= 500 lines.'
        );
      }
    }

    for (const rel of Object.keys(caps)) {
      if (!seen.has(rel)) {
        errors.push(
          `Stale ${label} baseline entry: ${rel} no longer exists; remove it from ${BASELINE_REL}.`
        );
      }
    }
  }

  checkSizeGroup(jsFiles, jsCaps, 'JS');
  checkSizeGroup(cssFiles, cssCaps, 'CSS');

  // 4. Enforce no new top-level lexical bindings in public/js/**/*.js.
  const jsFileSet = new Set(jsFiles);
  for (const rel of jsFiles) {
    const src = fs.readFileSync(path.join(rootDir, rel), 'utf8');
    const bindings = findTopLevelBindings(src);
    if (bindings.length > 0 && !allowedTopLevel.has(rel)) {
      errors.push(
        `New top-level lexical binding(s) in ${rel}: ${bindings.join(', ')}. ` +
        'Wrap the script in an IIFE (function () { ... })(); to avoid global scope leaks.'
      );
    } else if (bindings.length === 0 && allowedTopLevel.has(rel)) {
      errors.push(
        `Top-level binding ratchet required: ${rel} no longer leaks top-level bindings; ` +
        `remove it from topLevelBindingScripts in ${BASELINE_REL}.`
      );
    }
  }

  for (const rel of allowedTopLevel) {
    if (!jsFileSet.has(rel)) {
      errors.push(
        `Stale topLevelBindingScripts entry: ${rel} no longer exists; remove it from ${BASELINE_REL}.`
      );
    }
  }

  // 5. Enforce ratcheting allowlist for direct hardcoded public/js/ loads or reads in test/**/*.js.
  const directAllowlist = baseline.directTestScriptAllowlist || {};
  const testFiles = walkFiles(rootDir, 'test', '.js');
  const testFileSet = new Set(testFiles);

  for (const testRel of testFiles) {
    const src = fs.readFileSync(path.join(rootDir, testRel), 'utf8');
    const actualCounts = findDirectTestScriptRefs(src);
    const allowedCounts = directAllowlist[testRel] || {};

    for (const [scriptRel, actual] of Object.entries(actualCounts)) {
      if (!Object.hasOwn(allowedCounts, scriptRel)) {
        errors.push(
          `Unallowlisted direct script load/read in ${testRel}: ${scriptRel} (${actual}x). ` +
          'Use a frontendLoader.cjs group loader instead of hardcoding public/js/ paths.'
        );
      } else if (actual > allowedCounts[scriptRel]) {
        errors.push(
          `Direct script load/read count grew in ${testRel} for ${scriptRel}: ` +
          `found ${actual}, allowlist ceiling is ${allowedCounts[scriptRel]}. ` +
          'Use frontendLoader.cjs instead of adding direct public/js/ paths.'
        );
      }
    }

    for (const [scriptRel, allowed] of Object.entries(allowedCounts)) {
      const actual = actualCounts[scriptRel] || 0;
      if (actual < allowed) {
        const hint = actual === 0
          ? `remove "${scriptRel}" from directTestScriptAllowlist["${testRel}"] in ${BASELINE_REL}`
          : `lower "${scriptRel}" in directTestScriptAllowlist["${testRel}"] from ${allowed} to ${actual}`;
        errors.push(
          `Direct test script allowlist ratchet required for ${testRel} (${scriptRel}): ` +
          `dropped from ${allowed} to ${actual}; ${hint}.`
        );
      }
    }
  }

  for (const testRel of Object.keys(directAllowlist)) {
    if (!testFileSet.has(testRel)) {
      errors.push(
        `Stale directTestScriptAllowlist entry: ${testRel} no longer exists; remove it from ${BASELINE_REL}.`
      );
    }
  }

  return errors;
}

// ── 1. Audit the real repository against scripts/frontend_guardrail_baseline.json ──
console.log('🧪 Testing frontend architecture guardrails...');
assert.ok(fs.existsSync(BASELINE_PATH), `Missing baseline file: ${BASELINE_REL}`);
const baseline = JSON.parse(fs.readFileSync(BASELINE_PATH, 'utf8'));
assert.equal(baseline.maxLines, 500, 'baseline maxLines must be 500');
assert.equal(baseline.ratchetMargin, 20, 'baseline ratchetMargin must be 20');

const repoErrors = auditFrontendArchitecture(ROOT, baseline);
assert.deepEqual(
  repoErrors,
  [],
  `Frontend architecture guardrail violations:\n- ${repoErrors.join('\n- ')}`
);
const totalDirectAllowlisted = Object.values(baseline.directTestScriptAllowlist || {})
  .reduce((sum, map) => sum + Object.values(map).reduce((s, n) => s + n, 0), 0);
console.log(
  `  ✓ Repository passes all guardrails (${Object.keys(baseline.jsMaxLines).length} JS baseline caps, ` +
  `${Object.keys(baseline.cssMaxLines).length} CSS baseline caps, ` +
  `${baseline.topLevelBindingScripts.length} top-level binding scripts, ` +
  `${totalDirectAllowlisted} allowlisted legacy direct test script refs across ${Object.keys(baseline.directTestScriptAllowlist || {}).length} suites)`
);

// ── 2. Self-tests for all guardrail failure modes on isolated temp fixtures ──
function writeFixture(dir, rel, content) {
  const abs = path.join(dir, rel);
  fs.mkdirSync(path.dirname(abs), { recursive: true });
  fs.writeFileSync(abs, content, 'utf8');
}

function makeLines(n, lineText = '// ok') {
  return Array.from({ length: n }, () => lineText).join('\n') + '\n';
}

const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-arch-'));
try {
  const sampleBaseline = {
    maxLines: 500,
    ratchetMargin: 20,
    jsMaxLines: { 'public/js/screens/main/big.js': 600 },
    cssMaxLines: { 'public/css/screens/big.css': 550 },
    topLevelBindingScripts: ['public/js/screens/main/legacy.js'],
    directTestScriptAllowlist: {
      'test/legacy_bypass_test.js': {
        'public/js/screens/main/clean.js': 1
      }
    }
  };

  // Baseline passing fixture (includes comment/string/regex false-positive traps)
  writeFixture(tmpDir, 'public/js/screens/main/big.js', '(function () {\n' + makeLines(598) + '})();\n');
  writeFixture(
    tmpDir,
    'public/js/screens/main/clean.js',
    [
      '/* const notReal = 1; */',
      '// let alsoNotReal = 2;',
      '(function () {',
      '  const insideIife = `template ${"const x = 1;"}`;',
      '  const re = /const foo = 1/;',
      '  window.__clean = [insideIife, re];',
      '})();',
      ''
    ].join('\n')
  );
  writeFixture(tmpDir, 'public/js/screens/main/legacy.js', 'const LEGACY_OK = 1;\nwindow.__l = LEGACY_OK;\n');
  writeFixture(tmpDir, 'public/css/screens/big.css', makeLines(550, '.x { color: inherit; }'));
  const readFn = 'fl.' + 'read';
  const runFn = 'fl.' + 'runFilesInContext';
  writeFixture(
    tmpDir,
    'test/legacy_bypass_test.js',
    `const src = ${readFn}('public/js/screens/main/clean.js');\n`
  );

  assert.deepEqual(auditFrontendArchitecture(tmpDir, sampleBaseline), [], 'clean fixture must pass');

  // 2a. Adding a 501-line new JS file fails
  writeFixture(tmpDir, 'public/js/shared/too-big.js', '(function () {\n' + makeLines(499) + '})();\n');
  const oversizeJsErrs = auditFrontendArchitecture(tmpDir, sampleBaseline);
  assert.ok(
    oversizeJsErrs.some(e => e.includes('public/js/shared/too-big.js') && e.includes('501')),
    `expected 501-line JS error, got: ${oversizeJsErrs.join('; ')}`
  );
  fs.rmSync(path.join(tmpDir, 'public/js/shared/too-big.js'));

  // 2b. Adding a 501-line new CSS file fails
  writeFixture(tmpDir, 'public/css/components/too-big.css', makeLines(501, '.a { display: block; }'));
  const oversizeCssErrs = auditFrontendArchitecture(tmpDir, sampleBaseline);
  assert.ok(
    oversizeCssErrs.some(e => e.includes('public/css/components/too-big.css') && e.includes('501')),
    `expected 501-line CSS error, got: ${oversizeCssErrs.join('; ')}`
  );
  fs.rmSync(path.join(tmpDir, 'public/css/components/too-big.css'));

  // 2c. Adding 1 line to a baseline file fails
  writeFixture(tmpDir, 'public/js/screens/main/big.js', '(function () {\n' + makeLines(599) + '})();\n');
  const grewErrs = auditFrontendArchitecture(tmpDir, sampleBaseline);
  assert.ok(
    grewErrs.some(e => e.includes('public/js/screens/main/big.js') && e.includes('601') && e.includes('600')),
    `expected +1 line baseline growth error, got: ${grewErrs.join('; ')}`
  );

  // 2d. Dropping >20 lines below baseline ceiling fails with ratchet reminder
  writeFixture(tmpDir, 'public/js/screens/main/big.js', '(function () {\n' + makeLines(577) + '})();\n');
  const ratchetErrs = auditFrontendArchitecture(tmpDir, sampleBaseline);
  assert.ok(
    ratchetErrs.some(e => e.includes('ratchet') && e.includes('public/js/screens/main/big.js') && e.includes('579')),
    `expected ratchet reminder error, got: ${ratchetErrs.join('; ')}`
  );
  // Restore baseline file
  writeFixture(tmpDir, 'public/js/screens/main/big.js', '(function () {\n' + makeLines(598) + '})();\n');

  // 2e. Adding a JS file directly under public/js/*.js fails
  writeFixture(tmpDir, 'public/js/root-leak.js', '(function () {})();\n');
  const rootErrs = auditFrontendArchitecture(tmpDir, sampleBaseline);
  assert.ok(
    rootErrs.some(e => e.includes('Root-level JS file disallowed') && e.includes('public/js/root-leak.js')),
    `expected root-level JS error, got: ${rootErrs.join('; ')}`
  );
  fs.rmSync(path.join(tmpDir, 'public/js/root-leak.js'));

  // 2f. New script leaking a top-level lexical binding fails
  writeFixture(tmpDir, 'public/js/shared/leaky.js', 'const LEAKED_GLOBAL = 42;\n');
  const leakErrs = auditFrontendArchitecture(tmpDir, sampleBaseline);
  assert.ok(
    leakErrs.some(e => e.includes('public/js/shared/leaky.js') && e.includes('LEAKED_GLOBAL')),
    `expected top-level binding leak error, got: ${leakErrs.join('; ')}`
  );
  fs.rmSync(path.join(tmpDir, 'public/js/shared/leaky.js'));

  // 2g. Adding a new unallowlisted direct public/js/ load in a test fails
  writeFixture(
    tmpDir,
    'test/new_bypass_test.js',
    `${runFn}(['public/js/screens/main/big.js'], {});\n`
  );
  const newBypassErrs = auditFrontendArchitecture(tmpDir, sampleBaseline);
  assert.ok(
    newBypassErrs.some(e => e.includes('Unallowlisted direct script load/read') && e.includes('test/new_bypass_test.js') && e.includes('public/js/screens/main/big.js')),
    `expected unallowlisted direct test script error, got: ${newBypassErrs.join('; ')}`
  );
  fs.rmSync(path.join(tmpDir, 'test/new_bypass_test.js'));

  // 2h. Removing an allowlisted direct public/js/ load fails with a ratchet reminder
  writeFixture(tmpDir, 'test/legacy_bypass_test.js', '// migrated to frontendLoader group loader\n');
  const staleAllowlistErrs = auditFrontendArchitecture(tmpDir, sampleBaseline);
  assert.ok(
    staleAllowlistErrs.some(e => e.includes('Direct test script allowlist ratchet required') && e.includes('test/legacy_bypass_test.js') && e.includes('public/js/screens/main/clean.js')),
    `expected stale directTestScriptAllowlist ratchet error, got: ${staleAllowlistErrs.join('; ')}`
  );

  console.log('  ✓ All 8 guardrail failure-mode self-tests passed');
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true });
}
