'use strict';

/**
 * test/frontend_architecture_test.js
 *
 * Size guardrail of the new frontend: no TypeScript or CSS file under web/src/ may exceed 500
 * lines. There is no baseline of exceptions: split a file that grows past the limit.
 * (Global scope leaks and raw fetch() are caught by the module system and web/eslint.config.js.)
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const MAX_LINES = 500;

function countLines(text) {
  return text ? text.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n').length : 0;
}

function auditSizes(rootDir) {
  const src = path.join(rootDir, 'web', 'src');
  const files = fs.readdirSync(src, { recursive: true }).filter(f => /\.(?:tsx?|css)$/.test(f)).sort();
  const errors = [];
  for (const file of files) {
    const lines = countLines(fs.readFileSync(path.join(src, file), 'utf8'));
    if (lines > MAX_LINES) errors.push(`web/src/${file} has ${lines} lines (limit: ${MAX_LINES}); split it`);
  }
  return { count: files.length, errors };
}

console.log('🧪 Testing frontend architecture guardrails...');
const repo = auditSizes(ROOT);
assert.ok(repo.count > 150, `expected the whole of web/src, found ${repo.count} files`);
assert.deepEqual(repo.errors, []);
console.log(`  ✓ all ${repo.count} source files under web/src/ are <= ${MAX_LINES} lines`);

const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-arch-'));
try {
  const write = (rel, lines) => {
    const abs = path.join(tmpDir, 'web', 'src', rel);
    fs.mkdirSync(path.dirname(abs), { recursive: true });
    fs.writeFileSync(abs, '// ok\n'.repeat(lines));
  };
  write('a/fits.ts', 500);
  write('a/fits.css', 500);
  assert.deepEqual(auditSizes(tmpDir).errors, []);
  for (const rel of ['a/big.ts', 'a/big.tsx', 'big.css']) write(rel, 501);
  assert.equal(auditSizes(tmpDir).errors.length, 3);
  console.log('  ✓ a 501-line file of each kind is reported');
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true });
}
