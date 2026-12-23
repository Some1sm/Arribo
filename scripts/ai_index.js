'use strict';

/**
 * Low-context AI codebase index for Arribo!.
 *
 * Scans the repository using only Node built-ins and extracts a compact map of
 * Go backend files/routes/symbols, the frontend's exports, styles and pages, scripts,
 * tests, and documentation so AI agents can locate targets with exact file:line
 * references without reading entire directories into context.
 */

const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');

function toPosix(relPath) {
  return relPath.split(path.sep).join('/');
}

function readLines(absPath) {
  const text = fs.readFileSync(absPath, 'utf8');
  const lines = text.split(/\r?\n/);
  if (lines.length > 1 && lines[lines.length - 1] === '') lines.pop(); // as wc -l counts
  return { text, lines };
}

function walkFiles(dirAbs, predicate, out = []) {
  if (!fs.existsSync(dirAbs)) return out;
  const entries = fs.readdirSync(dirAbs, { withFileTypes: true })
    .sort((a, b) => a.name.localeCompare(b.name));
  for (const entry of entries) {
    if (entry.name === 'node_modules' || entry.name === '.git' || entry.name === '.direnv' || entry.name === '.agents'
      || entry.name === 'dist' || entry.name === 'dist-sw') {
      continue;
    }
    const full = path.join(dirAbs, entry.name);
    if (entry.isDirectory()) {
      walkFiles(full, predicate, out);
    } else if (!predicate || predicate(full, entry.name)) {
      out.push(full);
    }
  }
  return out;
}

function extractGoSymbols(lines) {
  const symbols = [];
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const typeMatch = line.match(/^type\s+([A-Za-z_]\w*)\s+(struct|interface|func|map|\[|[A-Za-z_])/);
    if (typeMatch) {
      symbols.push({ kind: 'type', name: typeMatch[1], line: i + 1 });
      continue;
    }
    const funcMatch = line.match(/^func\s+(?:\([^)]+\)\s+)?([A-Za-z_]\w*)\s*\(/);
    if (funcMatch) {
      symbols.push({ kind: 'func', name: funcMatch[1], line: i + 1 });
    }
  }
  return symbols;
}

function extractGoRoutes(lines, relPath) {
  const routes = [];
  const pathVars = new Map();
  let lastRouteStart = -1;
  let inHandleMCP = false;
  let inMcpMethodSwitch = false;
  let mcpSwitchIndent = '';
  const seenMcpMethods = new Set();

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];

    if (relPath === 'app/mcp.go') {
      if (/^func\s+\([^)]+\)\s+handleMCP\s*\(/.test(line)) {
        inHandleMCP = true;
        inMcpMethodSwitch = false;
        continue;
      }
      if (inHandleMCP) {
        if (/^\}/.test(line)) {
          inHandleMCP = false;
          inMcpMethodSwitch = false;
          continue;
        }
        const eqMethod = line.match(/\bq\.method\s*==\s*"(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)"/);
        if (eqMethod && !seenMcpMethods.has(eqMethod[1])) {
          seenMcpMethods.add(eqMethod[1]);
          routes.push({ method: eqMethod[1], path: '/mcp', handler: 's.handleMCP', file: relPath, line: i + 1 });
          continue;
        }
        const switchMatch = line.match(/^(\s*)switch\s+q\.method\s*\{/);
        if (switchMatch) {
          inMcpMethodSwitch = true;
          mcpSwitchIndent = switchMatch[1];
          continue;
        }
        if (inMcpMethodSwitch) {
          if (line.startsWith(`${mcpSwitchIndent}}`)) {
            inMcpMethodSwitch = false;
            continue;
          }
          const caseMethod = line.match(/^\s*case\s+"(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)"\s*:/);
          if (caseMethod && !seenMcpMethods.has(caseMethod[1])) {
            seenMcpMethods.add(caseMethod[1]);
            routes.push({ method: caseMethod[1], path: '/mcp', handler: 's.handleMCP', file: relPath, line: i + 1 });
            continue;
          }
        }
      }
      continue;
    }

    const handleFuncMatch = line.match(/\bmux\.HandleFunc\s*\(\s*"([^"]+)"\s*,\s*([A-Za-z_][\w.]*)/);
    if (handleFuncMatch) {
      routes.push({ method: 'GET', path: handleFuncMatch[1], handler: handleFuncMatch[2], file: relPath, line: i + 1 });
      continue;
    }

    const varMatch = line.match(/^\s*([A-Za-z_]\w*)\s*:=\s*p\(([^)]+)\)/);
    if (varMatch) {
      const paths = [...varMatch[2].matchAll(/"([^"]+)"/g)].map((m) => m[1]);
      if (paths.length) pathVars.set(varMatch[1], paths);
      continue;
    }

    const directRoute = line.match(/\bs\.(get|post|put|delete|head|all)\s*\(\s*p\(([^)]+)\)\s*,\s*([A-Za-z_][\w.]*)?/i);
    if (directRoute) {
      const method = directRoute[1].toUpperCase();
      const handler = directRoute[3] && directRoute[3] !== 'func' ? directRoute[3] : '';
      lastRouteStart = routes.length;
      for (const pm of directRoute[2].matchAll(/"([^"]+)"/g)) {
        routes.push({ method, path: pm[1], handler, file: relPath, line: i + 1 });
      }
      continue;
    }

    const varRoute = line.match(/\bs\.(get|post|put|delete|head|all)\s*\(\s*([A-Za-z_]\w*)\s*,/i);
    if (varRoute && pathVars.has(varRoute[2])) {
      const method = varRoute[1].toUpperCase();
      lastRouteStart = routes.length;
      for (const routePath of pathVars.get(varRoute[2])) {
        routes.push({ method, path: routePath, handler: '', file: relPath, line: i + 1 });
      }
      continue;
    }

    if (/\bs\.routes\[len\(s\.routes\)-1\]\.all\s*=\s*true\b/.test(line)) {
      if (lastRouteStart >= 0 && lastRouteStart < routes.length) {
        for (let j = lastRouteStart; j < routes.length; j++) {
          routes[j].method = 'ALL';
        }
      }
      continue;
    }

    const compileMatches = [...line.matchAll(/compileRoute\s*\(\s*"([^"]+)"\s*\)/g)];
    if (compileMatches.length) {
      const snippet = `${line}\n${lines[i + 1] || ''}`;
      const handlerMatch = snippet.match(/\bhandler:\s*([A-Za-z_][\w.]*)/);
      const handler = handlerMatch ? handlerMatch[1] : 'SSE';
      for (const cm of compileMatches) {
        routes.push({ method: 'GET', path: cm[1], handler, file: relPath, line: i + 1 });
      }
      continue;
    }

    const sseMatch = line.match(/paths:\s*p\(([^)]+)\)/);
    if (sseMatch) {
      for (const pm of sseMatch[1].matchAll(/"([^"]+)"/g)) {
        routes.push({ method: 'GET', path: pm[1], handler: 'SSE', file: relPath, line: i + 1 });
      }
      continue;
    }
  }
  return routes;
}

const LOCALE_FILE = /^web\/src\/shared\/i18n\/dict\/([^/]+)\/(ca|es|en)(?:\.(part\d+))?\.ts$/;

function countKeys(lines) {
  return lines.filter((line) => /^\s*['"][a-zA-Z0-9_.-]+['"]\s*:/.test(line)).length;
}

const EXPORTED = /^export\s+(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(?:async\s+)?(function\*?|class|const|let|type|interface|enum)\s+([A-Za-z_$][\w$]*)/;

/** Exports of a TypeScript module. A capitalised function or const in a .tsx file is a component. */
function extractTsSymbols(lines, relPath) {
  const symbols = [];
  for (let i = 0; i < lines.length; i++) {
    const match = lines[i].match(EXPORTED);
    if (!match) continue;
    const [, keyword, name] = match;
    let kind = keyword.startsWith('function') ? 'func' : keyword === 'let' ? 'const' : keyword;
    if (relPath.endsWith('.tsx') && (kind === 'func' || kind === 'const') && /^[A-Z][a-zA-Z0-9]*[a-z]/.test(name)) {
      kind = 'component';
    }
    symbols.push({ kind, name, line: i + 1 });
  }
  return symbols;
}

/** A locale file has one symbol, its key count; `<ns>/<lang>.ts` includes its `.partN` files. */
function localeSymbols(files) {
  const counted = files.map((f) => ({ file: f.file, match: f.file.match(LOCALE_FILE), keys: countKeys(f.lines) }));
  return new Map(counted.map(({ file, match, keys }) => {
    const [, ns, lang, part] = match;
    const total = part ? keys : counted
      .filter((other) => other.match[1] === ns && other.match[2] === lang)
      .reduce((acc, other) => acc + other.keys, 0);
    const label = `${ns}/${lang}${part ? ` ${part}` : ''}`;
    return [file, [{ kind: 'locale', name: `${label} (${total} keys)`, line: 1 }]];
  }));
}

/** Functions and classes of a maintenance script. */
function extractJsSymbols(lines) {
  const symbols = [];
  for (let i = 0; i < lines.length; i++) {
    const match = lines[i].match(/^\s*(?:export\s+)?(?:(class)|(?:async\s+)?function)\s+([A-Za-z_$][\w$]*)/);
    if (match) symbols.push({ kind: match[1] ? 'class' : 'func', name: match[2], line: i + 1 });
  }
  return symbols;
}

function extractCssInfo(lines) {
  const imports = [];
  for (let i = 0; i < lines.length; i++) {
    const m = lines[i].match(/^\s*@import\s+(?:url\()?["']([^"']+)["']\)?\s*;/);
    if (m) imports.push({ target: m[1], line: i + 1 });
  }
  return { imports };
}

function extractHtmlInfo(lines) {
  const assets = [];
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    for (const m of line.matchAll(/(?:href|src)="(\/(?:src|icons)\/[^"]+|\/manifest\.webmanifest)"/g)) {
      assets.push({ path: m[1], line: i + 1 });
    }
  }
  return { assets };
}

function extractDocHeading(lines) {
  for (let i = 0; i < Math.min(lines.length, 25); i++) {
    const m = lines[i].match(/^#\s+(.+)$/);
    if (m) return { title: m[1].trim(), line: i + 1 };
  }
  return { title: '', line: 1 };
}

function classifyWebGroup(relPath) {
  const locale = relPath.match(LOCALE_FILE);
  if (locale) return `i18n/${locale[1]}`;
  const parts = relPath.split('/').slice(2); // after web/src/
  if (parts[0] === 'pages' && parts.length > 2) return `pages/${parts[1]}`;
  return parts.length > 1 ? parts[0] : 'other';
}

function buildIndex(rootDir = ROOT) {
  const goFiles = [];
  const goTests = [];
  const routes = [];

  for (const abs of walkFiles(path.join(rootDir, 'app'), (_, name) => name.endsWith('.go'))) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    if (rel.endsWith('_test.go')) {
      goTests.push({ file: rel, lines: lines.length });
      continue;
    }
    const symbols = extractGoSymbols(lines);
    goFiles.push({ file: rel, lines: lines.length, symbols });
    if (rel === 'app/server.go' || rel === 'app/mcp.go' || rel === 'app/debug.go') {
      routes.push(...extractGoRoutes(lines, rel));
    }
  }

  const sources = walkFiles(path.join(rootDir, 'web', 'src'), (_, name) => /\.tsx?$/.test(name))
    .map((abs) => ({ file: toPosix(path.relative(rootDir, abs)), lines: readLines(abs).lines }));
  const locales = localeSymbols(sources.filter((f) => LOCALE_FILE.test(f.file)));
  const webFiles = sources.map(({ file, lines }) => ({
    file,
    group: classifyWebGroup(file),
    lines: lines.length,
    symbols: locales.get(file) || extractTsSymbols(lines, file)
  }));

  const stylesRoot = 'web/src/styles';
  const cssFiles = [];
  for (const abs of walkFiles(path.join(rootDir, stylesRoot), (_, name) => name.endsWith('.css'))) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    const info = extractCssInfo(lines);
    cssFiles.push({
      file: rel,
      entrypoint: path.posix.dirname(rel) === stylesRoot,
      lines: lines.length,
      imports: info.imports
    });
  }

  const htmlFiles = [];
  const webDir = path.join(rootDir, 'web');
  const pageNames = fs.existsSync(webDir) ? fs.readdirSync(webDir).filter((f) => f.endsWith('.html')).sort() : [];
  for (const name of pageNames) {
    const { lines } = readLines(path.join(webDir, name));
    htmlFiles.push({ file: `web/${name}`, lines: lines.length, assets: extractHtmlInfo(lines).assets });
  }

  const webTests = [];
  for (const abs of walkFiles(path.join(webDir, 'test'), (_, name) => /\.tsx?$/.test(name))) {
    const { lines } = readLines(abs);
    webTests.push({ file: toPosix(path.relative(rootDir, abs)), lines: lines.length });
  }

  const scriptFiles = [];
  const isScript = (_, name) => /\.(?:js|mjs|py|sh)$/.test(name);
  const scriptPaths = ['scripts', 'web/scripts'].flatMap((dir) => walkFiles(path.join(rootDir, dir), isScript));
  for (const abs of scriptPaths) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    scriptFiles.push({
      file: rel,
      lines: lines.length,
      symbols: /\.m?js$/.test(rel) ? extractJsSymbols(lines) : []
    });
  }

  const testFiles = [];
  for (const abs of walkFiles(path.join(rootDir, 'test'), (_, name) => name.endsWith('.js') || name.endsWith('.cjs'))) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    testFiles.push({ file: rel, lines: lines.length });
  }

  const docFiles = [];
  const rootDocs = fs.readdirSync(rootDir, { withFileTypes: true })
    .filter((d) => d.isFile() && d.name.endsWith('.md'))
    .map((d) => path.join(rootDir, d.name));
  const nestedDocs = [
    ...walkFiles(path.join(rootDir, 'docs'), (_, name) => name.endsWith('.md')),
    ...['app', 'web'].map((dir) => path.join(rootDir, dir, 'README.md')).filter((file) => fs.existsSync(file))
  ];
  for (const abs of [...rootDocs, ...nestedDocs].sort()) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    const heading = extractDocHeading(lines);
    docFiles.push({ file: rel, lines: lines.length, title: heading.title, line: heading.line });
  }

  return {
    generatedAt: new Date().toISOString(),
    stats: {
      goFiles: goFiles.length,
      goTests: goTests.length,
      routes: routes.length,
      webFiles: webFiles.length,
      webTests: webTests.length,
      cssFiles: cssFiles.length,
      htmlFiles: htmlFiles.length,
      scriptFiles: scriptFiles.length,
      testFiles: testFiles.length,
      docFiles: docFiles.length
    },
    go: goFiles,
    goTests,
    routes,
    web: webFiles,
    webTests,
    css: cssFiles,
    html: htmlFiles,
    scripts: scriptFiles,
    tests: testFiles,
    docs: docFiles
  };
}

const SMALL_GO_FILE = 100;

function formatSummary(index) {
  const out = [];
  const s = index.stats;
  out.push('# Arribo! AI Codebase Index');
  out.push('');
  out.push(`Counts: ${s.goFiles} Go files (+${s.goTests} tests), ${s.routes} routes, ${s.webFiles} frontend modules, ${s.cssFiles} CSS files, ${s.htmlFiles} HTML shells, ${s.scriptFiles} scripts, ${s.testFiles} Node tests, ${s.webTests} web test files, ${s.docFiles} docs.`);
  out.push('');

  out.push('## Go Backend (`app/`)');
  const small = index.go.filter((f) => f.lines < SMALL_GO_FILE); // together, to stay short
  for (const f of index.go) {
    if (small.includes(f)) continue;
    const topTypes = f.symbols.filter((sym) => sym.kind === 'type').slice(0, 4).map((sym) => sym.name);
    const topFuncs = f.symbols.filter((sym) => sym.kind === 'func').slice(0, 5).map((sym) => sym.name);
    const hint = [...topTypes, ...topFuncs].slice(0, 6).join(', ');
    out.push(`- ${f.file} (${f.lines}L)${hint ? `: ${hint}` : ''}`);
  }
  if (small.length) out.push(`- under ${SMALL_GO_FILE} lines (${small.length} files): ${small.map((f) => `${f.file}(${f.lines}L)`).join(', ')}`);
  out.push('');

  out.push('## Frontend (`web/src/`)');
  const groups = new Map();
  for (const f of index.web) {
    if (!groups.has(f.group)) groups.set(f.group, []);
    groups.get(f.group).push(f);
  }
  for (const [group, files] of [...groups.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
    const totalLines = files.reduce((acc, f) => acc + f.lines, 0);
    let prefix = `web/src/${group}/`;
    if (group.startsWith('i18n/')) prefix = `web/src/shared/i18n/dict/${group.slice(5)}/`;
    else if (group === 'other') prefix = 'web/src/';
    const names = files.map((f) => `${f.file.slice(prefix.length)}(${f.lines}L)`).join(', ');
    out.push(`- **${group}** (${files.length} files, ${totalLines}L): ${names}`);
  }
  out.push('');

  out.push('## CSS Entrypoints (`web/src/styles/`)');
  for (const f of index.css.filter((c) => c.entrypoint)) {
    out.push(`- ${f.file} (${f.imports.length} @imports)`);
  }
  out.push('');

  out.push('## Pages (`web/*.html`)');
  for (const f of index.html) {
    out.push(`- ${f.file} (${f.lines}L, ${f.assets.length} local assets)`);
  }
  out.push('');

  out.push('Tip: use `--search <term>`, `--area <go|routes|js|css|html|scripts|tests|docs>`, `--sizes [--max 500]`, or `--json`.');
  return out.join('\n');
}

function formatArea(index, area) {
  const key = String(area || '').toLowerCase();
  const out = [];
  if (key === 'go') {
    out.push('# Area: Go Backend (`app/`)');
    for (const f of index.go) {
      out.push(`\n## ${f.file} (${f.lines}L)`);
      for (const sym of f.symbols.slice(0, 25)) {
        out.push(`- ${sym.kind} ${sym.name} (${f.file}:${sym.line})`);
      }
      if (f.symbols.length > 25) out.push(`- ... +${f.symbols.length - 25} more`);
    }
    return out.join('\n');
  }
  if (key === 'routes') {
    out.push('# Area: HTTP Routes');
    for (const r of index.routes) {
      out.push(`- ${r.method.padEnd(6)} ${r.path} (${r.file}:${r.line})`);
    }
    return out.join('\n');
  }
  if (key === 'js' || key === 'web') {
    out.push('# Area: Frontend (`web/src/`)');
    for (const f of index.web) {
      const syms = f.symbols.slice(0, 12).map((sym) => `${sym.name}:${sym.line}`).join(', ');
      out.push(`- ${f.file} (${f.lines}L)${syms ? ` — ${syms}` : ''}`);
    }
    return out.join('\n');
  }
  if (key === 'css') {
    out.push('# Area: Styles (`web/src/styles/`)');
    for (const f of index.css) {
      const tag = f.entrypoint ? ` [entrypoint, ${f.imports.length} imports]` : '';
      out.push(`- ${f.file} (${f.lines}L)${tag}`);
    }
    return out.join('\n');
  }
  if (key === 'html') {
    out.push('# Area: Pages (`web/*.html`)');
    for (const f of index.html) {
      out.push(`\n## ${f.file} (${f.lines}L)`);
      for (const a of f.assets) out.push(`- ${a.path} (${f.file}:${a.line})`);
    }
    return out.join('\n');
  }
  if (key === 'scripts') {
    out.push('# Area: Maintenance Scripts (`scripts/`)');
    for (const f of index.scripts) {
      const syms = f.symbols.slice(0, 8).map((sym) => sym.name).join(', ');
      out.push(`- ${f.file} (${f.lines}L)${syms ? ` — ${syms}` : ''}`);
    }
    return out.join('\n');
  }
  if (key === 'tests') {
    out.push('# Area: Tests (`test/`, `web/test/` & `app/*_test.go`)');
    out.push(`\n## Web tests (${index.webTests.length})`);
    for (const f of index.webTests) out.push(`- ${f.file} (${f.lines}L)`);
    out.push(`\n## Node tests (${index.tests.length})`);
    for (const f of index.tests) out.push(`- ${f.file} (${f.lines}L)`);
    out.push(`\n## Go tests (${index.goTests.length})`);
    for (const f of index.goTests) out.push(`- ${f.file} (${f.lines}L)`);
    return out.join('\n');
  }
  if (key === 'docs') {
    out.push('# Area: Documentation');
    for (const f of index.docs) {
      out.push(`- ${f.file} (${f.lines}L)${f.title ? ` — ${f.title}` : ''}`);
    }
    return out.join('\n');
  }
  throw new Error(`Unknown area "${area}". Expected one of: go, routes, js, css, html, scripts, tests, docs`);
}

function searchIndex(index, query, limit = 40) {
  const q = String(query || '').trim().toLowerCase();
  if (!q) return [];
  const hits = [];
  const push = (kind, label, file, line = 1) => {
    if (hits.length < limit) hits.push({ kind, label, file, line });
  };

  for (const r of index.routes) {
    if (`${r.method} ${r.path}`.toLowerCase().includes(q)) {
      push('route', `${r.method} ${r.path}`, r.file, r.line);
    }
  }
  for (const f of index.go) {
    if (f.file.toLowerCase().includes(q)) push('go-file', `${f.file} (${f.lines}L)`, f.file, 1);
    for (const sym of f.symbols) {
      if (sym.name.toLowerCase().includes(q)) push(`go-${sym.kind}`, sym.name, f.file, sym.line);
    }
  }
  for (const f of index.web) {
    if (f.file.toLowerCase().includes(q)) push('web-file', `${f.file} (${f.lines}L)`, f.file, 1);
    for (const sym of f.symbols) {
      if (sym.name.toLowerCase().includes(q)) push(`web-${sym.kind}`, sym.name, f.file, sym.line);
    }
  }
  for (const f of index.css) {
    if (f.file.toLowerCase().includes(q)) push('css-file', `${f.file} (${f.lines}L)`, f.file, 1);
  }
  for (const f of index.html) {
    if (f.file.toLowerCase().includes(q)) push('html-file', `${f.file} (${f.lines}L)`, f.file, 1);
  }
  for (const f of index.scripts) {
    if (f.file.toLowerCase().includes(q)) push('script', `${f.file} (${f.lines}L)`, f.file, 1);
  }
  for (const f of index.tests) {
    if (f.file.toLowerCase().includes(q)) push('test', `${f.file} (${f.lines}L)`, f.file, 1);
  }
  for (const f of index.webTests) {
    if (f.file.toLowerCase().includes(q)) push('web-test', `${f.file} (${f.lines}L)`, f.file, 1);
  }
  for (const f of index.goTests) {
    if (f.file.toLowerCase().includes(q)) push('go-test', `${f.file} (${f.lines}L)`, f.file, 1);
  }
  for (const f of index.docs) {
    if (f.file.toLowerCase().includes(q) || f.title.toLowerCase().includes(q)) {
      push('doc', f.title ? `${f.file} — ${f.title}` : f.file, f.file, f.line);
    }
  }
  return hits;
}

function formatSizes(index, maxLines = 500) {
  const all = [
    ...index.web.map((f) => ({ area: 'web', file: f.file, lines: f.lines })),
    ...index.css.map((f) => ({ area: 'css', file: f.file, lines: f.lines })),
    ...index.go.map((f) => ({ area: 'go', file: f.file, lines: f.lines }))
  ].sort((a, b) => b.lines - a.lines);

  const over = all.filter((f) => f.lines > maxLines);
  const out = [];
  out.push(`# Largest Source Files (ceiling: ${maxLines}L)`);
  out.push('');
  for (const f of all.slice(0, 20)) {
    const flag = f.lines > maxLines ? ' [OVER]' : '';
    out.push(`- ${String(f.lines).padStart(4)}L  ${f.file}${flag}`);
  }
  out.push('');
  out.push(`Over ${maxLines}L: ${over.length} file(s).`);
  return { text: out.join('\n'), over };
}

function parseArgs(argv) {
  const opts = { mode: 'summary', query: '', area: '', limit: 40, max: 500, writePath: '' };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === '--help' || arg === '-h') opts.mode = 'help';
    else if (arg === '--summary') opts.mode = 'summary';
    else if (arg === '--json') opts.mode = 'json';
    else if (arg === '--sizes') opts.mode = 'sizes';
    else if (arg === '--search' || arg === '-s') {
      opts.mode = 'search';
      opts.query = argv[++i] || '';
    } else if (arg === '--area' || arg === '-a') {
      opts.mode = 'area';
      opts.area = argv[++i] || '';
    } else if (arg === '--limit') {
      opts.limit = Math.max(1, parseInt(argv[++i], 10) || 40);
    } else if (arg === '--max') {
      opts.max = Math.max(1, parseInt(argv[++i], 10) || 500);
    } else if (arg === '--write') {
      opts.mode = 'write';
      const next = argv[i + 1];
      if (next && !next.startsWith('-')) {
        opts.writePath = next;
        i++;
      } else {
        opts.writePath = '.cache/ai-index.json';
      }
    }
  }
  return opts;
}

function printHelp() {
  return [
    'Usage: node scripts/ai_index.js [options]',
    '',
    'Options:',
    '  --summary                 Compact markdown overview of the codebase (default)',
    '  --area <name>             Inspect one area: go, routes, js, css, html, scripts, tests, docs',
    '  --search, -s <query>      Search symbols, routes, files, and docs (exact file:line)',
    '  --limit <N>               Max search results (default: 40)',
    '  --sizes [--max <N>]       List largest source files and check god-file ceiling (default: 500)',
    '  --json                    Emit full machine-readable JSON index to stdout',
    '  --write [path]            Write JSON index to disk (default: .cache/ai-index.json)',
    '  --help, -h                Show this help'
  ].join('\n');
}

function main(argv = process.argv.slice(2)) {
  const opts = parseArgs(argv);
  if (opts.mode === 'help') {
    console.log(printHelp());
    return 0;
  }
  const index = buildIndex(ROOT);
  if (opts.mode === 'json') {
    console.log(JSON.stringify(index, null, 2));
    return 0;
  }
  if (opts.mode === 'write') {
    const dest = path.resolve(ROOT, opts.writePath);
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.writeFileSync(dest, JSON.stringify(index, null, 2) + '\n', 'utf8');
    console.log(`Wrote AI index to ${toPosix(path.relative(ROOT, dest))} (${index.stats.goFiles} Go, ${index.stats.webFiles} web, ${index.stats.cssFiles} CSS, ${index.stats.routes} routes).`);
    return 0;
  }
  if (opts.mode === 'area') {
    console.log(formatArea(index, opts.area));
    return 0;
  }
  if (opts.mode === 'sizes') {
    console.log(formatSizes(index, opts.max).text);
    return 0;
  }
  if (opts.mode === 'search') {
    const hits = searchIndex(index, opts.query, opts.limit);
    if (!hits.length) {
      console.log(`No matches for "${opts.query}".`);
      return 0;
    }
    for (const h of hits) {
      console.log(`[${h.kind}] ${h.label} — ${h.file}:${h.line}`);
    }
    return 0;
  }
  console.log(formatSummary(index));
  return 0;
}

if (require.main === module) {
  try {
    process.exitCode = main();
  } catch (err) {
    console.error(err.message || err);
    process.exitCode = 1;
  }
}

module.exports = {
  buildIndex,
  formatSummary,
  formatArea,
  searchIndex,
  formatSizes
};
