'use strict';

/**
 * test/dom_id_contract_test.js
 *
 * Zero-dependency HTML-to-JS DOM ID parity guardrail (auto-discovered by test/run.js).
 * Collects all static `id="..."` attributes declared in HTML shells under public/
 * and static dynamic IDs created by JS under public/js/ (`id="..."`, `.id = ...`,
 * `setAttribute('id', ...)`), then verifies that every static `getElementById(...)`
 * and `#id` selector in `querySelector` / `querySelectorAll` / `closest` under
 * public/js/ resolves to a declared ID.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');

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

function stripHtmlComments(html) {
  return html.replace(/<!--[\s\S]*?-->/g, (match) => match.replace(/[^\n]/g, ' '));
}

/**
 * String- and template-literal-aware JS comment stripper that preserves newlines
 * so reported line numbers match the original source file.
 */
function stripJsComments(src) {
  let out = '';
  let i = 0;
  const len = src.length;

  while (i < len) {
    const ch = src[i];

    // Single- or double-quoted string literal
    if (ch === '\'' || ch === '"') {
      const quote = ch;
      out += ch;
      i++;
      while (i < len) {
        if (src[i] === '\\' && i + 1 < len) {
          out += src[i] + src[i + 1];
          i += 2;
          continue;
        }
        out += src[i];
        if (src[i] === quote) {
          i++;
          break;
        }
        i++;
      }
      continue;
    }

    // Template literal (preserve contents, including nested ${...} expressions)
    if (ch === '`') {
      out += ch;
      i++;
      while (i < len) {
        if (src[i] === '\\' && i + 1 < len) {
          out += src[i] + src[i + 1];
          i += 2;
          continue;
        }
        if (src[i] === '`') {
          out += '`';
          i++;
          break;
        }
        out += src[i];
        i++;
      }
      continue;
    }

    // Line comment
    if (ch === '/' && src[i + 1] === '/') {
      i += 2;
      while (i < len && src[i] !== '\n') {
        out += ' ';
        i++;
      }
      continue;
    }

    // Block comment
    if (ch === '/' && src[i + 1] === '*') {
      out += '  ';
      i += 2;
      while (i < len && !(src[i] === '*' && src[i + 1] === '/')) {
        out += src[i] === '\n' ? '\n' : ' ';
        i++;
      }
      if (i < len) {
        out += '  ';
        i += 2;
      }
      continue;
    }

    out += ch;
    i++;
  }

  return out;
}

function collectHtmlIds(rootDir) {
  const htmlFiles = walkFiles(path.join(rootDir, 'public'), abs => abs.endsWith('.html'));
  const ids = new Set();
  for (const abs of htmlFiles) {
    const html = stripHtmlComments(fs.readFileSync(abs, 'utf8'));
    for (const match of html.matchAll(/\bid\s*=\s*(?:"([a-zA-Z_-][a-zA-Z0-9_-]*)"|'([a-zA-Z_-][a-zA-Z0-9_-]*)')/g)) {
      ids.add(match[1] || match[2]);
    }
  }
  return { htmlFilesCount: htmlFiles.length, ids };
}

function collectDynamicJsIds(jsEntries) {
  const ids = new Set();
  for (const { cleaned } of jsEntries) {
    // 1. HTML snippets in JS strings/templates: id="foo" or id='foo' (excluding ${...} interpolations)
    for (const match of cleaned.matchAll(/\bid\s*=\s*(?:\\?"([a-zA-Z_-][a-zA-Z0-9_-]*)\\?"|\\?'([a-zA-Z_-][a-zA-Z0-9_-]*)\\?')/g)) {
      const id = match[1] || match[2];
      if (id) ids.add(id);
    }
    // 2. Direct DOM property assignment: el.id = 'foo' or el.id = "foo"
    for (const match of cleaned.matchAll(/\.id\s*=\s*(?:"([a-zA-Z_-][a-zA-Z0-9_-]*)"|'([a-zA-Z_-][a-zA-Z0-9_-]*)')/g)) {
      const id = match[1] || match[2];
      if (id) ids.add(id);
    }
    // 3. setAttribute('id', 'foo')
    for (const match of cleaned.matchAll(/\.setAttribute\(\s*(?:'id'|"id")\s*,\s*(?:"([a-zA-Z_-][a-zA-Z0-9_-]*)"|'([a-zA-Z_-][a-zA-Z0-9_-]*)')\s*\)/g)) {
      const id = match[1] || match[2];
      if (id) ids.add(id);
    }
  }
  return ids;
}

function extractStaticSelectorIds(selectorText) {
  if (!selectorText || selectorText.includes('${')) return [];
  // Strip attribute selectors like [data-color="#abcdef"] or [href="#top"] so hex colors
  // and fragment URLs inside attribute values are never treated as DOM ID selectors.
  const withoutAttrs = selectorText.replace(/\[[^\]]*\]/g, '');
  const ids = [];
  for (const match of withoutAttrs.matchAll(/#([a-zA-Z_-][a-zA-Z0-9_-]*)/g)) {
    ids.push(match[1]);
  }
  return ids;
}

function lineNumberAt(text, index) {
  let line = 1;
  for (let i = 0; i < index; i++) {
    if (text.charCodeAt(i) === 10) line++;
  }
  return line;
}

function findOrphanedDomIds(rootDir) {
  const { htmlFilesCount, ids: htmlIds } = collectHtmlIds(rootDir);
  const jsFiles = walkFiles(path.join(rootDir, 'public', 'js'), abs => abs.endsWith('.js'));
  const jsEntries = jsFiles.map(abs => {
    const raw = fs.readFileSync(abs, 'utf8');
    return {
      abs,
      rel: path.relative(rootDir, abs).split(path.sep).join('/'),
      cleaned: stripJsComments(raw)
    };
  });

  const dynamicJsIds = collectDynamicJsIds(jsEntries);
  const declaredIds = new Set([...htmlIds, ...dynamicJsIds]);
  const violations = [];
  let checkedLookups = 0;

  for (const { rel, cleaned } of jsEntries) {
    // Static getElementById('foo') / getElementById("foo") / getElementById(`foo`)
    const getByIdRe = /\bgetElementById\(\s*(?:"([^"\\]+)"|'([^'\\]+)'|`([^`$\\]+)`)\s*\)/g;
    for (const match of cleaned.matchAll(getByIdRe)) {
      const id = (match[1] || match[2] || match[3] || '').trim();
      if (!id || id.includes('${')) continue;
      checkedLookups++;
      if (!declaredIds.has(id)) {
        violations.push({
          file: rel,
          line: lineNumberAt(cleaned, match.index),
          kind: 'getElementById',
          id
        });
      }
    }

    // Static querySelector / querySelectorAll / closest containing #id selectors
    const queryRe = /\b(querySelector|querySelectorAll|closest)\(\s*(?:"([^"\\]*)"|'([^'\\]*)'|`([^`$\\]*)`)\s*\)/g;
    for (const match of cleaned.matchAll(queryRe)) {
      const kind = match[1];
      const selector = match[2] ?? match[3] ?? match[4] ?? '';
      const selectorIds = extractStaticSelectorIds(selector);
      for (const id of selectorIds) {
        checkedLookups++;
        if (!declaredIds.has(id)) {
          violations.push({
            file: rel,
            line: lineNumberAt(cleaned, match.index),
            kind,
            id,
            selector
          });
        }
      }
    }
  }

  return {
    htmlFilesCount,
    jsFilesCount: jsFiles.length,
    htmlIdsCount: htmlIds.size,
    dynamicJsIdsCount: dynamicJsIds.size,
    checkedLookups,
    violations
  };
}

// ── 1. Audit the real repository ──
console.log('🧪 Testing HTML-to-JS DOM ID parity contract...');
const repoAudit = findOrphanedDomIds(ROOT);
assert.equal(
  repoAudit.violations.length,
  0,
  'Found orphaned static DOM ID lookups:\n' + repoAudit.violations
    .map(v => `  - ${v.file}:${v.line}: ${v.kind} references undeclared #${v.id}${v.selector ? ` (selector: ${v.selector})` : ''}`)
    .join('\n')
);
console.log(
  `  ✓ All ${repoAudit.checkedLookups} static DOM ID lookups across ${repoAudit.jsFilesCount} JS files resolve to ${repoAudit.htmlIdsCount} HTML IDs (${repoAudit.htmlFilesCount} shells) + ${repoAudit.dynamicJsIdsCount} dynamic JS IDs`
);

// ── 2. Synthetic self-tests on an isolated temp fixture ──
function writeFixture(dir, rel, content) {
  const abs = path.join(dir, rel);
  fs.mkdirSync(path.dirname(abs), { recursive: true });
  fs.writeFileSync(abs, content, 'utf8');
}

const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-dom-id-contract-'));
try {
  // 2a. Clean fixture: HTML IDs, dynamic JS IDs, comments, template interpolations, and hex colors in attrs pass.
  writeFixture(
    tmpDir,
    'public/index.html',
    [
      '<!-- <div id="commented-out-id"></div> -->',
      '<main id="app-shell">',
      '  <button id="live-btn">Go</button>',
      '</main>',
      ''
    ].join('\n')
  );
  writeFixture(
    tmpDir,
    'public/js/sample.js',
    [
      '// document.getElementById("ignored-line-comment")',
      '/* document.querySelector("#ignored-block-comment") */',
      'const markup = `<div id="dyn-template-id"></div><span id="row-${idx}"></span>`;',
      'const elA = document.createElement("div");',
      'elA.id = "dyn-prop-id";',
      'const elB = document.createElement("div");',
      'elB.setAttribute("id", "dyn-attr-id");',
      'document.getElementById("app-shell");',
      'document.getElementById("dyn-template-id");',
      'document.getElementById("dyn-prop-id");',
      'document.getElementById("dyn-attr-id");',
      'document.querySelector("#live-btn");',
      'document.querySelectorAll("#app-shell button");',
      'elA.closest("#app-shell");',
      'document.querySelector(`[data-color="#abcdef"]`);',
      'document.querySelector(`#row-${idx}`);',
      ''
    ].join('\n')
  );

  const cleanResult = findOrphanedDomIds(tmpDir);
  assert.deepEqual(cleanResult.violations, [], 'clean fixture must have zero orphaned DOM ID violations');

  // 2b. Adding orphaned lookups fails with exact file, line, kind, and ID.
  writeFixture(
    tmpDir,
    'public/js/orphans.js',
    [
      'document.getElementById("commented-out-id");',
      'document.querySelector("#missing-qs-id");',
      'document.querySelectorAll("#app-shell #missing-qsa-id");',
      'node.closest("#missing-closest-id");',
      ''
    ].join('\n')
  );

  const orphanResult = findOrphanedDomIds(tmpDir);
  assert.equal(orphanResult.violations.length, 4, `expected 4 orphaned lookups, got ${orphanResult.violations.length}`);
  assert.ok(
    orphanResult.violations.some(v => v.file === 'public/js/orphans.js' && v.line === 1 && v.kind === 'getElementById' && v.id === 'commented-out-id'),
    'must flag getElementById targeting an HTML-commented ID'
  );
  assert.ok(
    orphanResult.violations.some(v => v.file === 'public/js/orphans.js' && v.line === 2 && v.kind === 'querySelector' && v.id === 'missing-qs-id'),
    'must flag orphaned querySelector #id'
  );
  assert.ok(
    orphanResult.violations.some(v => v.file === 'public/js/orphans.js' && v.line === 3 && v.kind === 'querySelectorAll' && v.id === 'missing-qsa-id'),
    'must flag orphaned querySelectorAll #id'
  );
  assert.ok(
    orphanResult.violations.some(v => v.file === 'public/js/orphans.js' && v.line === 4 && v.kind === 'closest' && v.id === 'missing-closest-id'),
    'must flag orphaned closest #id'
  );

  console.log('  ✓ Synthetic DOM ID parity self-tests passed (valid HTML/JS IDs, comments, interpolations, hex attrs, and orphan detection)');
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true });
}

console.log('🎉 ALL DOM ID CONTRACT ASSERTIONS PASSED!');
