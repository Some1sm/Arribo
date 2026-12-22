'use strict';

/**
 * test/dead_css_test.js
 *
 * Zero-dependency dead-CSS guardrail (discovered automatically by test/run.js).
 * Scans all stylesheets under public/css/, extracts class selectors from CSS
 * rules, and verifies that every rule is referenced by runtime code under
 * public/, app/, src/, or scripts/.
 *
 * When a UI component uses dynamically interpolated class names (for example
 * `heat-${level}`), add its prefix to DYNAMIC_CLASS_PREFIXES with a comment
 * citing the runtime JS file.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { listCssFiles } = require('./helpers/frontendLoader.cjs');

const ROOT = path.resolve(__dirname, '..');

const RUNTIME_EXT_RE = /\.(html|js|mjs|cjs|svg|go|json|sh)$/i;

// Third-party Leaflet classes injected at runtime by Leaflet.js.
const THIRD_PARTY_PREFIXES = [
  'leaflet-'
];

// Dynamically interpolated class families constructed at runtime via template
// literals or string concatenation. Keep each entry tied to its JS call site.
const DYNAMIC_CLASS_PREFIXES = [
  { prefix: 'line-', pattern: /^line-\d+$/, source: 'web/src/pages/dades/rankings/Drilldown.tsx' },
  { prefix: 'line-chip-', source: 'web/src/pages/dades/gps/LineChip.tsx' },
  { prefix: 'line-dot-', source: 'web/src/pages/dades/incidents/Header.tsx' },
  { prefix: 'rank-', source: 'web/src/pages/dades/rankings/StopRow.tsx' },
  { prefix: 'op-seg-', source: 'web/src/pages/dades/common/BucketBar.tsx' },
  { prefix: 'dh-', source: 'web/src/pages/dades/health/Panel.tsx' },
  { prefix: 'edge-signal-', source: 'web/src/pages/dades/incidents/EdgeCases.tsx' },
  { prefix: 'plan-pick-pin-', source: 'public/js/screens/planner/planner-form.js:187' },
  { prefix: 'op-fill-', source: 'web/src/pages/dades/common/Columns.tsx' },
  { prefix: 'termometre-metric-tile--', source: 'web/src/pages/dades/termometre/Panel.tsx' },
  { prefix: 'termometre-metric-val--', source: 'web/src/pages/dades/termometre/Panel.tsx' },
  { prefix: 'heat-', source: 'web/src/pages/dades/rankings/Heatmap.tsx' }
];

function isAllowlistedClass(className) {
  if (THIRD_PARTY_PREFIXES.some(prefix => className.startsWith(prefix))) {
    return true;
  }
  return DYNAMIC_CLASS_PREFIXES.some(entry => (
    entry.pattern ? entry.pattern.test(className) : className.startsWith(entry.prefix)
  ));
}

function walkFiles(dir, predicate) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  function walk(current) {
    const entries = fs.readdirSync(current, { withFileTypes: true })
      .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    for (const entry of entries) {
      const abs = path.join(current, entry.name);
      if (entry.isDirectory()) {
        if (entry.name === 'node_modules' || entry.name === '.git') continue;
        walk(abs);
      } else if (entry.isFile() && predicate(abs)) {
        out.push(abs);
      }
    }
  }
  walk(dir);
  return out;
}

/**
 * String-aware CSS comment stripper so `/*` inside quoted strings is preserved.
 */
function stripCssComments(css) {
  let out = '';
  let i = 0;
  const len = css.length;
  while (i < len) {
    const ch = css[i];
    if (ch === '"' || ch === '\'') {
      const quote = ch;
      out += ch;
      i++;
      while (i < len) {
        if (css[i] === '\\' && i + 1 < len) {
          out += css[i] + css[i + 1];
          i += 2;
          continue;
        }
        out += css[i];
        if (css[i] === quote) {
          i++;
          break;
        }
        i++;
      }
      continue;
    }
    if (ch === '/' && css[i + 1] === '*') {
      i += 2;
      while (i < len && !(css[i] === '*' && css[i + 1] === '/')) {
        if (css[i] === '\n') out += '\n';
        i++;
      }
      i += 2;
      continue;
    }
    out += ch;
    i++;
  }
  return out;
}

/**
 * Parses style rules recursively across @media / @supports / @layer / @container
 * blocks and returns an array of raw selector preludes.
 */
function extractRuleSelectors(css) {
  const cleaned = stripCssComments(css);
  const selectors = [];
  const len = cleaned.length;

  function parseRange(startIdx, endIdx) {
    let i = startIdx;
    let stmtStart = startIdx;
    while (i < endIdx) {
      const ch = cleaned[i];
      if (ch === '"' || ch === '\'') {
        const quote = ch;
        i++;
        while (i < endIdx) {
          if (cleaned[i] === '\\') {
            i += 2;
            continue;
          }
          if (cleaned[i] === quote) {
            i++;
            break;
          }
          i++;
        }
        continue;
      }
      if (ch === '{') {
        const prelude = cleaned.slice(stmtStart, i).trim();
        let depth = 1;
        let j = i + 1;
        while (j < endIdx && depth > 0) {
          const inner = cleaned[j];
          if (inner === '"' || inner === '\'') {
            const quote = inner;
            j++;
            while (j < endIdx) {
              if (cleaned[j] === '\\') {
                j += 2;
                continue;
              }
              if (cleaned[j] === quote) {
                j++;
                break;
              }
              j++;
            }
            continue;
          }
          if (inner === '{') depth++;
          else if (inner === '}') depth--;
          j++;
        }
        const bodyStart = i + 1;
        const bodyEnd = j - 1;
        if (/^@(?:media|supports|layer|container|document)\b/i.test(prelude)) {
          parseRange(bodyStart, bodyEnd);
        } else if (!prelude.startsWith('@') && prelude.length > 0) {
          selectors.push(prelude);
        }
        i = j;
        stmtStart = i;
        continue;
      }
      if (ch === ';') {
        i++;
        stmtStart = i;
        continue;
      }
      i++;
    }
  }

  parseRange(0, len);
  return selectors;
}

/**
 * Splits a selector list on top-level commas (outside parentheses and brackets).
 */
function splitSelectorList(selectorList) {
  const parts = [];
  let parenDepth = 0;
  let bracketDepth = 0;
  let start = 0;
  for (let i = 0; i < selectorList.length; i++) {
    const ch = selectorList[i];
    if (ch === '(') parenDepth++;
    else if (ch === ')') parenDepth = Math.max(0, parenDepth - 1);
    else if (ch === '[') bracketDepth++;
    else if (ch === ']') bracketDepth = Math.max(0, bracketDepth - 1);
    else if (ch === ',' && parenDepth === 0 && bracketDepth === 0) {
      const part = selectorList.slice(start, i).trim();
      if (part) parts.push(part);
      start = i + 1;
    }
  }
  const tail = selectorList.slice(start).trim();
  if (tail) parts.push(tail);
  return parts;
}

/**
 * Extracts class names from a single selector branch, excluding classes inside
 * `:not(...)` negated selectors and `[...]` attribute selectors.
 */
function extractClassesFromBranch(branch) {
  let stripped = branch;
  while (/:not\([^()]*\)/i.test(stripped)) {
    stripped = stripped.replace(/:not\([^()]*\)/gi, '');
  }
  stripped = stripped.replace(/\[[^\]]*\]/g, '');
  const classes = new Set();
  for (const match of stripped.matchAll(/\.([a-zA-Z_-][a-zA-Z0-9_-]*)/g)) {
    classes.add(match[1]);
  }
  return [...classes];
}

function escapeRegex(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function buildRuntimeCorpus(rootDir) {
  const cssDirPrefix = path.join(rootDir, 'public', 'css') + path.sep;
  const webStyles = path.join(rootDir, 'web', 'src', 'styles') + path.sep;
  const runtimeFiles = [
    ...walkFiles(path.join(rootDir, 'public'), abs => !abs.startsWith(cssDirPrefix) && RUNTIME_EXT_RE.test(abs)),
    // The pages ported to web/ use the same class names.
    ...walkFiles(path.join(rootDir, 'web', 'src'), abs => !abs.startsWith(webStyles) && /\.(tsx?|html)$/i.test(abs)),
    ...['dades', 'fonts', 'sobre'].map(page => path.join(rootDir, 'web', `${page}.html`)).filter(abs => fs.existsSync(abs)),
    ...walkFiles(path.join(rootDir, 'app'), abs => RUNTIME_EXT_RE.test(abs)),
    ...walkFiles(path.join(rootDir, 'src'), abs => RUNTIME_EXT_RE.test(abs)),
    ...walkFiles(path.join(rootDir, 'scripts'), abs => RUNTIME_EXT_RE.test(abs))
  ];
  return runtimeFiles.map(abs => fs.readFileSync(abs, 'utf8')).join('\n');
}

function findDeadCssRules(rootDir) {
  const cssFiles = listCssFiles(rootDir);
  const corpus = buildRuntimeCorpus(rootDir);
  const refCache = new Map();
  const violations = [];

  function isReferenced(className) {
    if (isAllowlistedClass(className)) return true;
    if (refCache.has(className)) return refCache.get(className);
    const re = new RegExp(`(?<![a-zA-Z0-9_-])${escapeRegex(className)}(?![a-zA-Z0-9_-])`);
    const found = re.test(corpus);
    refCache.set(className, found);
    return found;
  }

  for (const abs of cssFiles) {
    const rel = path.relative(rootDir, abs).split(path.sep).join('/');
    const css = fs.readFileSync(abs, 'utf8');
    const ruleSelectors = extractRuleSelectors(css);

    for (const rawSelector of ruleSelectors) {
      const branches = splitSelectorList(rawSelector);
      if (branches.length === 0) continue;

      let allBranchesDead = true;
      const deadClasses = new Set();

      for (const branch of branches) {
        const classes = extractClassesFromBranch(branch);
        const branchDead = classes.filter(cls => !isReferenced(cls));
        if (branchDead.length === 0) {
          allBranchesDead = false;
        } else {
          for (const cls of branchDead) deadClasses.add(cls);
        }
      }

      if (allBranchesDead && deadClasses.size > 0) {
        violations.push({
          file: rel,
          selector: rawSelector.replace(/\s+/g, ' '),
          classes: [...deadClasses].sort()
        });
      }
    }
  }

  return { cssFilesCount: cssFiles.length, violations };
}

// ── 1. Audit the real repository ──
console.log('🧪 Testing dead CSS selector guardrail...');
const repoAudit = findDeadCssRules(ROOT);
assert.equal(
  repoAudit.violations.length,
  0,
  'Found unreferenced CSS rules:\n' + repoAudit.violations
    .map(v => `  - ${v.file}: ${v.selector} (unreferenced: ${v.classes.map(c => `.${c}`).join(', ')})`)
    .join('\n')
);
console.log(`  ✓ All ${repoAudit.cssFilesCount} stylesheets (public/css/ and /dades in web/src/styles/) have zero dead CSS rules`);

// ── 2. Synthetic self-tests on an isolated temp fixture ──
function writeFixture(dir, rel, content) {
  const abs = path.join(dir, rel);
  fs.mkdirSync(path.dirname(abs), { recursive: true });
  fs.writeFileSync(abs, content, 'utf8');
}

const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-dead-css-'));
try {
  // 2a. Clean fixture: live classes, dynamic prefixes, Leaflet classes, and :not(...) pass.
  writeFixture(
    tmpDir,
    'public/index.html',
    '<header><a class="btn-header-nav"><span>Home</span></a></header><div class="live-card"></div>\n'
  );
  writeFixture(
    tmpDir,
    'public/js/shared/sample.js',
    'window.__x = "heat-" + 3;\n'
  );
  writeFixture(
    tmpDir,
    'public/css/components/sample.css',
    [
      '/* Comment mentioning .never-used should be ignored */',
      '.live-card { display: block; }',
      '.btn-header-nav span:not(.nav-icon) { display: none; }',
      '.leaflet-popup-content { margin: 0; }',
      '.line-4 { color: inherit; }',
      '.line-chip-2 { color: inherit; }',
      '.line-dot-5 { color: inherit; }',
      '.rank-1 { color: inherit; }',
      '.op-seg-late { fill: currentColor; }',
      '.dh-ok { color: inherit; }',
      '.edge-signal-lost { color: inherit; }',
      '.plan-pick-pin-origin { color: inherit; }',
      '.heat-3 { background: transparent; }',
      ''
    ].join('\n')
  );

  const cleanResult = findDeadCssRules(tmpDir);
  assert.deepEqual(cleanResult.violations, [], 'clean fixture must have zero dead CSS violations');

  // 2b. Adding an unreferenced class fails with exact file and selector.
  writeFixture(
    tmpDir,
    'public/css/components/dead.css',
    [
      '.orphan-modal-card { display: flex; }',
      '.line-not-found-back-btn { padding: 8px; }',
      '@media (max-width: 640px) {',
      '  .live-card { padding: 4px; }',
      '  .orphan-mobile-banner { display: block; }',
      '}',
      ''
    ].join('\n')
  );

  const deadResult = findDeadCssRules(tmpDir);
  assert.equal(deadResult.violations.length, 3, `expected 3 dead rules, got ${deadResult.violations.length}`);
  assert.ok(
    deadResult.violations.some(v => v.file === 'public/css/components/dead.css' && v.classes.includes('orphan-modal-card')),
    'must report .orphan-modal-card with exact stylesheet path'
  );
  assert.ok(
    deadResult.violations.some(v => v.file === 'public/css/components/dead.css' && v.classes.includes('line-not-found-back-btn')),
    'must catch non-numeric .line-* dead selectors'
  );
  assert.ok(
    deadResult.violations.some(v => v.file === 'public/css/components/dead.css' && v.classes.includes('orphan-mobile-banner')),
    'must catch dead rules nested inside @media blocks'
  );

  console.log('  ✓ Synthetic dead-CSS scanner self-tests passed (catches dead rules, skips allowlist & :not(...))');
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true });
}

console.log('🎉 ALL DEAD CSS ASSERTIONS PASSED!');
