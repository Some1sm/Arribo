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

const MONOLITH_SCAN_EXCLUDED_PREFIXES = [
  'docs/history/',
  'docs/catalonia-review/gemini-raw/'
];

const MONOLITH_SCAN_EXCLUDED_FILES = new Set([
  'docs/research/catalonia-2026/02-rodalies-trains.md'
]);

const RETIRED_MONOLITHIC_I18N_BARE_RE = /^(?:ca|es|en)\.js$/;
const RETIRED_MONOLITHIC_I18N_PATH_RE =
  /^(?:\/?public\/|\/?js\/|\/)?(?:js\/)?i18n\/(?:(?:ca|es|en)\.js|\{[^{}]*\b(?:ca|es|en)\b[^{}]*\}\.js)$/;

const STALE_BUILD_CLAIM_PATTERNS = [
  {
    re: /\brecursive(?:ly)?\s+(?:js\s+|css\s+|js\/css\s+)?minif(?:ier|y|ies|ying)\b/i,
    reason: 'stale recursive minification claim (minify_public.js emits per-page esbuild bundles)'
  },
  {
    re: /\bminif(?:y|ies|ying)\b[^.\n]*\brecursively\b/i,
    reason: 'stale recursive minification claim (minify_public.js emits per-page esbuild bundles)'
  },
  {
    re: /\b(?:html\b[^.\n]{0,30}\bsw\.js|\bsw\.js\b[^.\n]{0,30}\bhtml)\b[^.\n]{0,40}\b(?:served\s+)?unchanged\b/i,
    reason: 'stale unchanged HTML/sw.js claim (minify_public.js rewrites HTML script tags and sw.js)'
  }
];

function escapeRegExp(str) {
  return str.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function hasDocToken(text, token) {
  return new RegExp(`(?:^|[^\\w.-])${escapeRegExp(token)}(?=$|[^\\w.-]|\\.(?!\\w))`).test(text);
}

function isRetiredMonolithicI18nPath(token) {
  const normalized = token.replace(/\\/g, '/').replace(/(?::L?\d.*|#.*|\?.*)$/, '');
  return (
    RETIRED_MONOLITHIC_I18N_BARE_RE.test(normalized) ||
    RETIRED_MONOLITHIC_I18N_PATH_RE.test(normalized)
  );
}

function discoverCssEntrypoints(root) {
  const cssDir = path.join(root, 'public', 'css');
  if (!fs.existsSync(cssDir)) return [];
  return fs.readdirSync(cssDir, { withFileTypes: true })
    .filter(entry => entry.isFile() && entry.name.endsWith('.css'))
    .map(entry => entry.name)
    .sort();
}

function discoverCssCoreFiles(root) {
  const coreDir = path.join(root, 'public', 'css', 'core');
  if (!fs.existsSync(coreDir)) return [];
  return fs.readdirSync(coreDir, { withFileTypes: true })
    .filter(entry => entry.isFile() && entry.name.endsWith('.css'))
    .map(entry => entry.name)
    .sort();
}

function discoverI18nNamespaces(root) {
  const i18nDir = path.join(root, 'public', 'js', 'i18n');
  if (!fs.existsSync(i18nDir)) return [];
  return fs.readdirSync(i18nDir, { withFileTypes: true })
    .filter(entry => entry.isDirectory())
    .map(entry => entry.name)
    .sort();
}

function extractI18nDocSection(text) {
  const lines = text.split(/\r?\n/);
  const blocks = [];
  for (let i = 0; i < lines.length; i++) {
    if (!lines[i].includes('public/js/i18n/')) continue;
    let start = i;
    while (start > 0 && lines[start - 1].trim() !== '' && !/^\s*#{1,6}\s/.test(lines[start - 1])) {
      if (/^\s*-\s/.test(lines[start])) break;
      start--;
    }
    let end = i;
    while (
      end + 1 < lines.length &&
      lines[end + 1].trim() !== '' &&
      !/^\s*(?:#{1,6}\s|-\s)/.test(lines[end + 1])
    ) {
      end++;
    }
    blocks.push(lines.slice(start, end + 1).join('\n'));
    i = end;
  }
  return blocks.join('\n');
}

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
      if (!raw) continue;
      if (isRetiredMonolithicI18nPath(raw)) {
        fail(file, `Retired monolithic i18n path at line ${i + 1}: ${raw}`);
        continue;
      }
      if (raw.startsWith('/') || raw.includes(' ') || raw.includes('*') || raw.includes('{') || raw.includes('<') || raw.includes('...')) {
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

function checkStaleBuildClaims(file, lines, fail) {
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    for (const { re, reason } of STALE_BUILD_CLAIM_PATTERNS) {
      if (re.test(line)) {
        fail(file, `Stale build claim at line ${i + 1}: ${reason}`);
        break;
      }
    }
  }
}

function parseCssBlock(css, openerRe) {
  const match = openerRe.exec(css);
  if (!match) return {};
  const start = match.index + match[0].length;
  const end = css.indexOf('}', start);
  if (end < 0) return {};
  const vars = {};
  for (const m of css.slice(start, end).matchAll(/^\s*(--[a-z0-9-]+):\s*([^;]+);/gm)) {
    vars[m[1]] = m[2].trim();
  }
  return vars;
}

function parseCssTokenBlocks(cssText) {
  const css = cssText.replace(/\r\n/g, '\n');
  return {
    dark: parseCssBlock(css, /:root,\s*\[data-theme="dark"\]\s*\{/),
    light: parseCssBlock(css, /\[data-theme="light"\]\s*\{/),
    consts: parseCssBlock(css, /\/\*\s*Constants\s*\*\/\s*:root\s*\{/)
  };
}

function resolveCssValue(tokens, themeName, value, depth = 0) {
  if (typeof value !== 'string') return null;
  const trimmed = value.trim();
  const m = /^var\((--[a-z0-9-]+)\)$/.exec(trimmed);
  if (!m || depth > 8) return trimmed;
  const theme = themeName === 'light' ? tokens.light : tokens.dark;
  const next = theme[m[1]] ?? tokens.consts[m[1]] ?? tokens.dark[m[1]];
  if (next === undefined) return trimmed;
  return resolveCssValue(tokens, themeName, next, depth + 1);
}

function getCssToken(tokens, themeName, name) {
  const theme = themeName === 'light' ? tokens.light : tokens.dark;
  const raw = theme[name] ?? tokens.consts[name];
  if (raw === undefined) return null;
  return {
    raw: raw.trim(),
    resolved: resolveCssValue(tokens, themeName, raw)
  };
}

function normalizeCssValue(value) {
  return String(value).trim().replace(/\s+/g, ' ').toLowerCase();
}

function matchesDocumentedTokenValue(docValue, tokenEntry) {
  if (!tokenEntry) return false;
  const normDoc = normalizeCssValue(docValue);
  if (normDoc === normalizeCssValue(tokenEntry.resolved) || normDoc === normalizeCssValue(tokenEntry.raw)) {
    return true;
  }
  const pctMatch = /^(\d+(?:\.\d+)?)%$/.exec(normDoc);
  if (pctMatch) {
    const rgbaMatch = /^rgba\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*,\s*([\d.]+)\s*\)$/.exec(
      normalizeCssValue(tokenEntry.resolved)
    );
    if (rgbaMatch) {
      return Math.abs(Number(rgbaMatch[1]) * 100 - Number(pctMatch[1])) < 0.05;
    }
  }
  return false;
}

function parseTokenListCell(cell) {
  if (cell.includes('…') || cell.includes('*')) return [];
  const cleaned = cell.replace(/\([^)]*\)/g, '');
  const parts = cleaned
    .split(/[\/,]/)
    .map(part => {
      const m = /`([^`]+)`/.exec(part.trim());
      return m ? m[1].trim() : '';
    })
    .filter(Boolean);
  if (parts.length === 0) return [];

  let prefix = '';
  const result = [];
  for (const token of parts) {
    if (token.startsWith('--')) {
      result.push(token);
      const lastDash = token.lastIndexOf('-');
      if (lastDash > 2) prefix = token.slice(0, lastDash);
    } else if (token.startsWith('-') && prefix) {
      result.push(`${prefix}${token}`);
    } else {
      return [];
    }
  }
  return result;
}

function extractValueEntry(segment) {
  const trimmed = segment.trim();
  const backtick = /^`([^`]+)`/.exec(trimmed);
  if (backtick) return backtick[1].trim();
  const pct = /^(\d+(?:\.\d+)?%)$/.exec(trimmed);
  if (pct) return pct[1];
  return null;
}

function checkUiGuideTokenParity(root, uiText, fail) {
  const tokensPath = path.join(root, 'public', 'css', 'core', 'tokens.css');
  if (!fs.existsSync(tokensPath)) return;

  const tokens = parseCssTokenBlocks(fs.readFileSync(tokensPath, 'utf8'));
  const hasDark = Object.keys(tokens.dark).length > 0;
  const hasLight = Object.keys(tokens.light).length > 0;
  if (!hasDark && !hasLight) return;

  const lines = uiText.split(/\r?\n/);
  let inFence = false;
  let fenceChar = '';
  let fenceLen = 0;
  let tableMode = null;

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
      tableMode = null;
      continue;
    }
    if (inFence) continue;

    if (!line.trim().startsWith('|')) {
      tableMode = null;
      continue;
    }

    const cells = line.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map(c => c.trim());
    if (cells.length < 3) continue;
    if (cells.every(c => /^:?-{3,}:?$/.test(c))) continue;

    if (/^token$/i.test(cells[0])) {
      if (cells.length >= 4 && /dark/i.test(cells[1]) && /light/i.test(cells[2])) {
        tableMode = 'themed';
      } else if (/^value$/i.test(cells[1])) {
        tableMode = 'single';
      } else {
        tableMode = null;
      }
      continue;
    }

    if (!tableMode) continue;

    const tokenNames = parseTokenListCell(cells[0]);
    if (tokenNames.length === 0) continue;

    if (tableMode === 'themed') {
      const darkSegments = cells[1].split('/');
      const lightSegments = cells[2].split('/');
      if (darkSegments.length !== tokenNames.length || lightSegments.length !== tokenNames.length) continue;

      for (let idx = 0; idx < tokenNames.length; idx++) {
        const name = tokenNames[idx];
        const docDark = extractValueEntry(darkSegments[idx]);
        const docLight = extractValueEntry(lightSegments[idx]);

        if (docDark !== null && hasDark) {
          const actualDark = getCssToken(tokens, 'dark', name);
          if (!actualDark) {
            fail('UI_GUIDE.md', `Token parity: ${name} (dark) at line ${i + 1} is not defined in public/css/core/tokens.css`);
          } else if (!matchesDocumentedTokenValue(docDark, actualDark)) {
            fail('UI_GUIDE.md', `Token parity mismatch for ${name} (dark) at line ${i + 1}: documented ${docDark}, tokens.css has ${actualDark.resolved}`);
          }
        }

        if (docLight !== null && hasLight) {
          const actualLight = getCssToken(tokens, 'light', name);
          if (!actualLight) {
            fail('UI_GUIDE.md', `Token parity: ${name} (light) at line ${i + 1} is not defined in public/css/core/tokens.css`);
          } else if (!matchesDocumentedTokenValue(docLight, actualLight)) {
            fail('UI_GUIDE.md', `Token parity mismatch for ${name} (light) at line ${i + 1}: documented ${docLight}, tokens.css has ${actualLight.resolved}`);
          }
        }
      }
    } else if (tableMode === 'single' && tokenNames.length === 1) {
      const name = tokenNames[0];
      const docVal = extractValueEntry(cells[1]);
      if (docVal === null) continue;

      const themesToCheck = [];
      if (hasDark) themesToCheck.push('dark');
      if (hasLight) themesToCheck.push('light');

      for (const themeName of themesToCheck) {
        const actual = getCssToken(tokens, themeName, name);
        if (!actual) {
          fail('UI_GUIDE.md', `Token parity: ${name} (${themeName}) at line ${i + 1} is not defined in public/css/core/tokens.css`);
        } else if (!matchesDocumentedTokenValue(docVal, actual)) {
          fail('UI_GUIDE.md', `Token parity mismatch for ${name} (${themeName}) at line ${i + 1}: documented ${docVal}, tokens.css has ${actual.raw}`);
        }
      }
    }
  }
}

function checkFrontendParity(root, guideTexts, fail) {
  const cssEntrypoints = discoverCssEntrypoints(root);
  if (cssEntrypoints.length > 0) {
    const hasModularEntrypoints =
      cssEntrypoints.length > 1 ||
      cssEntrypoints.some(name =>
        /@import\b/.test(fs.readFileSync(path.join(root, 'public', 'css', name), 'utf8'))
      );
    for (const file of GUIDES) {
      const text = guideTexts.get(file);
      if (text === undefined) continue;
      if (!hasModularEntrypoints && !/\.css\b|public\/css\//.test(text)) continue;
      for (const entry of cssEntrypoints) {
        if (!hasDocToken(text, entry)) {
          fail(file, `Missing CSS entrypoint reference: ${entry}`);
        }
      }
    }
  }

  const cssCoreFiles = discoverCssCoreFiles(root);
  if (cssCoreFiles.length > 0 && guideTexts.has('UI_GUIDE.md')) {
    const uiText = guideTexts.get('UI_GUIDE.md');
    for (const coreFile of cssCoreFiles) {
      if (!hasDocToken(uiText, coreFile)) {
        fail('UI_GUIDE.md', `Missing public/css/core/ file reference: ${coreFile}`);
      }
    }
    checkUiGuideTokenParity(root, uiText, fail);
  }

  const i18nNamespaces = discoverI18nNamespaces(root);
  if (i18nNamespaces.length > 0 && guideTexts.has('AGENTS.md')) {
    const agentsText = guideTexts.get('AGENTS.md');
    const i18nSection = extractI18nDocSection(agentsText);
    if (!i18nSection) {
      fail('AGENTS.md', 'Missing public/js/i18n/ namespace documentation');
    } else {
      for (const ns of i18nNamespaces) {
        if (!hasDocToken(i18nSection, ns)) {
          fail('AGENTS.md', `Missing public/js/i18n/ namespace reference: ${ns}`);
        }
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

function isMonolithScanExcluded(relPath) {
  if (MONOLITH_SCAN_EXCLUDED_FILES.has(relPath)) return true;
  return MONOLITH_SCAN_EXCLUDED_PREFIXES.some(prefix => relPath.startsWith(prefix));
}

function checkBannedMonoliths(root, fail) {
  const targetSet = new Set();
  const eslintConfig = path.join(root, 'eslint.config.js');
  if (fs.existsSync(eslintConfig)) targetSet.add(eslintConfig);
  for (const guide of GUIDES) {
    const absGuide = path.join(root, guide);
    if (fs.existsSync(absGuide)) targetSet.add(absGuide);
  }
  for (const dir of ['scripts', 'public', 'test', 'docs']) {
    for (const f of walkFiles(path.join(root, dir))) {
      targetSet.add(f);
    }
  }

  const escaped = BANNED_MONOLITH_NAMES.map(n => n.replace('.', '\\.'));
  const monolithRe = new RegExp(`([\\w./-]*\\b(?:${escaped.join('|')}))\\b`, 'g');

  for (const absPath of targetSet) {
    const relPath = path.relative(root, absPath).split(path.sep).join('/');
    if (isMonolithScanExcluded(relPath)) continue;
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
  const guideTexts = new Map();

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
    guideTexts.set(file, text);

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
    checkStaleBuildClaims(file, lines, fail);
    for (const match of text.matchAll(/`(public\/(?:js|css)\/[^`\s)]+)`/g)) {
      const raw = match[1].replace(/(?::L?\d.*|#.*)$/, '');
      if (/[*?]/.test(raw) || isRetiredMonolithicI18nPath(raw)) continue;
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

  checkFrontendParity(root, guideTexts, fail);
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
