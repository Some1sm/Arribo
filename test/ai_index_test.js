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
assert.ok(index.stats.jsFiles >= 50, `Expected >= 50 JS modules, got ${index.stats.jsFiles}`);
assert.ok(index.stats.cssFiles >= 40, `Expected >= 40 CSS files, got ${index.stats.cssFiles}`);
assert.strictEqual(index.stats.htmlFiles, 5, `Expected 5 HTML shells, got ${index.stats.htmlFiles}`);
assert.ok(index.stats.testFiles >= 60, `Expected >= 60 Node tests, got ${index.stats.testFiles}`);
assert.ok(index.stats.docFiles >= 6, `Expected >= 6 markdown docs, got ${index.stats.docFiles}`);

// 2. Summary output stays compact and includes key sections
const summary = aiIndex.formatSummary(index);
assert.ok(summary.includes('# Arribo! AI Codebase Index'));
assert.ok(summary.includes('app/server.go'));
assert.ok(summary.includes('screens/main'));
assert.ok(summary.includes('public/css/base.css'));
assert.ok(summary.split('\n').length < 220, 'Summary should stay compact for low-context AI reads');

// 3. Search locates routes, Go symbols, JS classes, and docs with file:line
const healthHits = aiIndex.searchIndex(index, '/api/health');
assert.ok(healthHits.some((h) => h.kind === 'route' && h.file === 'app/server.go' && h.line > 0));

const plannerHits = aiIndex.searchIndex(index, 'PlannerPageApp');
assert.ok(plannerHits.some((h) => h.file === 'public/js/screens/planner/planner-core.js' && h.line > 0));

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
for (const ns of i18nNamespaces) {
  assert.ok(
    summary.includes(`- **i18n/${ns}**`),
    `Expected --summary to display unambiguous i18n/${ns} namespace group`
  );
  for (const lang of i18nLangs) {
    const relFile = `public/js/i18n/${ns}/${lang}.js`;
    const entry = index.js.find((f) => f.file === relFile);
    assert.ok(entry, `Expected ${relFile} in JS index`);
    assert.strictEqual(entry.group, `i18n/${ns}`, `Expected group i18n/${ns} for ${relFile}`);
    const localeSym = entry.symbols.find((s) => s.kind === 'locale');
    assert.ok(localeSym, `Expected locale symbol for ${relFile}`);
    const countMatch = localeSym.name.match(new RegExp(`^${ns}/${lang} \\((\\d+) keys\\)$`));
    assert.ok(countMatch && Number(countMatch[1]) > 0, `Expected non-zero key count for ${relFile}, got "${localeSym.name}"`);
  }
}
for (const summaryLine of summary.split('\n').filter((l) => l.startsWith('- **i18n'))) {
  const fileTokens = [...summaryLine.matchAll(/([a-z0-9_./-]+\.js)\(\d+L\)/gi)].map((m) => m[1]);
  assert.strictEqual(
    new Set(fileTokens).size,
    fileTokens.length,
    `Duplicate i18n file labels in summary line: ${summaryLine}`
  );
}

// 3d. Prototype mixin method extraction across 4-space and 2-space mixin files
const requiredMixinFiles = [
  'public/js/screens/main/line-desktop.js',
  'public/js/screens/main/line-mobile.js',
  'public/js/screens/observatori/obs-adapters.js',
  'public/js/screens/observatori/obs-boot.js',
  'public/js/screens/observatori/obs-drilldown.js',
  'public/js/screens/observatori/obs-gps-gaps.js',
  'public/js/screens/observatori/obs-gps-gaps-render.js',
  'public/js/screens/observatori/obs-health.js',
  'public/js/screens/observatori/obs-heatmap.js',
  'public/js/screens/observatori/obs-incidents.js',
  'public/js/screens/observatori/obs-incidents-export.js',
  'public/js/screens/observatori/obs-monthly.js',
  'public/js/screens/observatori/obs-report.js',
  'public/js/screens/observatori/obs-report-render.js',
  'public/js/screens/observatori/obs-termometre.js'
];
const forbiddenMethodNames = new Set(['if', 'for', 'while', 'switch', 'catch', 'function', 'else', 'try', 'finally', 'do', 'return']);
for (const mixinFile of requiredMixinFiles) {
  const entry = index.js.find((f) => f.file === mixinFile);
  assert.ok(entry, `Expected mixin file ${mixinFile} in JS index`);
  const methods = entry.symbols.filter((s) => s.kind === 'method');
  assert.ok(methods.length > 0, `Expected extracted prototype methods in ${mixinFile}, got 0`);
  for (const m of methods) {
    assert.ok(!forbiddenMethodNames.has(m.name), `Control-flow keyword "${m.name}" should not be indexed as a method in ${mixinFile}`);
  }
}
for (const entry of index.js.filter((f) => f.symbols.some((s) => s.kind === 'mixin'))) {
  const methods = entry.symbols.filter((s) => s.kind === 'method');
  assert.ok(methods.length > 0, `Expected every prototype mixin file to report methods, got 0 in ${entry.file}`);
}

const incidentTabHits = aiIndex.searchIndex(index, 'openDelayIncidentsTab');
assert.ok(
  incidentTabHits.some((h) => h.kind === 'js-method' && h.file === 'public/js/screens/observatori/obs-incidents.js' && h.line > 0),
  'Expected searchIndex to find openDelayIncidentsTab in public/js/screens/observatori/obs-incidents.js'
);
const desktopLineHits = aiIndex.searchIndex(index, 'isDesktopLineView');
assert.ok(
  desktopLineHits.some((h) => h.kind === 'js-method' && h.file === 'public/js/screens/main/line-desktop.js' && h.line > 0),
  'Expected searchIndex to find isDesktopLineView in public/js/screens/main/line-desktop.js'
);

// 4. Frontend JS/CSS god-file ceiling check (including split locale namespaces)
const frontendFiles = [
  ...index.js,
  ...index.css
];
const oversizedFrontend = frontendFiles.filter((f) => f.lines > 950);
assert.strictEqual(
  oversizedFrontend.length,
  0,
  `Expected 0 frontend JS/CSS files > 950L, got: ${oversizedFrontend.map((f) => `${f.file}(${f.lines}L)`).join(', ')}`
);

// 5. CLI invocation works end-to-end
const cli = cp.spawnSync(process.execPath, [path.join(ROOT, 'scripts/ai_index.js'), '--search', '/api/ready'], {
  encoding: 'utf8'
});
assert.strictEqual(cli.status, 0, cli.stderr);
assert.ok(cli.stdout.includes('app/server.go:'), `Unexpected CLI output: ${cli.stdout}`);

console.log(`PASS ai_index_test.js (${index.stats.goFiles} Go, ${index.stats.jsFiles} JS, ${index.stats.cssFiles} CSS, ${index.stats.routes} routes)`);
