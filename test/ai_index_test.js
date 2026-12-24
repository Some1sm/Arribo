'use strict';

const assert = require('node:assert');
const cp = require('node:child_process');
const path = require('node:path');
const aiIndex = require('../scripts/ai_index.js');

const ROOT = path.resolve(__dirname, '..');

const index = aiIndex.buildIndex(ROOT);

// 1. Structural coverage across all codebase areas
assert.ok(index.stats.goFiles >= 40, `Expected >= 40 Go files, got ${index.stats.goFiles}`);
assert.ok(index.stats.routes >= 20, `Expected >= 20 HTTP routes, got ${index.stats.routes}`);
assert.ok(index.stats.webFiles >= 50, `Expected >= 50 frontend modules, got ${index.stats.webFiles}`);
assert.ok(index.stats.cssFiles >= 40, `Expected >= 40 CSS files, got ${index.stats.cssFiles}`);
assert.strictEqual(index.stats.htmlFiles, 6, `Expected 6 pages, got ${index.stats.htmlFiles}`);
assert.ok(index.stats.testFiles >= 15, `Expected >= 15 Node tests, got ${index.stats.testFiles}`);
assert.ok(index.stats.webTests >= 40, `Expected >= 40 web test files, got ${index.stats.webTests}`);
assert.ok(index.stats.docFiles >= 6, `Expected >= 6 markdown docs, got ${index.stats.docFiles}`);

// 2. Summary output stays compact and includes key sections
const summary = aiIndex.formatSummary(index);
assert.ok(summary.includes('# Arribo! AI Codebase Index'));
assert.ok(summary.includes('app/server.go'));
assert.ok(summary.includes('- **pages/home**'));
assert.ok(summary.includes('- **map**'));
assert.ok(summary.includes('web/src/styles/base.css'));
assert.ok(summary.includes('web/plan.html'));
assert.ok(summary.split('\n').length < 220, 'Summary should stay compact for low-context AI reads');

// 3. Search locates routes, Go symbols, JS classes, and docs with file:line
const healthHits = aiIndex.searchIndex(index, '/api/health');
assert.ok(healthHits.some((h) => h.kind === 'route' && h.file === 'app/server.go' && h.line > 0));

const classHits = aiIndex.searchIndex(index, 'LatestRequest');
assert.ok(classHits.some((h) => h.kind === 'web-class' && h.file === 'web/src/shared/api/client.ts' && h.line > 0));

const routeArea = aiIndex.formatArea(index, 'routes');
assert.ok(routeArea.includes('/api/ready'));

// 3b. Strict route parser regressions: SSE, ALL /api/*, /mcp methods, and pprof
const hasRoute = (method, routePath, file, handler) => index.routes.some(
  (r) => r.method === method
    && r.path === routePath
    && r.file === file
    && r.line > 0
    && (handler === undefined || r.handler === handler)
);

assert.ok(
  hasRoute('GET', '/api/fleet/events', 'app/server.go', 's.fleet.handleRequest'),
  'Expected GET /api/fleet/events (s.fleet.handleRequest) in app/server.go'
);
assert.ok(
  hasRoute('ALL', '/api/*', 'app/server.go'),
  'Expected ALL /api/* in app/server.go'
);
assert.ok(
  !index.routes.some((r) => r.path === '/api/*' && r.method !== 'ALL'),
  'Expected /api/* to be recorded as ALL, not GET'
);
for (const mcpMethod of ['POST', 'DELETE', 'OPTIONS']) {
  assert.ok(
    hasRoute(mcpMethod, '/mcp', 'app/mcp.go', 's.handleMCP'),
    `Expected ${mcpMethod} /mcp in app/mcp.go`
  );
}
assert.ok(
  !index.routes.some((r) => r.path === '/mcp' && r.file === 'app/server.go'),
  'Expected /mcp routes to be extracted from app/mcp.go without duplicate app/server.go entries'
);
for (const pprofPath of ['/debug/pprof/', '/debug/pprof/profile', '/debug/pprof/symbol']) {
  assert.ok(
    hasRoute('GET', pprofPath, 'app/debug.go'),
    `Expected ${pprofPath} in app/debug.go`
  );
  assert.ok(routeArea.includes(pprofPath), `Expected --area routes to list ${pprofPath}`);
}
assert.ok(routeArea.includes('GET    /api/fleet/events'), 'Expected --area routes to list GET /api/fleet/events');
assert.ok(routeArea.includes('ALL    /api/*'), 'Expected --area routes to list ALL /api/*');
assert.ok(routeArea.includes('POST   /mcp'), 'Expected --area routes to list POST /mcp');
assert.ok(routeArea.includes('DELETE /mcp'), 'Expected --area routes to list DELETE /mcp');
assert.ok(routeArea.includes('OPTIONS /mcp'), 'Expected --area routes to list OPTIONS /mcp');

// 3c. Split i18n namespace dictionaries and unambiguous --summary labels
const i18nNamespaces = ['common', 'dades', 'main', 'plan', 'static'];
const i18nLangs = ['ca', 'en', 'es'];
const keyCount = (file, label) => {
  const entry = index.web.find((f) => f.file === file);
  assert.ok(entry, `Expected ${file} in the frontend index`);
  const localeSym = entry.symbols.find((s) => s.kind === 'locale');
  assert.ok(localeSym, `Expected locale symbol for ${file}`);
  const match = localeSym.name.match(new RegExp(`^${label} \\((\\d+) keys\\)$`));
  assert.ok(match && Number(match[1]) > 0, `Expected non-zero key count for ${file}, got "${localeSym.name}"`);
  return Number(match[1]);
};
for (const ns of i18nNamespaces) {
  assert.ok(
    summary.includes(`- **i18n/${ns}**`),
    `Expected --summary to display unambiguous i18n/${ns} namespace group`
  );
  const totals = new Set();
  for (const lang of i18nLangs) {
    const relFile = `web/src/shared/i18n/dict/${ns}/${lang}.ts`;
    const total = keyCount(relFile, `${ns}/${lang}`);
    totals.add(total);
    assert.strictEqual(index.web.find((f) => f.file === relFile).group, `i18n/${ns}`);
    // A split dictionary counts the keys of its parts.
    const parts = index.web.filter((f) => f.file.startsWith(relFile.replace(/ts$/, 'part')));
    if (parts.length) {
      const sum = parts.reduce((acc, f) => acc + keyCount(f.file, `${ns}/${lang} part\\d+`), 0);
      assert.strictEqual(total, sum, `Expected ${relFile} to count its parts`);
    }
  }
  assert.strictEqual(totals.size, 1, `Expected the same key count in every language of ${ns}`);
}
for (const summaryLine of summary.split('\n').filter((l) => l.startsWith('- **i18n'))) {
  const fileTokens = [...summaryLine.matchAll(/([a-z0-9_./-]+\.ts)\(\d+L\)/gi)].map((m) => m[1]);
  assert.ok(fileTokens.length >= i18nLangs.length, `Expected the dictionaries in: ${summaryLine}`);
  assert.strictEqual(
    new Set(fileTokens).size,
    fileTokens.length,
    `Duplicate i18n file labels in summary line: ${summaryLine}`
  );
}

// 3d. Exports are indexed by kind, with file and line
const hasSymbol = (query, kind, file) => assert.ok(
  aiIndex.searchIndex(index, query).some((h) => h.kind === kind && h.file === file && h.line > 0),
  `Expected ${kind} ${query} in ${file}`
);
hasSymbol('AppHeader', 'web-component', 'web/src/shared/ui/Header.tsx');
hasSymbol('mountPage', 'web-func', 'web/src/shared/ui/mountPage.tsx');
hasSymbol('LineView', 'web-component', 'web/src/pages/home/line/LineView.tsx');

// 4. Frontend source god-file ceiling check (including split locale namespaces)
const oversizedFrontend = [...index.web, ...index.css].filter((f) => f.lines > 500);
assert.strictEqual(
  oversizedFrontend.length,
  0,
  `Expected 0 frontend TS/CSS files > 500L, got: ${oversizedFrontend.map((f) => `${f.file}(${f.lines}L)`).join(', ')}`
);

// 5. CLI invocation works end-to-end
const cli = cp.spawnSync(process.execPath, [path.join(ROOT, 'scripts/ai_index.js'), '--search', '/api/ready'], {
  encoding: 'utf8'
});
assert.strictEqual(cli.status, 0, cli.stderr);
assert.ok(cli.stdout.includes('app/server.go:'), `Unexpected CLI output: ${cli.stdout}`);

console.log(`PASS ai_index_test.js (${index.stats.goFiles} Go, ${index.stats.webFiles} web, ${index.stats.cssFiles} CSS, ${index.stats.routes} routes)`);
