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

// 4. Frontend JS/CSS god-file ceiling check (excluding locale dicts)
const nonLocaleFrontend = [
  ...index.js.filter((f) => !/^public\/js\/i18n\/(ca|es|en)\.js$/.test(f.file)),
  ...index.css
];
const oversizedFrontend = nonLocaleFrontend.filter((f) => f.lines > 950);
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
