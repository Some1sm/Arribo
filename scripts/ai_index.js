'use strict';

/**
 * Low-context AI codebase index for Arribo!.
 *
 * Scans the repository using only Node built-ins and extracts a compact map of
 * Go backend files/routes/symbols, modular frontend JS/CSS/HTML assets, scripts,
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
  return { text, lines: text.split(/\r?\n/) };
}

function walkFiles(dirAbs, predicate, out = []) {
  if (!fs.existsSync(dirAbs)) return out;
  const entries = fs.readdirSync(dirAbs, { withFileTypes: true })
    .sort((a, b) => a.name.localeCompare(b.name));
  for (const entry of entries) {
    if (entry.name === 'node_modules' || entry.name === '.git' || entry.name === '.direnv' || entry.name === '.agents') {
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

const JS_CONTROL_KEYWORDS = new Set([
  'if', 'for', 'while', 'switch', 'catch', 'function', 'else', 'try', 'finally', 'do', 'return'
]);

function extractJsSymbols(lines, relPath) {
  const symbols = [];
  const localeMatch = relPath.match(/^public\/js\/i18n\/(?:([^/]+)\/)?(ca|es|en)\.js$/);
  if (localeMatch) {
    const namespace = localeMatch[1];
    const lang = localeMatch[2];
    let keyCount = 0;
    for (let i = 0; i < lines.length; i++) {
      if (/^\s*['"][a-zA-Z0-9_.-]+['"]\s*:/.test(lines[i])) keyCount++;
    }
    const label = namespace ? `${namespace}/${lang}` : lang;
    symbols.push({ kind: 'locale', name: `${label} (${keyCount} keys)`, line: 1 });
    return symbols;
  }

  let inProtoMixin = false;
  let mixinIndent = '';
  let mixinMethodIndent = null;

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];

    if (inProtoMixin && line.startsWith(`${mixinIndent}})`)) {
      inProtoMixin = false;
      mixinIndent = '';
      mixinMethodIndent = null;
      continue;
    }

    const classMatch = line.match(/^\s*class\s+([A-Za-z_$][\w$]*)/);
    if (classMatch) {
      symbols.push({ kind: 'class', name: classMatch[1], line: i + 1 });
      continue;
    }
    const fnMatch = line.match(/^\s*(?:async\s+)?function\s+([A-Za-z_$][\w$]*)\s*\(/);
    if (fnMatch) {
      symbols.push({ kind: 'func', name: fnMatch[1], line: i + 1 });
      continue;
    }
    const protoAssign = line.match(/^(\s*)Object\.assign\(\s*([A-Za-z_$][\w$.]*\.prototype)\b/);
    if (protoAssign) {
      symbols.push({ kind: 'mixin', name: protoAssign[2], line: i + 1 });
      if (/,\s*\{\s*$/.test(line)) {
        inProtoMixin = true;
        mixinIndent = protoAssign[1];
        mixinMethodIndent = null;
      }
      continue;
    }
    const protoProp = line.match(/^\s*([A-Za-z_$][\w$.]*\.prototype\.[A-Za-z_$][\w$]*)\s*=/);
    if (protoProp) {
      symbols.push({ kind: 'method', name: protoProp[1], line: i + 1 });
      continue;
    }
    const methodMatch = line.match(/^( +)(?:async\s+|static\s+|get\s+|set\s+)?([A-Za-z_$][\w$]*)\s*\([^\n]*?\)\s*\{/);
    if (methodMatch && !JS_CONTROL_KEYWORDS.has(methodMatch[2])) {
      const indent = methodMatch[1];
      if (inProtoMixin) {
        const expected = mixinMethodIndent
          ? indent === mixinMethodIndent
          : (indent === mixinIndent || indent === `${mixinIndent}  `);
        if (expected) {
          if (!mixinMethodIndent) mixinMethodIndent = indent;
          symbols.push({ kind: 'method', name: methodMatch[2], line: i + 1 });
        }
      } else if (indent === '  ') {
        symbols.push({ kind: 'method', name: methodMatch[2], line: i + 1 });
      }
    }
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
    for (const m of line.matchAll(/(?:href|src)="(\/(?:css|js)\/[^"]+)"/g)) {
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

function classifyJsGroup(relPath) {
  const parts = relPath.split('/');
  // public/js/<area>/<sub?>/...
  if (parts.length >= 5 && parts[2] === 'i18n') {
    return `i18n/${parts[3]}`;
  }
  if (parts.length >= 4 && parts[2] === 'screens') {
    return `screens/${parts[3]}`;
  }
  if (parts.length >= 4 && parts[2] === 'features') {
    return `features/${parts[3]}`;
  }
  return parts[2] || 'other';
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

  const jsFiles = [];
  for (const abs of walkFiles(path.join(rootDir, 'public', 'js'), (_, name) => name.endsWith('.js'))) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    jsFiles.push({
      file: rel,
      group: classifyJsGroup(rel),
      lines: lines.length,
      symbols: extractJsSymbols(lines, rel)
    });
  }

  const swAbs = path.join(rootDir, 'public', 'sw.js');
  if (fs.existsSync(swAbs)) {
    const { lines } = readLines(swAbs);
    jsFiles.push({
      file: 'public/sw.js',
      group: 'pwa',
      lines: lines.length,
      symbols: extractJsSymbols(lines, 'public/sw.js')
    });
  }

  const cssFiles = [];
  for (const abs of walkFiles(path.join(rootDir, 'public', 'css'), (_, name) => name.endsWith('.css'))) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    const info = extractCssInfo(lines);
    cssFiles.push({
      file: rel,
      entrypoint: path.dirname(rel) === 'public/css',
      lines: lines.length,
      imports: info.imports
    });
  }

  const htmlFiles = [];
  for (const abs of walkFiles(path.join(rootDir, 'public'), (_, name) => name.endsWith('.html'))) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    const info = extractHtmlInfo(lines);
    htmlFiles.push({ file: rel, lines: lines.length, assets: info.assets });
  }

  const scriptFiles = [];
  for (const abs of walkFiles(path.join(rootDir, 'scripts'), (_, name) => name.endsWith('.js') || name.endsWith('.py') || name.endsWith('.sh'))) {
    const rel = toPosix(path.relative(rootDir, abs));
    const { lines } = readLines(abs);
    scriptFiles.push({
      file: rel,
      lines: lines.length,
      symbols: rel.endsWith('.js') ? extractJsSymbols(lines, rel) : []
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
    ...(fs.existsSync(path.join(rootDir, 'app', 'README.md')) ? [path.join(rootDir, 'app', 'README.md')] : [])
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
      jsFiles: jsFiles.length,
      cssFiles: cssFiles.length,
      htmlFiles: htmlFiles.length,
      scriptFiles: scriptFiles.length,
      testFiles: testFiles.length,
      docFiles: docFiles.length
    },
    go: goFiles,
    goTests,
    routes,
    js: jsFiles,
    css: cssFiles,
    html: htmlFiles,
    scripts: scriptFiles,
    tests: testFiles,
    docs: docFiles
  };
}

function formatSummary(index) {
  const out = [];
  const s = index.stats;
  out.push('# Arribo! AI Codebase Index');
  out.push('');
  out.push(`Counts: ${s.goFiles} Go files (+${s.goTests} tests), ${s.routes} routes, ${s.jsFiles} JS modules, ${s.cssFiles} CSS files, ${s.htmlFiles} HTML shells, ${s.scriptFiles} scripts, ${s.testFiles} Node tests, ${s.docFiles} docs.`);
  out.push('');

  out.push('## Go Backend (`app/`)');
  for (const f of index.go) {
    const topTypes = f.symbols.filter((sym) => sym.kind === 'type').slice(0, 4).map((sym) => sym.name);
    const topFuncs = f.symbols.filter((sym) => sym.kind === 'func').slice(0, 5).map((sym) => sym.name);
    const hint = [...topTypes, ...topFuncs].slice(0, 6).join(', ');
    out.push(`- ${f.file} (${f.lines}L)${hint ? `: ${hint}` : ''}`);
  }
  out.push('');

  out.push('## Frontend JS (`public/js/`)');
  const groups = new Map();
  for (const f of index.js) {
    if (!groups.has(f.group)) groups.set(f.group, []);
    groups.get(f.group).push(f);
  }
  for (const [group, files] of [...groups.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
    const totalLines = files.reduce((acc, f) => acc + f.lines, 0);
    const groupPrefix = `public/js/${group}/`;
    const names = files.map((f) => {
      const displayName = f.file.startsWith(groupPrefix) ? f.file.slice(groupPrefix.length) : path.basename(f.file);
      return `${displayName}(${f.lines}L)`;
    }).join(', ');
    out.push(`- **${group}** (${files.length} files, ${totalLines}L): ${names}`);
  }
  out.push('');

  out.push('## Frontend CSS Entrypoints (`public/css/`)');
  for (const f of index.css.filter((c) => c.entrypoint)) {
    out.push(`- ${f.file} (${f.imports.length} @imports)`);
  }
  out.push('');

  out.push('## HTML Shells (`public/*.html`)');
  for (const f of index.html) {
    out.push(`- ${f.file} (${f.lines}L, ${f.assets.length} local assets)`);
  }
  out.push('');

  out.push('Tip: use `--search <term>`, `--area <go|routes|js|css|html|scripts|tests|docs>`, `--sizes [--max 950]`, or `--json`.');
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
  if (key === 'js') {
    out.push('# Area: Frontend JS (`public/js/`)');
    for (const f of index.js) {
      const syms = f.symbols.slice(0, 12).map((sym) => `${sym.name}:${sym.line}`).join(', ');
      out.push(`- ${f.file} (${f.lines}L)${syms ? ` — ${syms}` : ''}`);
    }
    return out.join('\n');
  }
  if (key === 'css') {
    out.push('# Area: Frontend CSS (`public/css/`)');
    for (const f of index.css) {
      const tag = f.entrypoint ? ` [entrypoint, ${f.imports.length} imports]` : '';
      out.push(`- ${f.file} (${f.lines}L)${tag}`);
    }
    return out.join('\n');
  }
  if (key === 'html') {
    out.push('# Area: HTML Shells (`public/*.html`)');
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
    out.push('# Area: Tests (`test/` & `app/*_test.go`)');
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
  for (const f of index.js) {
    if (f.file.toLowerCase().includes(q)) push('js-file', `${f.file} (${f.lines}L)`, f.file, 1);
    for (const sym of f.symbols) {
      if (sym.name.toLowerCase().includes(q)) push(`js-${sym.kind}`, sym.name, f.file, sym.line);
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

function formatSizes(index, maxLines = 950) {
  const all = [
    ...index.js.map((f) => ({ area: 'js', file: f.file, lines: f.lines })),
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
  const opts = { mode: 'summary', query: '', area: '', limit: 40, max: 950, writePath: '' };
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
      opts.max = Math.max(1, parseInt(argv[++i], 10) || 950);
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
    '  --sizes [--max <N>]       List largest source files and check god-file ceiling (default: 950)',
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
    console.log(`Wrote AI index to ${toPosix(path.relative(ROOT, dest))} (${index.stats.goFiles} Go, ${index.stats.jsFiles} JS, ${index.stats.cssFiles} CSS, ${index.stats.routes} routes).`);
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
