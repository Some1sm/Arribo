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
  writeFile(
    path.join(dir, 'docs', 'catalonia-review', 'gemini-raw', 'lane3.md'),
    `Raw archive mention of public/js/${legacy('app')} and public/css/${legacy('style', 'css')}.\n`
  );
  writeFile(
    path.join(dir, 'docs', 'research', 'catalonia-2026', '02-rodalies-trains.md'),
    `- ComputingVictor/Renfetraso: \`${legacy('app')}\`, README\n`
  );

  const res = checkDocs(dir);
  assert.equal(res.failures, 0, `expected 0 errors for valid modular paths and excluded docs/, got:\n${res.errors.join('\n')}`);
});

// 7. Frontend CSS entrypoint, CSS core, and i18n namespace live-filesystem parity checks
withFixture(dir => {
  writeFile(path.join(dir, 'public', 'css', 'base.css'), '/* base */\n');
  writeFile(path.join(dir, 'public', 'css', 'index.css'), '/* index */\n');
  writeFile(path.join(dir, 'public', 'css', 'core', 'tokens.css'), '/* tokens */\n');
  writeFile(path.join(dir, 'public', 'css', 'core', 'utilities.css'), '/* utilities */\n');
  writeFile(path.join(dir, 'public', 'js', 'i18n', legacy('i18n')), '// loader\n');
  writeFile(path.join(dir, 'public', 'js', 'i18n', 'common', 'es.js'), '// common\n');
  writeFile(path.join(dir, 'public', 'js', 'i18n', 'main', 'es.js'), '// main\n');

  for (const guide of GUIDES) {
    writeFile(path.join(dir, guide), `# ${guide}\nUses base.css and index.css.\n`);
  }
  // Omit index.css in README.md, utilities.css in UI_GUIDE.md, and main namespace in AGENTS.md
  writeFile(path.join(dir, 'README.md'), '# README\nUses base.css only.\n');
  writeFile(path.join(dir, 'UI_GUIDE.md'), '# UI Guide\nEntrypoints: base.css, index.css.\nCore: tokens.css.\n');
  writeFile(
    path.join(dir, 'AGENTS.md'),
    '# AGENTS\n- Uses `public/js/i18n/` (`public/js/i18n/i18n.js`, namespace `common`).\nEntrypoints: base.css, index.css.\n'
  );

  const bad = checkDocs(dir);
  assert.equal(bad.failures, 3, `expected 3 parity errors, got:\n${bad.errors.join('\n')}`);
  assert.ok(bad.errors.some(e => e.startsWith('README.md:') && e.includes('index.css')));
  assert.ok(bad.errors.some(e => e.startsWith('UI_GUIDE.md:') && e.includes('utilities.css')));
  assert.ok(bad.errors.some(e => e.startsWith('AGENTS.md:') && e.includes('main')));

  // Sync all three guides and verify 0 errors
  writeFile(path.join(dir, 'README.md'), '# README\nUses base.css and index.css.\n');
  writeFile(path.join(dir, 'UI_GUIDE.md'), '# UI Guide\nEntrypoints: base.css, index.css.\nCore: tokens.css, utilities.css.\n');
  writeFile(
    path.join(dir, 'AGENTS.md'),
    '# AGENTS\n- Uses `public/js/i18n/` (`public/js/i18n/i18n.js`, namespaces `common`, `main`).\nEntrypoints: base.css, index.css.\n'
  );
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors once parity synced, got:\n${good.errors.join('\n')}`);
});

// 8. Retired monolithic i18n filenames fail when cited outside a namespace subdirectory
withFixture(dir => {
  writeFile(path.join(dir, 'public', 'js', 'i18n', 'common', 'es.js'), '// common es\n');
  writeFile(path.join(dir, 'public', 'js', 'i18n', 'common', 'en.js'), '// common en\n');
  writeFile(
    path.join(dir, 'AGENTS.md'),
    [
      '# AGENTS',
      '- Uses `public/js/i18n/` (`common`) and `public/js/i18n/common/es.js` plus `public/js/i18n/{common}/{es,en}.js`.',
      '- Stale bare refs: `ca.js`, `es.js`, `en.js`.',
      '- Stale flat paths: `/js/i18n/es.js` and `public/js/i18n/{ca,es,en}.js`.'
    ].join('\n') + '\n'
  );

  const res = checkDocs(dir);
  assert.equal(res.failures, 5, `expected 5 retired i18n errors, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.every(e => e.includes('Retired monolithic i18n path')));
});

// 9. Stale recursive JS minification and unchanged HTML/sw.js claims fail in GUIDES
withFixture(dir => {
  writeFile(path.join(dir, 'README.md'), '# README\nThe build recursively minifies JS and CSS.\n');
  writeFile(path.join(dir, 'CLAUDE.md'), '# CLAUDE\nScripts include a recursive minifier.\n');
  writeFile(path.join(dir, 'OPERATIONS.md'), '# OPERATIONS\nHTML, `sw.js` and the manifest are served unchanged.\n');

  const res = checkDocs(dir);
  assert.equal(res.failures, 3, `expected 3 stale build claim errors, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.startsWith('README.md:') && e.includes('Stale build claim')));
  assert.ok(res.errors.some(e => e.startsWith('CLAUDE.md:') && e.includes('Stale build claim')));
  assert.ok(res.errors.some(e => e.startsWith('OPERATIONS.md:') && e.includes('Stale build claim')));
});

// 10. Banned monolith references fail in GUIDES and active docs/
withFixture(dir => {
  writeFile(path.join(dir, 'README.md'), `# README\nEdit public/css/${legacy('style', 'css')} directly.\n`);
  writeFile(path.join(dir, 'docs', 'plan', 'ACTIVE_PLAN.md'), `# Plan\nTouch public/js/${legacy('app')} and ${legacy('networkMap')}.\n`);

  const res = checkDocs(dir);
  assert.equal(res.failures, 3, `expected 3 banned monolith errors in GUIDES/docs, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.startsWith('README.md:') && e.includes(legacy('style', 'css'))));
  assert.ok(res.errors.some(e => e.startsWith('docs/plan/ACTIVE_PLAN.md:') && e.includes(legacy('app'))));
  assert.ok(res.errors.some(e => e.startsWith('docs/plan/ACTIVE_PLAN.md:') && e.includes(legacy('networkMap'))));
});

// 11. Environment variable parity: passing fixture (Go, compose.yaml, .env.example, OPERATIONS.md)
withFixture(dir => {
  writeFile(
    path.join(dir, 'app', 'config.go'),
    [
      'package main',
      'import "os"',
      'func readCfg() {',
      '  _ = os.Getenv("PORT")',
      '  _ = os.Getenv("SNAPSHOT_RETENTION_HOURS")',
      '  _ = os.Getenv("ARRIBO_MCP_TOKEN")',
      '  _, _ = os.LookupEnv("ARRIBO_SPECIAL_LINES")',
      '  _ = envNumberOr("RATE_LIMIT_ANALYTICS_MAX", 12)',
      '}'
    ].join('\n') + '\n'
  );
  // Test files must be ignored by the Go env scanner.
  writeFile(
    path.join(dir, 'app', 'config_test.go'),
    'package main\nimport "os"\nfunc testOnly() { _ = os.Getenv("TEST_ONLY_UNDOC_VAR") }\n'
  );
  writeFile(
    path.join(dir, 'compose.yaml'),
    [
      'services:',
      '  arribo:',
      '    environment:',
      '      - PORT=3000',
      '      - TZ=Europe/Madrid',
      '      - SNAPSHOT_RETENTION_HOURS=${SNAPSHOT_RETENTION_HOURS:-6}',
      '      - ARRIBO_MCP=${ARRIBO_MCP:-1}',
      '      - ARRIBO_MCP_TOKEN=${ARRIBO_MCP_TOKEN:-}',
      '  cloudflared:',
      '    environment:',
      '      - TUNNEL_TOKEN=${CLOUDFLARE_TUNNEL_TOKEN:?required}'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, '.env.example'),
    [
      'PORT=3000',
      'SNAPSHOT_RETENTION_HOURS=6',
      'ARRIBO_MCP_TOKEN=',
      'CLOUDFLARE_TUNNEL_TOKEN='
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'OPERATIONS.md'),
    [
      '# Operations',
      'Vars: `PORT`, `SNAPSHOT_RETENTION_HOURS`, `ARRIBO_MCP`, `ARRIBO_MCP_TOKEN`, `RATE_LIMIT_ANALYTICS_MAX`.'
    ].join('\n') + '\n'
  );
  writeFile(path.join(dir, 'README.md'), '# README\nUses `ARRIBO_SPECIAL_LINES`.\n');

  const res = checkDocs(dir);
  assert.equal(res.failures, 0, `expected 0 errors on synced env parity fixture, got:\n${res.errors.join('\n')}`);
});

// 12. Environment variable parity: fails on undocumented Go vars, missing OPERATIONS.md compose vars, and .env.example drift
withFixture(dir => {
  writeFile(
    path.join(dir, 'app', 'server.go'),
    [
      'package main',
      'import "os"',
      'func readCfg() {',
      '  _ = os.Getenv("UNDOC_GO_FLAG")',
      '  _ = envNumberOr("UNDOC_RATE_LIMIT", 30)',
      '}'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'compose.yaml'),
    [
      'services:',
      '  arribo:',
      '    environment:',
      '      - TZ=Europe/Madrid',
      '      - SNAPSHOT_RETENTION_HOURS=${SNAPSHOT_RETENTION_HOURS:-6}',
      '      - ARRIBO_MISSING_IN_OPS=${ARRIBO_MISSING_IN_OPS:-1}',
      '      - ARRIBO_MCP_TOKEN=${ARRIBO_MCP_TOKEN:-}'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, '.env.example'),
    'SNAPSHOT_RETENTION_HOURS=2\n'
  );
  writeFile(
    path.join(dir, 'OPERATIONS.md'),
    '# Operations\nDocuments `SNAPSHOT_RETENTION_HOURS` and `ARRIBO_MCP_TOKEN`.\n'
  );

  const res = checkDocs(dir);
  assert.equal(res.failures, 5, `expected 5 env parity errors, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.includes('Undocumented Go environment variable: UNDOC_GO_FLAG')));
  assert.ok(res.errors.some(e => e.includes('Undocumented Go environment variable: UNDOC_RATE_LIMIT')));
  assert.ok(res.errors.some(e => e.startsWith('OPERATIONS.md:') && e.includes('ARRIBO_MISSING_IN_OPS')));
  assert.ok(res.errors.some(e => e.startsWith('.env.example:') && e.includes('ARRIBO_MCP_TOKEN')));
  assert.ok(res.errors.some(e => e.startsWith('.env.example:') && e.includes('SNAPSHOT_RETENTION_HOURS')));
});

// 13. Stale DATA_DIR history-only and ARRIBO_MOVENTIS_LINES boolean-default claims fail in GUIDES
withFixture(dir => {
  writeFile(
    path.join(dir, 'CLAUDE.md'),
    [
      '# CLAUDE',
      '| `DATA_DIR` | `./data` | History DB directory only — **not** a global cache override |',
      '| `ARRIBO_MOVENTIS` / `_LINES` / `_MARESME` | `1` in compose | Moventis pollers |'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'AGENTS.md'),
    [
      '# AGENTS',
      'DATA_DIR controls',
      'history placement, not all caches; REPORTS_DIR independently controls reports.'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'README.md'),
    '# README\n| `ARRIBO_MOVENTIS` / `ARRIBO_MOVENTIS_LINES` | `1` in compose | Moventis pollers |\n'
  );

  const res = checkDocs(dir);
  assert.equal(res.failures, 4, `expected 4 stale env claim errors, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.startsWith('CLAUDE.md:') && e.includes('DATA_DIR')));
  assert.ok(res.errors.some(e => e.startsWith('CLAUDE.md:') && e.includes('ARRIBO_MOVENTIS_LINES')));
  assert.ok(res.errors.some(e => e.startsWith('AGENTS.md:') && e.includes('DATA_DIR')));
  assert.ok(res.errors.some(e => e.startsWith('README.md:') && e.includes('ARRIBO_MOVENTIS_LINES')));
});

// 14. Cleaned repository passes via both checkDocs() and CLI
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
