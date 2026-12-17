'use strict';

/**
 * test/docs_check_test.js
 *
 * Unit and integration tests for scripts/docs_check.js:
 *  1. Fails on missing backticked repository paths and allows explicit runtime paths
 *  2. Fails on stale documented Node test suite counts and passes on exact count
 *  3. Fails on unmatched / stray markdown code fences (mid-doc and unclosed EOF)
 *  4. Fails on banned pre-modularization monolith filenames across eslint.config.js,
 *     scripts/, public/, and test/ while allowing valid modular paths and docs/history/
 *  5. Passes cleanly on the actual repository via both API and CLI execution
 */

const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const { GUIDES, checkDocs } = require('../scripts/docs_check.js');

const ROOT = path.resolve(__dirname, '..');

function writeFile(dest, content) {
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  fs.writeFileSync(dest, content, 'utf8');
}

function createFixtureRepo() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-docs-check-'));
  writeFile(
    path.join(dir, 'package.json'),
    JSON.stringify({ name: 'fixture', scripts: { test: 'node test/run.js', lint: 'eslint .' } }, null, 2)
  );
  writeFile(path.join(dir, 'eslint.config.js'), 'module.exports = [];\n');
  writeFile(path.join(dir, 'scripts', 'helper.js'), '// clean script\n');
  writeFile(path.join(dir, 'public', 'js', 'shared', 'formatters.js'), '// clean\n');
  writeFile(path.join(dir, 'test', 'run.js'), '// runner\n');
  writeFile(path.join(dir, 'test', 'syntax_check.js'), '// excluded\n');
  writeFile(path.join(dir, 'test', 'sample_a_test.js'), '// suite 1\n');
  writeFile(path.join(dir, 'test', 'sample_b_test.js'), '// suite 2\n');

  for (const guide of GUIDES) {
    writeFile(path.join(dir, guide), `# ${guide}\n`);
  }
  return dir;
}

function withFixture(fn) {
  const dir = createFixtureRepo();
  try {
    fn(dir);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

// Construct banned filenames without embedding bare literals in this test file.
const legacy = (stem, ext = 'js') => `${stem}.${ext}`;

// 1. Clean fixture passes with 0 errors
withFixture(dir => {
  const res = checkDocs(dir);
  assert.equal(res.failures, 0, `expected 0 errors on clean fixture, got: ${res.errors.join('\n')}`);
});

// 2. Backticked repository paths: missing path fails, existing & allowlisted runtime paths pass
withFixture(dir => {
  writeFile(
    path.join(dir, 'README.md'),
    [
      '# README',
      'Existing: `scripts/helper.js` and `public/js/shared/formatters.js`.',
      'Runtime allowlisted: `data/sagales/static.json`, `data/reports/`, `data/transit_history.db`, `app/arribo`.',
      'Missing: `scripts/does_not_exist.js` and `public/js/missing_file.js`.'
    ].join('\n') + '\n'
  );
  const res = checkDocs(dir);
  assert.equal(res.failures, 2, `expected 2 missing path errors, got: ${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.includes('scripts/does_not_exist.js')));
  assert.ok(res.errors.some(e => e.includes('public/js/missing_file.js')));
});

// 3. Stale documented test suite count fails; exact count passes
withFixture(dir => {
  writeFile(
    path.join(dir, 'README.md'),
    '# README\nThis repo has 5 Node test suites.\n'
  );
  writeFile(
    path.join(dir, 'CLAUDE.md'),
    '# CLAUDE\nRuns 9 browser/data test suites.\n'
  );
  const bad = checkDocs(dir);
  assert.equal(bad.failures, 2, `expected 2 stale count errors, got: ${bad.errors.join('\n')}`);
  assert.ok(bad.errors.some(e => e.includes('README.md') && e.includes('documented 5, actual 2')));
  assert.ok(bad.errors.some(e => e.includes('CLAUDE.md') && e.includes('documented 9, actual 2')));

  writeFile(path.join(dir, 'README.md'), '# README\nThis repo has 2 Node test suites.\n');
  writeFile(path.join(dir, 'CLAUDE.md'), '# CLAUDE\nRuns 2 browser/data test suites.\n');
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors with matching counts, got: ${good.errors.join('\n')}`);
});

// 4. Unmatched / stray markdown code fences fail (both stray mid-doc fence and unclosed EOF fence)
withFixture(dir => {
  writeFile(
    path.join(dir, 'UI_GUIDE.md'),
    [
      '# UI Guide',
      '```html',
      '<button>OK</button>',
      '```',
      'Some text.',
      '```',
      '',
      '```css',
      'outline: 2px solid red;',
      '```'
    ].join('\n') + '\n'
  );
  const midDoc = checkDocs(dir);
  assert.ok(midDoc.failures >= 1, 'stray closing fence before fenced block must fail');
  assert.ok(midDoc.errors.some(e => e.includes('UI_GUIDE.md') && e.includes('code fence')));

  writeFile(
    path.join(dir, 'UI_GUIDE.md'),
    ['# UI Guide', '```js', 'const ok = true;'].join('\n') + '\n'
  );
  const unclosed = checkDocs(dir);
  assert.equal(unclosed.failures, 1, `unclosed fence at EOF must fail: ${unclosed.errors.join('\n')}`);
  assert.ok(unclosed.errors[0].includes('Unclosed code fence'));
});

// 5. Banned monolith filenames fail across eslint.config.js, scripts/, public/, and test/
withFixture(dir => {
  writeFile(path.join(dir, 'eslint.config.js'), `// ${legacy('map')} defines globals\nmodule.exports = [];\n`);
  writeFile(path.join(dir, 'scripts', 'helper.js'), `// mirrors ${legacy('app')}\n`);
  writeFile(path.join(dir, 'public', 'js', 'shared', 'formatters.js'), `// legacy /js/${legacy('i18n')} and public/js/${legacy('utils')}\n`);
  writeFile(path.join(dir, 'test', 'sample_a_test.js'), `// checks ${legacy('style', 'css')} and ${legacy('operators')}\n`);

  const res = checkDocs(dir);
  assert.equal(res.failures, 6, `expected 6 banned monolith errors, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.startsWith('eslint.config.js:')));
  assert.ok(res.errors.some(e => e.startsWith('scripts/helper.js:')));
  assert.ok(res.errors.some(e => e.startsWith('public/js/shared/formatters.js:') && e.includes('/js/' + legacy('i18n'))));
  assert.ok(res.errors.some(e => e.startsWith('public/js/shared/formatters.js:') && e.includes('public/js/' + legacy('utils'))));
  assert.ok(res.errors.some(e => e.startsWith('test/sample_a_test.js:') && e.includes(legacy('style', 'css'))));
  assert.ok(res.errors.some(e => e.startsWith('test/sample_a_test.js:') && e.includes(legacy('operators'))));
});

// 6. Valid modular paths and docs/history/ do not trigger false positives
withFixture(dir => {
  writeFile(
    path.join(dir, 'public', 'js', 'shared', 'formatters.js'),
    [
      `// Valid modular paths:`,
      `// public/js/screens/observatori/${legacy('operators')}`,
      `// public/js/i18n/${legacy('i18n')}`,
      `// public/js/shared/${legacy('utils')}`,
      `// /js/i18n/${legacy('i18n')}`,
      `// shared/${legacy('utils')}`
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'docs', 'history', 'ARCHITECTURE.md'),
    `# Legacy\nHistorically used ${legacy('app')}, ${legacy('map')}, ${legacy('style', 'css')}.\n`
  );

  const res = checkDocs(dir);
  assert.equal(res.failures, 0, `expected 0 errors for valid modular paths and docs/history/, got:\n${res.errors.join('\n')}`);
});

// 7. Cleaned repository passes via both checkDocs() and CLI
{
  const res = checkDocs(ROOT);
  assert.equal(res.failures, 0, `repository failed docs_check:\n${res.errors.join('\n')}`);

  const cli = spawnSync(process.execPath, [path.join(ROOT, 'scripts', 'docs_check.js')], {
    cwd: ROOT,
    encoding: 'utf8'
  });
  assert.equal(cli.status, 0, `CLI docs_check failed (exit ${cli.status}):\n${cli.stdout}\n${cli.stderr}`);
  assert.ok(cli.stdout.includes('Documentation check: 0 errors'), `unexpected CLI stdout: ${cli.stdout}`);
}

console.log('docs_check_test: all checks passed.');
