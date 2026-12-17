// Check current guides; historical architecture is deliberately not a contract.
'use strict';

const fs = require('node:fs');
const path = require('node:path');

const GUIDES = ['README.md', 'AGENTS.md', 'OPERATIONS.md', 'CLAUDE.md', 'UI_GUIDE.md', 'app/README.md'];

const REPO_ROOT_PREFIXES = new Set([
  'app', 'public', 'data', 'src', 'scripts', 'test', 'docs', '.github', '.forgejo', '.githooks'
]);

const RUNTIME_PATH_ALLOWLIST = new Set([
  'data/sagales/static.json',
  'data/reports',
  'data/reports/',
  'data/transit_history.db',
  'app/arribo'
]);

// Intentional retired-Node mapping table in app/README.md (pre-Go port reference).
const GUIDE_HISTORICAL_PATH_ALLOWLIST = {
  'app/README.md': new Set([
    'src/core/WorkerBridge.js',
    'src/worker.js',
    'src/mataroTracker.js',
    'src/historyDb.js'
  ])
};

const BANNED_MONOLITH_NAMES = [
  ...['app', 'map', 'networkMap', 'observatori', 'plan', 'operators', 'i18n', 'utils'].map(n => `${n}.js`),
  ...['style'].map(n => `${n}.css`)
];

const VALID_MODULAR_SUFFIXES = [
  'screens/observatori/operators.js',
  'observatori/operators.js',
  'i18n/i18n.js',
  'shared/utils.js'
];

const MONOLITH_SCAN_EXTS = new Set(['.js', '.cjs', '.html', '.css', '.md']);

function discoverNodeTestSuiteCount(root) {
  const testDir = path.join(root, 'test');
  if (!fs.existsSync(testDir)) return null;
  const files = fs.readdirSync(testDir).filter(file => file.endsWith('.js') && file !== 'run.js');
  const excluded = new Set(['syntax_check.js']);
  return files.filter(file => !excluded.has(file)).length;
}

function checkCodeFences(file, lines, fail) {
  let open = null;
  for (let i = 0; i < lines.length; i++) {
    const match = lines[i].match(/^\s*(`{3,}|~{3,})(.*)$/);
    if (!match) continue;
    const fence = match[1];
    const info = match[2].trim();
    const lineNo = i + 1;
    if (!open) {
      open = { char: fence[0], len: fence.length, line: lineNo };
    } else if (fence[0] === open.char && fence.length >= open.len && info === '') {
      open = null;
    } else if (fence[0] === open.char && info !== '') {
      fail(file, `Unmatched code fence at line ${lineNo} (fence opened at line ${open.line} was never closed)`);
      open = { char: fence[0], len: fence.length, line: lineNo };
    }
  }
  if (open) {
    fail(file, `Unclosed code fence opened at line ${open.line}`);
  }
}

function checkBacktickedPaths(root, file, lines, fail) {
  const historicalAllow = GUIDE_HISTORICAL_PATH_ALLOWLIST[file] || null;
  let inFence = false;
  let fenceChar = '';
  let fenceLen = 0;

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const fenceMatch = line.match(/^\s*(`{3,}|~{3,})(.*)$/);
    if (fenceMatch) {
      const f = fenceMatch[1];
      const info = fenceMatch[2].trim();
      if (!inFence) {
        inFence = true;
        fenceChar = f[0];
        fenceLen = f.length;
      } else if (f[0] === fenceChar && f.length >= fenceLen && info === '') {
        inFence = false;
      }
      continue;
    }
    if (inFence) continue;

    for (const match of line.matchAll(/`([^`]+)`/g)) {
      const raw = match[1].trim();
      if (!raw || raw.startsWith('/') || raw.includes(' ') || raw.includes('*') || raw.includes('{') || raw.includes('<') || raw.includes('...')) {
        continue;
      }
      if (!/^(?:\.?[a-zA-Z0-9_-]+\/)+[a-zA-Z0-9_.-]*$/.test(raw)) continue;
      const firstSeg = raw.split('/')[0];
      if (!REPO_ROOT_PREFIXES.has(firstSeg)) continue;
      if (RUNTIME_PATH_ALLOWLIST.has(raw)) continue;
      if (historicalAllow && historicalAllow.has(raw)) continue;
      if (!fs.existsSync(path.resolve(root, raw))) {
        fail(file, `Missing backticked path at line ${i + 1}: ${raw}`);
      }
    }
  }
}

function checkTestSuiteCounts(file, text, actualSuiteCount, fail) {
  if (actualSuiteCount === null) return;
  const countRe = /\b(\d+)\s+(?:Node|browser\/data)\s+test\s+suites?\b/gi;
  for (const match of text.matchAll(countRe)) {
    const documented = Number(match[1]);
    if (documented !== actualSuiteCount) {
      fail(file, `Stale test suite count: documented ${documented}, actual ${actualSuiteCount} (${match[0]})`);
    }
  }
}

function walkFiles(dir, out = []) {
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkFiles(full, out);
    } else if (entry.isFile() && MONOLITH_SCAN_EXTS.has(path.extname(entry.name))) {
      out.push(full);
    }
  }
  return out;
}

function isValidModularPath(token) {
  const normalized = token.replace(/\\/g, '/');
  for (const suffix of VALID_MODULAR_SUFFIXES) {
    if (normalized === suffix || normalized.endsWith('/' + suffix)) {
      return true;
    }
  }
  return false;
}

function checkBannedMonoliths(root, fail) {
  const targets = [];
  const eslintConfig = path.join(root, 'eslint.config.js');
  if (fs.existsSync(eslintConfig)) targets.push(eslintConfig);
  for (const dir of ['scripts', 'public', 'test']) {
    walkFiles(path.join(root, dir), targets);
  }

  const escaped = BANNED_MONOLITH_NAMES.map(n => n.replace('.', '\\.'));
  const monolithRe = new RegExp(`([\\w./-]*\\b(?:${escaped.join('|')}))\\b`, 'g');

  for (const absPath of targets) {
    const relPath = path.relative(root, absPath).split(path.sep).join('/');
    if (relPath.startsWith('docs/history/')) continue;
    const lines = fs.readFileSync(absPath, 'utf8').split(/\r?\n/);
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      for (const match of line.matchAll(monolithRe)) {
        const token = match[1];
        // Ignore hyphenated modular filenames like network-map.js or foo-app.js.
        const baseName = token.split('/').pop();
        if (!BANNED_MONOLITH_NAMES.includes(baseName)) continue;
        if (isValidModularPath(token)) continue;
        fail(relPath, `Banned monolith filename at line ${i + 1}: ${token}`);
      }
    }
  }
}

function checkDocs(root = path.join(__dirname, '..')) {
  const pkgPath = path.join(root, 'package.json');
  const scripts = fs.existsSync(pkgPath)
    ? (JSON.parse(fs.readFileSync(pkgPath, 'utf8')).scripts || {})
    : {};
  const actualSuiteCount = discoverNodeTestSuiteCount(root);
  const errors = [];

  function fail(file, message) {
    errors.push(`${file}: ${message}`);
  }

  for (const file of GUIDES) {
    const abs = path.join(root, file);
    if (!fs.existsSync(abs)) {
      fail(file, 'Missing guide file');
      continue;
    }
    const text = fs.readFileSync(abs, 'utf8');
    const lines = text.split(/\r?\n/);

    for (const match of text.matchAll(/\[[^\]]*\]\(([^\s)]+)\)/g)) {
      const target = match[1].split('#')[0];
      if (!target || /^[a-z]+:/i.test(target)) continue;
      if (!fs.existsSync(path.resolve(root, path.dirname(file), target))) {
        fail(file, `Missing link: ${target}`);
      }
    }
    for (const match of text.matchAll(/\bnpm run ([\w:-]+)/g)) {
      if (!Object.hasOwn(scripts, match[1])) fail(file, `Unknown npm script: ${match[1]}`);
    }
    for (const match of text.matchAll(/\bnode (scripts\/[\w.-]+\.js)/g)) {
      if (!fs.existsSync(path.join(root, match[1]))) fail(file, `Missing script: ${match[1]}`);
    }

    checkCodeFences(file, lines, fail);
    checkBacktickedPaths(root, file, lines, fail);
    for (const match of text.matchAll(/`(public\/(?:js|css)\/[^`\s)]+)`/g)) {
      const raw = match[1].replace(/(?::L?\d.*|#.*)$/, '');
      if (/[*?]/.test(raw)) continue;
      const brace = /^([^{]*)\{([^{}]+)\}(.*)$/.exec(raw);
      if (!brace) continue;
      const candidates = brace[2].split(',').map(part => `${brace[1]}${part}${brace[3]}`);
      for (const relPath of candidates) {
        if (/[{}]/.test(relPath)) continue;
        if (!fs.existsSync(path.join(root, relPath))) fail(file, `Missing frontend path: ${relPath}`);
      }
    }
    checkTestSuiteCounts(file, text, actualSuiteCount, fail);
  }

  checkBannedMonoliths(root, fail);

  return { errors, failures: errors.length };
}

if (require.main === module) {
  const { errors, failures } = checkDocs();
  for (const err of errors) {
    console.error(err);
  }
  console.log(`Documentation check: ${failures} errors`);
  process.exitCode = failures ? 1 : 0;
}

module.exports = {
  GUIDES,
  DOCS_FILES: GUIDES,
  RUNTIME_PATH_ALLOWLIST,
  BANNED_MONOLITH_NAMES,
  checkDocs
};
