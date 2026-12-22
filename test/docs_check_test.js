'use strict';

/**
 * test/docs_check_test.js
 *
 * Unit and integration tests for scripts/docs_check.js:
 *  1. Fails on missing backticked repository paths and allows explicit runtime paths
 *  2. Fails on stale documented Node test suite counts and passes on exact count
 *  3. Fails on unmatched / stray markdown code fences (mid-doc and unclosed EOF)
 *  4. Fails on banned pre-modularization monolith filenames across eslint.config.js,
 *     scripts/, web/ and test/ while allowing modular names and docs/history/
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
  writeFile(path.join(dir, 'web', 'src', 'shared', 'format.ts'), '// clean\n');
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
      'Existing: `scripts/helper.js` and `web/src/shared/format.ts`.',
      'Runtime allowlisted: `data/sagales/static.json`, `data/reports/`, `data/transit_history.db`, `app/arribo`.',
      'Missing: `scripts/does_not_exist.js` and `web/src/missing_file.ts`.'
    ].join('\n') + '\n'
  );
  const res = checkDocs(dir);
  assert.equal(res.failures, 2, `expected 2 missing path errors, got: ${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.includes('scripts/does_not_exist.js')));
  assert.ok(res.errors.some(e => e.includes('web/src/missing_file.ts')));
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

// 5. Banned monolith filenames fail across eslint.config.js, scripts/, web/, and test/
withFixture(dir => {
  writeFile(path.join(dir, 'eslint.config.js'), `// ${legacy('map')} defines globals\nmodule.exports = [];\n`);
  writeFile(path.join(dir, 'scripts', 'helper.js'), `// mirrors ${legacy('app')}\n`);
  writeFile(path.join(dir, 'web', 'src', 'shared', 'format.ts'), `// legacy /js/${legacy('i18n')} and js/${legacy('utils')}\n`);
  writeFile(path.join(dir, 'test', 'sample_a_test.js'), `// checks ${legacy('style', 'css')} and ${legacy('operators')}\n`);
  writeFile(path.join(dir, 'web', 'node_modules', 'dep', 'index.js'), `// ${legacy('app')} of a dependency\n`);

  const res = checkDocs(dir);
  assert.equal(res.failures, 6, `expected 6 banned monolith errors, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.startsWith('eslint.config.js:')));
  assert.ok(res.errors.some(e => e.startsWith('scripts/helper.js:')));
  assert.ok(res.errors.some(e => e.startsWith('web/src/shared/format.ts:') && e.includes('/js/' + legacy('i18n'))));
  assert.ok(res.errors.some(e => e.startsWith('web/src/shared/format.ts:') && e.includes('js/' + legacy('utils'))));
  assert.ok(res.errors.some(e => e.startsWith('test/sample_a_test.js:') && e.includes(legacy('style', 'css'))));
  assert.ok(res.errors.some(e => e.startsWith('test/sample_a_test.js:') && e.includes(legacy('operators'))));
});

// 6. Modular names and docs/history/ do not trigger false positives
withFixture(dir => {
  writeFile(
    path.join(dir, 'web', 'src', 'shared', 'format.ts'),
    [
      `// Valid modular names:`,
      `// screens/observatori/${legacy('operators')}, i18n/${legacy('i18n')} and shared/${legacy('utils')}`,
      `// web/src/map/network-${legacy('map')}`,
      `// web/src/map/networkMap.ts`,
      `// web/src/styles/dades.css and web/src/styles/plan.css`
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
  assert.equal(res.failures, 0, `expected 0 errors for modular names and excluded docs/, got:\n${res.errors.join('\n')}`);
});

// 7. Frontend CSS entrypoint, CSS core, and i18n namespace live-filesystem parity checks
withFixture(dir => {
  const styles = path.join(dir, 'web', 'src', 'styles');
  const dict = path.join(dir, 'web', 'src', 'shared', 'i18n', 'dict');
  writeFile(path.join(styles, 'base.css'), '/* base */\n');
  writeFile(path.join(styles, 'index.css'), '/* index */\n');
  writeFile(path.join(styles, 'core', 'tokens.css'), '/* tokens */\n');
  writeFile(path.join(styles, 'core', 'utilities.css'), '/* utilities */\n');
  writeFile(path.join(dict, 'common', 'es.ts'), '// common\n');
  writeFile(path.join(dict, 'main', 'es.ts'), '// main\n');

  for (const guide of GUIDES) {
    writeFile(path.join(dir, guide), `# ${guide}\nUses base.css and index.css.\n`);
  }
  // Omit index.css in README.md, utilities.css in UI_GUIDE.md, and main namespace in AGENTS.md
  writeFile(path.join(dir, 'README.md'), '# README\nUses base.css only.\n');
  writeFile(path.join(dir, 'UI_GUIDE.md'), '# UI Guide\nEntrypoints: base.css, index.css.\nCore: tokens.css.\n');
  writeFile(
    path.join(dir, 'AGENTS.md'),
    '# AGENTS\n- Strings are in `web/src/shared/i18n/dict/` (namespace `common`).\nEntrypoints: base.css, index.css.\n'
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
    '# AGENTS\n- Strings are in `web/src/shared/i18n/dict/` (namespaces `common`, `main`).\nEntrypoints: base.css, index.css.\n'
  );
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors once parity synced, got:\n${good.errors.join('\n')}`);
});

// 8. Retired monolithic i18n filenames fail when cited outside a namespace subdirectory
withFixture(dir => {
  writeFile(path.join(dir, 'web', 'src', 'shared', 'i18n', 'dict', 'common', 'es.ts'), '// common es\n');
  writeFile(path.join(dir, 'web', 'src', 'shared', 'i18n', 'dict', 'common', 'en.ts'), '// common en\n');
  writeFile(
    path.join(dir, 'AGENTS.md'),
    [
      '# AGENTS',
      '- Strings: `web/src/shared/i18n/dict/` (`common`), `web/src/shared/i18n/dict/common/es.ts`.',
      '- Stale bare refs: `ca.js`, `es.js`, `en.js`.',
      '- Stale flat paths: `/js/i18n/es.js` and `public/js/i18n/{ca,es,en}.js`.'
    ].join('\n') + '\n'
  );

  const res = checkDocs(dir);
  const retired = res.errors.filter(e => e.includes('Retired monolithic i18n path'));
  assert.equal(retired.length, 5, `expected 5 retired i18n errors, got:\n${res.errors.join('\n')}`);
  assert.equal(res.failures, 5, `expected nothing else, got:\n${res.errors.join('\n')}`);
});

// 9. Claims about the old frontend fail in GUIDES
withFixture(dir => {
  const claims = [
    'The build recursively minifies JS and CSS.',
    'Scripts include a recursive minifier.',
    'HTML, `sw.js` and the manifest are served unchanged.',
    'public/ is the frontend source.',
    'The browser code lives in public/js.',
    'The frontend is vanilla JS.',
    'There is no build step for development.',
    'scripts/minify_public.js bundles it.',
    'Bump the `?v=` versions.',
    'Leaflet is loaded from unpkg.'
  ];
  for (const claim of claims) {
    writeFile(path.join(dir, 'README.md'), `# README\n${claim}\n`);
    const res = checkDocs(dir);
    assert.ok(
      res.errors.some(e => e.startsWith('README.md:') && e.includes('Stale build claim')),
      `expected a stale build claim for "${claim}", got:\n${res.errors.join('\n')}`
    );
  }
  writeFile(
    path.join(dir, 'README.md'),
    '# README\n`public/` is generated, never source. There is no asset version to bump by hand.\n'
  );
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors for true claims, got:\n${good.errors.join('\n')}`);
});

// 10. Banned monolith references fail in GUIDES and active docs/
withFixture(dir => {
  writeFile(path.join(dir, 'README.md'), `# README\nEdit ${legacy('style', 'css')} directly.\n`);
  writeFile(path.join(dir, 'docs', 'plan', 'ACTIVE_PLAN.md'), `# Plan\nTouch js/${legacy('app')} and ${legacy('networkMap')}.\n`);

  const res = checkDocs(dir);
  assert.equal(res.failures, 3, `expected 3 banned monolith errors in GUIDES/docs, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.startsWith('README.md:') && e.includes(legacy('style', 'css'))));
  assert.ok(res.errors.some(e => e.startsWith('docs/plan/ACTIVE_PLAN.md:') && e.includes(legacy('app'))));
  assert.ok(res.errors.some(e => e.startsWith('docs/plan/ACTIVE_PLAN.md:') && e.includes(legacy('networkMap'))));
});

// 11. Recursive multi-brace expansion detects missing files and stays bounded
withFixture(dir => {
  const dict = path.join(dir, 'web', 'src', 'shared', 'i18n', 'dict');
  writeFile(path.join(dict, 'common', 'es.ts'), '// common es\n');
  writeFile(path.join(dict, 'common', 'en.ts'), '// common en\n');
  writeFile(path.join(dict, 'main', 'es.ts'), '// main es\n');
  // Intentionally omit main/en.ts
  writeFile(path.join(dir, 'AGENTS.md'), '# AGENTS\n- Strings: `web/src/shared/i18n/dict/` (`common`, `main`).\n');
  writeFile(path.join(dir, 'README.md'), '# README\nLocale files: `web/src/shared/i18n/dict/{common,main}/{es,en}.ts`.\n');

  const bad = checkDocs(dir);
  assert.equal(bad.failures, 1, `expected 1 missing multi-brace path error, got:\n${bad.errors.join('\n')}`);
  assert.ok(bad.errors[0].includes('README.md') && bad.errors[0].includes('web/src/shared/i18n/dict/main/en.ts'));

  // Add the missing file and also verify a huge brace expression stays bounded without hanging
  writeFile(path.join(dict, 'main', 'en.ts'), '// main en\n');
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors once multi-brace files exist, got:\n${good.errors.join('\n')}`);

  writeFile(
    path.join(dir, 'OPERATIONS.md'),
    '# OPERATIONS\nBounded: `web/{a,b}/{c,d}/{e,f}/{g,h}/{i,j}/{k,l}/{m,n}/{o,p}.ts`.\n'
  );
  const bounded = checkDocs(dir);
  assert.ok(bounded.failures > 0 && bounded.failures <= 128, `expected bounded failures (1..128), got ${bounded.failures}`);
});

// 11b. public/ is build output: only the folder itself and its fixed files may be named
withFixture(dir => {
  writeFile(path.join(dir, 'public', 'js', 'built.js'), '// present in this checkout\n');
  writeFile(path.join(dir, 'README.md'), '# README\nServed: `public/`, `public/sw.js`, `public/assets/`.\n');
  assert.equal(checkDocs(dir).failures, 0);
  writeFile(path.join(dir, 'README.md'), '# README\nEdit `public/js/built.js` or `public/{js,css}/x.js`.\n');
  const bad = checkDocs(dir);
  assert.equal(bad.failures, 3, `expected 3 generated-path errors, got:\n${bad.errors.join('\n')}`);
});

// 11c. web/README.md may name paths, scripts and npm scripts relative to web/
withFixture(dir => {
  writeFile(path.join(dir, 'web', 'package.json'), JSON.stringify({ scripts: { dev: 'vite' } }));
  writeFile(path.join(dir, 'web', 'src', 'map', 'base.ts'), '// map\n');
  writeFile(path.join(dir, 'web', 'README.md'), '# web\nRun `npm run dev`. Maps are in `src/map/`.\n');
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors, got:\n${good.errors.join('\n')}`);
  writeFile(path.join(dir, 'web', 'README.md'), '# web\nRun `npm run nope`. See `src/gone/`.\n');
  const bad = checkDocs(dir);
  assert.equal(bad.failures, 2, `expected 2 errors, got:\n${bad.errors.join('\n')}`);
});

// 12. Backticked :line, :Lline, and :line-line path suffixes are validated on disk
withFixture(dir => {
  writeFile(
    path.join(dir, 'README.md'),
    [
      '# README',
      'Valid: `scripts/helper.js:1`, `scripts/helper.js:L1`, `scripts/helper.js:1-10`, `scripts/helper.js:L1-L10`.',
      'Missing: `scripts/ghost.js:42`, `scripts/missing.js:L10-L20`.'
    ].join('\n') + '\n'
  );

  const res = checkDocs(dir);
  assert.equal(res.failures, 2, `expected 2 missing :line path errors, got:\n${res.errors.join('\n')}`);
  assert.ok(res.errors.some(e => e.includes('README.md') && e.includes('scripts/ghost.js:42')));
  assert.ok(res.errors.some(e => e.includes('README.md') && e.includes('scripts/missing.js:L10-L20')));
});

// 13. Markdown #anchor links (cross-file and same-file) validate against target headings
withFixture(dir => {
  writeFile(
    path.join(dir, 'OPERATIONS.md'),
    [
      '# Operations Guide',
      '## Certificate chain rotations',
      '### Repeated Heading',
      '### Repeated Heading',
      '```markdown',
      '## Heading Inside Fence',
      '```'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'README.md'),
    [
      '# README',
      '## Local Section',
      'Valid cross-file: [certs](OPERATIONS.md#certificate-chain-rotations) and [dup](OPERATIONS.md#repeated-heading-1).',
      'Valid same-file: [local](#local-section).',
      'Broken cross-file: [missing](OPERATIONS.md#no-such-heading) and [fenced](OPERATIONS.md#heading-inside-fence).',
      'Broken same-file: [bad-local](#nonexistent-anchor).',
      '```markdown',
      '[ignored-in-fence](OPERATIONS.md#ignored-broken-anchor)',
      '```'
    ].join('\n') + '\n'
  );

  const bad = checkDocs(dir);
  assert.equal(bad.failures, 3, `expected 3 broken anchor errors, got:\n${bad.errors.join('\n')}`);
  assert.ok(bad.errors.some(e => e.includes('README.md') && e.includes('OPERATIONS.md#no-such-heading')));
  assert.ok(bad.errors.some(e => e.includes('README.md') && e.includes('OPERATIONS.md#heading-inside-fence')));
  assert.ok(bad.errors.some(e => e.includes('README.md') && e.includes('#nonexistent-anchor')));

  writeFile(
    path.join(dir, 'README.md'),
    [
      '# README',
      '## Local Section',
      'Valid: [certs](OPERATIONS.md#certificate-chain-rotations), [dup](OPERATIONS.md#repeated-heading-1), [local](#local-section).'
    ].join('\n') + '\n'
  );
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors with valid anchors, got:\n${good.errors.join('\n')}`);
});

// 14. Cross-guide i18n namespace parity flags omissions in README.md and OPERATIONS.md
withFixture(dir => {
  for (const ns of ['common', 'main', 'dades']) {
    writeFile(path.join(dir, 'web', 'src', 'shared', 'i18n', 'dict', ns, 'es.ts'), `// ${ns}\n`);
  }
  const locales = (list) => `Locales: \`web/src/shared/i18n/dict/{${list}}/es.ts\`.\n`;

  writeFile(path.join(dir, 'AGENTS.md'), '# AGENTS\n- Strings: `web/src/shared/i18n/dict/` (`common`, `main`, `dades`).\n');
  writeFile(path.join(dir, 'README.md'), `# README\n${locales('common,main')}`);
  writeFile(path.join(dir, 'OPERATIONS.md'), `# OPERATIONS\n${locales('common,dades')}`);

  const bad = checkDocs(dir);
  assert.equal(bad.failures, 2, `expected 2 cross-guide i18n parity errors, got:\n${bad.errors.join('\n')}`);
  assert.ok(bad.errors.some(e => e.startsWith('README.md:') && e.includes('dades')));
  assert.ok(bad.errors.some(e => e.startsWith('OPERATIONS.md:') && e.includes('main')));

  writeFile(path.join(dir, 'README.md'), `# README\n${locales('common,main,dades')}`);
  writeFile(path.join(dir, 'OPERATIONS.md'), `# OPERATIONS\n${locales('common,main,dades')}`);
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors once cross-guide i18n synced, got:\n${good.errors.join('\n')}`);
});

// 15. compose.yaml memory limits and ARRIBO_* flag parity
withFixture(dir => {
  writeFile(
    path.join(dir, 'compose.yaml'),
    [
      'services:',
      '  arribo:',
      '    environment:',
      '      - PORT=3000',
      '      - GOGC=50',
      '      - GOMEMLIMIT=384MiB',
      '      - ARRIBO_GTFSRT=${ARRIBO_GTFSRT:-1}',
      '      - ARRIBO_MCP=${ARRIBO_MCP:-1}',
      '    deploy:',
      '      resources:',
      '        limits:',
      '          memory: 600M',
      '        reservations:',
      '          memory: 80M'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'OPERATIONS.md'),
    '# OPERATIONS\n`GOGC=100` / `GOMEMLIMIT=256MiB` and the 400 MB Compose limit remain. Toggle `ARRIBO_PHANTOM_BUS=1`. Also `PORT`, `ARRIBO_GTFSRT`, `ARRIBO_MCP`.\n'
  );
  writeFile(
    path.join(dir, 'CLAUDE.md'),
    '# CLAUDE\n| `GOGC` / `GOMEMLIMIT` | `75` / `512MiB` in compose | Note |\n- Compose: 512 MB limit.\n'
  );

  const bad = checkDocs(dir);
  assert.equal(bad.failures, 7, `expected 7 compose parity errors, got:\n${bad.errors.join('\n')}`);
  assert.ok(bad.errors.some(e => e.startsWith('OPERATIONS.md:') && e.includes('Mismatched GOGC')));
  assert.ok(bad.errors.some(e => e.startsWith('OPERATIONS.md:') && e.includes('Mismatched GOMEMLIMIT')));
  assert.ok(bad.errors.some(e => e.startsWith('OPERATIONS.md:') && e.includes('Mismatched Compose memory limit')));
  assert.ok(bad.errors.some(e => e.startsWith('OPERATIONS.md:') && e.includes('ARRIBO_PHANTOM_BUS')));
  assert.ok(bad.errors.some(e => e.startsWith('CLAUDE.md:') && e.includes('Mismatched GOGC')));
  assert.ok(bad.errors.some(e => e.startsWith('CLAUDE.md:') && e.includes('Mismatched GOMEMLIMIT')));
  assert.ok(bad.errors.some(e => e.startsWith('CLAUDE.md:') && e.includes('Mismatched Compose memory limit')));

  writeFile(
    path.join(dir, 'OPERATIONS.md'),
    '# OPERATIONS\n`GOGC=50` / `GOMEMLIMIT=384MiB` and the 600 MB Compose limit remain. Toggle `ARRIBO_GTFSRT=1`. Also `PORT`, `ARRIBO_MCP`.\n'
  );
  writeFile(
    path.join(dir, 'CLAUDE.md'),
    '# CLAUDE\n| `GOGC` / `GOMEMLIMIT` | `50` / `384MiB` in compose | Note |\n- Compose: 600 MB limit.\n'
  );
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors when compose parity matches, got:\n${good.errors.join('\n')}`);
});

// 16. Environment variable table parity against app/*.go and compose.yaml
withFixture(dir => {
  writeFile(
    path.join(dir, 'app', 'config.go'),
    [
      'package main',
      'import "os"',
      'func readCfg() {',
      '  _ = os.Getenv("PORT")',
      '  _, _ = os.LookupEnv("DATA_DIR")',
      '  _ = os.Getenv("ARRIBO_MOVENTIS")',
      '  _ = os.Getenv("ARRIBO_MOVENTIS_ALL")',
      '}'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'app', 'config_test.go'),
    'package main\nimport "os"\nfunc testOnly() { _ = os.Getenv("TEST_ONLY_ENV") }\n'
  );
  writeFile(
    path.join(dir, 'compose.yaml'),
    'services:\n  arribo:\n    environment:\n      - GOGC=50\n'
  );
  // Full names in OPERATIONS.md keep the compose/Go env coverage check quiet;
  // this fixture exercises only env-table parity.
  writeFile(
    path.join(dir, 'OPERATIONS.md'),
    '# OPERATIONS\nCovers `GOGC` and `ARRIBO_MOVENTIS_ALL`.\n'
  );
  writeFile(
    path.join(dir, 'README.md'),
    [
      '# README',
      '| Variable | Default | Purpose |',
      '| --- | --- | --- |',
      '| `PORT` / `DATA_DIR` / `GOGC` | `3000` | Valid |',
      '| `STALE_REMOVED_VAR` | unset | Removed |',
      '| `TEST_ONLY_ENV` | unset | Only in _test.go |'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'CLAUDE.md'),
    [
      '# CLAUDE',
      '| Variable | Default | Notes |',
      '| --- | --- | --- |',
      '| `ARRIBO_MOVENTIS` / `_ALL` / `_NONEXISTENT` | `1` | Shorthand test |'
    ].join('\n') + '\n'
  );

  const bad = checkDocs(dir);
  assert.equal(bad.failures, 3, `expected 3 unknown env var errors, got:\n${bad.errors.join('\n')}`);
  assert.ok(bad.errors.some(e => e.startsWith('README.md:') && e.includes('STALE_REMOVED_VAR')));
  assert.ok(bad.errors.some(e => e.startsWith('README.md:') && e.includes('TEST_ONLY_ENV')));
  assert.ok(bad.errors.some(e => e.startsWith('CLAUDE.md:') && e.includes('ARRIBO_MOVENTIS_NONEXISTENT')));

  writeFile(
    path.join(dir, 'README.md'),
    [
      '# README',
      '| Variable | Default | Purpose |',
      '| --- | --- | --- |',
      '| `PORT` / `DATA_DIR` / `GOGC` | `3000` | Valid |'
    ].join('\n') + '\n'
  );
  writeFile(
    path.join(dir, 'CLAUDE.md'),
    [
      '# CLAUDE',
      '| Variable | Default | Notes |',
      '| --- | --- | --- |',
      '| `ARRIBO_MOVENTIS` / `_ALL` | `1` | Valid |'
    ].join('\n') + '\n'
  );
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors with valid env var tables, got:\n${good.errors.join('\n')}`);
});

// 17. HTTP route parity against app/server.go and app/mcp.go
withFixture(dir => {
  writeFile(
    path.join(dir, 'app', 'server.go'),
    [
      'package main',
      'func (s *Server) buildRoutes() {',
      '  s.sseRoute = &routeEntry{paths: []*route{compileRoute("/api/fleet/events")}}',
      '  s.get(p("/api/health", "/health"), s.hHealth)',
      '  s.get(p("/api/line/:lineId"), s.hLine)',
      '  s.get(p("/api/analytics/ranking", "/api/analytics/termometre"), s.hAnalytics)',
      '  s.get(p("/api/*"), s.hNotFound)',
      '}'
    ].join('\n') + '\n'
  );
  writeFile(path.join(dir, 'app', 'mcp.go'), 'package main\n');
  writeFile(
    path.join(dir, 'README.md'),
    [
      '# README',
      'Valid: `/api/health`, `/api/fleet/events`, `/api/line/:id`, `/api/line/1`, `/api/analytics/{ranking,termometre}`, `/mcp`.',
      'Invalid: `/api/removed/endpoint` and `/api/analytics/{ranking,missing}`.',
      '```bash',
      'curl http://localhost:3000/api/fenced/ignored',
      '```'
    ].join('\n') + '\n'
  );

  const bad = checkDocs(dir);
  assert.equal(bad.failures, 2, `expected 2 unregistered route errors, got:\n${bad.errors.join('\n')}`);
  assert.ok(bad.errors.some(e => e.startsWith('README.md:') && e.includes('/api/removed/endpoint')));
  assert.ok(bad.errors.some(e => e.startsWith('README.md:') && e.includes('/api/analytics/missing')));

  writeFile(
    path.join(dir, 'README.md'),
    '# README\nValid: `/api/health`, `/api/fleet/events`, `/api/line/:id`, `/api/analytics/{ranking,termometre}`, `/mcp`.\n'
  );
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors with registered routes, got:\n${good.errors.join('\n')}`);
});

// 18. Environment variable parity: passing fixture (Go, compose.yaml, .env.example, OPERATIONS.md)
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

// 19. Environment variable parity: fails on undocumented Go vars, missing OPERATIONS.md compose vars, and .env.example drift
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

// 20. Stale DATA_DIR history-only and ARRIBO_MOVENTIS_LINES boolean-default claims fail in GUIDES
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

// 21. UI_GUIDE.md token parity against web/src/styles/core/tokens.css (including var() aliases and graceful skip)
withFixture(dir => {
  // Minimal fixture without web/src/styles/core/tokens.css skips token parity gracefully
  writeFile(
    path.join(dir, 'UI_GUIDE.md'),
    [
      '# UI Guide',
      '| Token | Dark Mode Value | Light Mode Value | Description |',
      '|---|---|---|---|',
      '| `--bg-main` | `#09090b` | `#f4f4f5` | Page root background |'
    ].join('\n') + '\n'
  );
  const skipped = checkDocs(dir);
  assert.equal(skipped.failures, 0, `expected graceful skip without tokens.css, got:\n${skipped.errors.join('\n')}`);

  // Add tokens.css with dark, light (including var() aliases), and button tokens
  writeFile(
    path.join(dir, 'web', 'src', 'styles', 'core', 'tokens.css'),
    [
      ':root,',
      '[data-theme="dark"] {',
      '  --c10-primary: #34d399;',
      '  --bg-main: #111315;',
      '  --brand: #34d399;',
      '  --brand-tint: rgba(52, 211, 153, 0.14);',
      '  --btn-font-weight: 600;',
      '  --btn-radius-md: 12px;',
      '  --btn-primary-bg: var(--action);',
      '  --btn-primary-shadow: none;',
      '  --action: #34d399;',
      '}',
      '',
      '[data-theme="light"] {',
      '  --c10-primary: var(--brand);',
      '  --bg-main: #f3f4f6;',
      '  --brand: #006950;',
      '  --brand-tint: rgba(0, 105, 80, 0.09);',
      '  --btn-font-weight: 600;',
      '  --btn-radius-md: 12px;',
      '  --btn-primary-bg: var(--action);',
      '  --btn-primary-shadow: none;',
      '  --action: #006950;',
      '}'
    ].join('\n') + '\n'
  );

  // Stale hex, stale resolved light alias, and stale button tokens fail
  writeFile(
    path.join(dir, 'UI_GUIDE.md'),
    [
      '# UI Guide',
      'Core: `tokens.css`.',
      '',
      '| Token | Dark | Light | Use |',
      '|---|---|---|---|',
      '| `--brand` / `--brand-tint` | `#10b981` / 12% | `#047857` / 10% | Brand |',
      '',
      '| Token | Dark Mode Value | Light Mode Value | Description |',
      '|---|---|---|---|',
      '| `--c10-primary` | `#34d399` | `#047857` | Brand alias |',
      '| `--bg-main` | `#09090b` | `#f3f4f6` | Background |',
      '',
      '| Token | Value | Description |',
      '|---|---|---|',
      '| `--btn-font-weight` | `700` | Weight |',
      '| `--btn-radius-md` | `8px` | Radius |',
      '| `--btn-primary-shadow` | `0 2px 8px var(--c10-primary-glow)` | Shadow |'
    ].join('\n') + '\n'
  );
  const bad = checkDocs(dir);
  assert.ok(bad.failures >= 6, `expected token parity failures, got (${bad.failures}):\n${bad.errors.join('\n')}`);
  assert.ok(bad.errors.some(e => e.includes('--brand (dark)') && e.includes('#10b981') && e.includes('#34d399')));
  assert.ok(bad.errors.some(e => e.includes('--c10-primary (light)') && e.includes('#047857') && e.includes('#006950')));
  assert.ok(bad.errors.some(e => e.includes('--bg-main (dark)') && e.includes('#09090b') && e.includes('#111315')));
  assert.ok(bad.errors.some(e => e.includes('--btn-font-weight') && e.includes('700') && e.includes('600')));
  assert.ok(bad.errors.some(e => e.includes('--btn-radius-md') && e.includes('8px') && e.includes('12px')));
  assert.ok(bad.errors.some(e => e.includes('--btn-primary-shadow') && e.includes('none')));

  // Synchronized UI_GUIDE.md passes with 0 errors
  writeFile(
    path.join(dir, 'UI_GUIDE.md'),
    [
      '# UI Guide',
      'Core: `tokens.css`.',
      '',
      '| Token | Dark | Light | Use |',
      '|---|---|---|---|',
      '| `--brand` / `--brand-tint` | `#34d399` / 14% | `#006950` / 9% | Brand |',
      '',
      '| Token | Dark Mode Value | Light Mode Value | Description |',
      '|---|---|---|---|',
      '| `--c10-primary` | `#34d399` | `#006950` | Brand alias |',
      '| `--bg-main` | `#111315` | `#f3f4f6` | Background |',
      '',
      '| Token | Value | Description |',
      '|---|---|---|',
      '| `--btn-font-weight` | `600` | Weight |',
      '| `--btn-radius-md` | `12px` | Radius |',
      '| `--btn-primary-bg` | `var(--action)` | Fill |',
      '| `--btn-primary-shadow` | `none` | Shadow |'
    ].join('\n') + '\n'
  );
  const good = checkDocs(dir);
  assert.equal(good.failures, 0, `expected 0 errors for synced tokens, got:\n${good.errors.join('\n')}`);
});

// 22. Cleaned repository passes via both checkDocs() and CLI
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
