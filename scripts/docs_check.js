// Check current guides; historical architecture is deliberately not a contract.
'use strict';

const fs = require('node:fs');
const path = require('node:path');

const GUIDES = ['README.md', 'AGENTS.md', 'OPERATIONS.md', 'CLAUDE.md', 'UI_GUIDE.md', 'app/README.md', 'web/README.md'];

const COMPOSE_PARITY_GUIDES = new Set(['README.md', 'OPERATIONS.md', 'CLAUDE.md', 'app/README.md', 'AGENTS.md']);

const MAX_BRACE_CANDIDATES = 128;

const REPO_ROOT_PREFIXES = new Set([
  'app', 'public', 'web', 'data', 'src', 'scripts', 'test', 'docs', '.github', '.forgejo', '.githooks'
]);

const RUNTIME_PATH_ALLOWLIST = new Set([
  'data/sagales/static.json',
  'data/reports',
  'data/reports/',
  'data/transit_history.db',
  'app/arribo',
  // Built or installed, never in a checkout.
  'public/',
  'public/assets/',
  'public/sw.js',
  'web/dist/',
  'web/dist-sw/',
  'web/node_modules/'
]);

const GENERATED_PREFIXES = ['web/node_modules/'];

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

// Names of split modules that share a name with a retired monolith; older plans still cite them.
const VALID_MODULAR_SUFFIXES = [
  'screens/observatori/operators.js',
  'observatori/operators.js',
  'i18n/i18n.js',
  'shared/utils.js'
];

const MONOLITH_SCAN_EXTS = new Set(['.js', '.cjs', '.mjs', '.ts', '.tsx', '.html', '.css', '.md']);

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

const ENV_VAR_ALLOWLIST = new Set(['TZ']);

// The frontend is TypeScript in web/, built into the generated public/ by scripts/build_public.js.
const STALE_BUILD_CLAIM_PATTERNS = [
  {
    re: /\bpublic\/`?\s+(?:is|holds|contains)\s+(?:the\s+)?(?:(?:browser|frontend)\s+)?(?:sources?\b|code\b)/i,
    reason: 'public/ is generated from web/, not source'
  },
  {
    re: /\b(?:frontend|browser code|modular (?:js|css))\b[^.\n]{0,40}\b(?:in|under)\s+`?public\//i,
    reason: 'public/ is generated from web/, not source'
  },
  {
    re: /\bvanilla[- ](?:js\b|javascript\b)/i,
    reason: 'the frontend is TypeScript and Solid in web/'
  },
  {
    re: /\b(?:no\s+build\s+step|without\s+a\s+build\s+step|build[- ]less)\b/i,
    reason: 'the frontend is built by Vite (scripts/build_public.js)'
  },
  {
    re: /\bminify_public\b|\brecursive(?:ly)?\s+(?:js\s+|css\s+|js\/css\s+)?minif(?:ier|y|ies|ying)\b|\bminif(?:y|ies|ying)\b[^.\n]*\brecursively\b/i,
    reason: 'the old minifier is gone (scripts/build_public.js runs the Vite build)'
  },
  {
    re: /\?v=/,
    reason: 'there are no ?v= asset versions; file names are hashed by the build'
  },
  {
    re: /\bunpkg\b/i,
    reason: 'no script comes from unpkg; Leaflet is bundled'
  },
  {
    re: /\b(?:html\b[^.\n]{0,30}\bsw\.js|\bsw\.js\b[^.\n]{0,30}\bhtml)\b[^.\n]{0,40}\b(?:served\s+)?unchanged\b/i,
    reason: 'the build prerenders the HTML and writes sw.js'
  }
];

const STALE_ENV_CLAIM_PATTERNS = [
  {
    re: /\bDATA_DIR\b(?:[^.\n]|\.(?=\/)){0,120}\b(?:history(?:\s+db)?\s+(?:directory|placement)\s+only|not\s+(?:a\s+global\s+cache\s+override|all\s+caches))\b/i,
    reason: 'stale DATA_DIR history-only claim (DATA_DIR controls 8 history and cache paths in app/*.go)'
  },
  {
    re: /\b(?:ARRIBO_MOVENTIS_LINES|_LINES)\b[^|\n]*\|[^|\n]*`?\b1`?\s+in\s+compose\b/i,
    reason: 'stale ARRIBO_MOVENTIS_LINES boolean-default grouping (unset by default; accepts comma-separated line IDs)'
  },
  {
    re: /\bARRIBO_MOVENTIS_LINES\b(?:[^.\n]|\.(?=\/)){0,80}\b(?:default(?:s|ing)?\s+(?:to\s+)?`?1`?|`?1`?\s+in\s+compose)\b/i,
    reason: 'stale ARRIBO_MOVENTIS_LINES boolean-default claim (unset by default; accepts comma-separated line IDs)'
  }
];

const CSS_ROOT = 'web/src/styles';
const I18N_ROOT = 'web/src/shared/i18n/dict';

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
  const cssDir = path.join(root, CSS_ROOT);
  if (!fs.existsSync(cssDir)) return [];
  return fs.readdirSync(cssDir, { withFileTypes: true })
    .filter(entry => entry.isFile() && entry.name.endsWith('.css'))
    .map(entry => entry.name)
    .sort();
}

function discoverCssCoreFiles(root) {
  const coreDir = path.join(root, CSS_ROOT, 'core');
  if (!fs.existsSync(coreDir)) return [];
  return fs.readdirSync(coreDir, { withFileTypes: true })
    .filter(entry => entry.isFile() && entry.name.endsWith('.css'))
    .map(entry => entry.name)
    .sort();
}

function discoverI18nNamespaces(root) {
  const i18nDir = path.join(root, I18N_ROOT);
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
    if (!lines[i].includes('src/shared/i18n/')) continue;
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

function stripFencedCodeBlocks(lines) {
  const out = new Array(lines.length);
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
      out[i] = '';
      continue;
    }
    out[i] = inFence ? '' : line;
  }
  return out;
}

function expandBraces(pattern, maxCandidates = MAX_BRACE_CANDIDATES) {
  const out = [];
  const stack = [pattern];
  let steps = 0;
  const maxSteps = maxCandidates * 8;

  while (stack.length > 0 && out.length < maxCandidates && steps < maxSteps) {
    steps++;
    const cur = stack.pop();
    const match = /\{([^{}]+)\}/.exec(cur);
    if (!match) {
      if (!/[{}]/.test(cur)) out.push(cur);
      continue;
    }
    const prefix = cur.slice(0, match.index);
    const suffix = cur.slice(match.index + match[0].length);
    const parts = match[1].split(',');
    for (let i = parts.length - 1; i >= 0; i--) {
      stack.push(`${prefix}${parts[i]}${suffix}`);
    }
  }
  return out;
}

function slugifyHeading(raw) {
  const cleaned = raw
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/`([^`]*)`/g, '$1')
    .replace(/<[^>]+>/g, '')
    .trim()
    .toLowerCase();
  return cleaned
    .replace(/[^\p{L}\p{M}\p{N} _-]/gu, '')
    .replace(/ /g, '-');
}

function extractMarkdownSlugs(text) {
  const slugs = new Set();
  const counts = new Map();
  const nonFenced = stripFencedCodeBlocks(text.split(/\r?\n/));

  for (const line of nonFenced) {
    const m = /^\s{0,3}#{1,6}\s+(.+?)\s*#*\s*$/.exec(line);
    if (!m) continue;
    const base = slugifyHeading(m[1]);
    if (!base) continue;
    const seen = counts.get(base) || 0;
    const slug = seen === 0 ? base : `${base}-${seen}`;
    counts.set(base, seen + 1);
    slugs.add(slug);
  }
  return slugs;
}

function parseMemoryMb(raw) {
  const m = /^(\d+(?:\.\d+)?)\s*([MG])i?B?$/i.exec(String(raw || '').trim());
  if (!m) return null;
  const value = Number(m[1]);
  if (!Number.isFinite(value)) return null;
  return m[2].toUpperCase() === 'G' ? value * 1024 : value;
}

function parseComposeConfig(root) {
  const composePath = path.join(root, 'compose.yaml');
  if (!fs.existsSync(composePath)) return null;

  const lines = fs.readFileSync(composePath, 'utf8').split(/\r?\n/);
  const envVars = new Set();
  const arriboFlags = new Set();
  let gogc = null;
  let gomemlimit = null;
  let memoryLimitMb = null;

  let inServices = false;
  let currentService = null;
  let serviceIndent = -1;
  let inEnvironment = false;
  let envIndent = -1;
  let inDeploy = false;
  let deployIndent = -1;
  let inLimits = false;
  let limitsIndent = -1;

  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const indent = rawLine.length - rawLine.trimStart().length;

    if (indent === 0) {
      inServices = /^services:\s*$/.test(trimmed);
      currentService = null;
      inEnvironment = false;
      inDeploy = false;
      inLimits = false;
      continue;
    }
    if (!inServices) continue;

    if (serviceIndent === -1 || indent <= serviceIndent) {
      const svcMatch = /^([a-zA-Z0-9_-]+):\s*$/.exec(trimmed);
      if (svcMatch) {
        currentService = svcMatch[1];
        serviceIndent = indent;
        inEnvironment = false;
        inDeploy = false;
        inLimits = false;
        continue;
      }
    }

    if (inEnvironment && indent <= envIndent) inEnvironment = false;
    if (inDeploy && indent <= deployIndent) {
      inDeploy = false;
      inLimits = false;
    }
    if (inLimits && indent <= limitsIndent) inLimits = false;

    if (/^environment:\s*$/.test(trimmed)) {
      inEnvironment = true;
      envIndent = indent;
      continue;
    }
    if (/^deploy:\s*$/.test(trimmed)) {
      inDeploy = true;
      deployIndent = indent;
      continue;
    }
    if (inDeploy && /^limits:\s*$/.test(trimmed)) {
      inLimits = true;
      limitsIndent = indent;
      continue;
    }

    if (inEnvironment) {
      const itemMatch = /^-\s*([A-Z][A-Z0-9_]*)\s*=\s*(.*)$/.exec(trimmed) ||
        /^([A-Z][A-Z0-9_]*)\s*:\s*(.*)$/.exec(trimmed);
      if (itemMatch) {
        const key = itemMatch[1];
        const val = itemMatch[2].replace(/\s+#.*$/, '').trim().replace(/^['"]|['"]$/g, '');
        envVars.add(key);
        for (const interp of val.matchAll(/\$\{([A-Z][A-Z0-9_]*)(?:[:?-][^}]*)?\}/g)) {
          envVars.add(interp[1]);
        }
        if (currentService === 'arribo') {
          if (key === 'GOGC' && /^\d+$/.test(val)) gogc = val;
          if (key === 'GOMEMLIMIT' && val) gomemlimit = val;
          if (key.startsWith('ARRIBO_')) arriboFlags.add(key);
        }
      }
      continue;
    }

    if (currentService === 'arribo' && inLimits) {
      const memMatch = /^memory:\s*([^\s#]+)/.exec(trimmed);
      if (memMatch) {
        const parsed = parseMemoryMb(memMatch[1]);
        if (parsed !== null) memoryLimitMb = parsed;
      }
    }
  }

  return { gogc, gomemlimit, memoryLimitMb, envVars, arriboFlags };
}

function compileRoutePattern(route) {
  const segments = route.split('/').filter(Boolean);
  const regexStr = '^/' + segments.map(seg => (seg.startsWith(':') ? '[^/]+' : escapeRegExp(seg))).join('/') + '$';
  return new RegExp(regexStr);
}

function discoverServerRoutes(root) {
  const serverPath = path.join(root, 'app', 'server.go');
  if (!fs.existsSync(serverPath)) return null;

  const serverText = fs.readFileSync(serverPath, 'utf8');
  const routes = new Set();

  for (const match of serverText.matchAll(/\b(?:p|compileRoute)\(([^)]*)\)/g)) {
    for (const strMatch of match[1].matchAll(/"(\/api\/[^"]*)"/g)) {
      const route = strMatch[1];
      if (route === '/api/*') continue;
      routes.add(route);
    }
  }

  const mcpPath = path.join(root, 'app', 'mcp.go');
  if (fs.existsSync(mcpPath) || /"\/mcp"/.test(serverText)) {
    routes.add('/mcp');
  }

  return [...routes].map(route => ({
    route,
    re: compileRoutePattern(route)
  }));
}

function checkBacktickedPaths(root, file, nonFencedLines, fail) {
  const historicalAllow = GUIDE_HISTORICAL_PATH_ALLOWLIST[file] || null;

  for (let i = 0; i < nonFencedLines.length; i++) {
    const line = nonFencedLines[i];
    if (!line) continue;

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
      const target = raw.replace(/:L?\d+(?:-L?\d+)?$/, '');
      if (!/^(?:\.?[a-zA-Z0-9_-]+\/)+[a-zA-Z0-9_.-]*$/.test(target)) continue;
      const firstSeg = target.split('/')[0];
      // web/README.md names paths relative to web/.
      const fromWeb = file.startsWith('web/') && fs.existsSync(path.resolve(root, 'web', target));
      if (!REPO_ROOT_PREFIXES.has(firstSeg) || fromWeb) continue;
      if (RUNTIME_PATH_ALLOWLIST.has(target)) continue;
      if (GENERATED_PREFIXES.some(prefix => target.startsWith(prefix))) continue;
      if (historicalAllow && historicalAllow.has(target)) continue;
      // Anything else under public/ is build output: naming it as a file to read or edit is stale,
      // whether or not this checkout has been built.
      if (firstSeg === 'public' || !fs.existsSync(path.resolve(root, target))) {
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

function checkStaleEnvClaims(file, lines, fail) {
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const nextLine = i + 1 < lines.length ? lines[i + 1] : '';
    for (const { re, reason } of STALE_ENV_CLAIM_PATTERNS) {
      if (re.test(line)) {
        fail(file, `Stale env claim at line ${i + 1}: ${reason}`);
        break;
      }
      if (nextLine && !re.test(nextLine) && re.test(`${line} ${nextLine}`)) {
        fail(file, `Stale env claim at line ${i + 1}: ${reason}`);
        break;
      }
    }
  }
}

function discoverGoEnvVars(root) {
  const appDir = path.join(root, 'app');
  const found = new Map();
  if (!fs.existsSync(appDir)) return found;
  const files = fs.readdirSync(appDir, { withFileTypes: true })
    .filter(entry => entry.isFile() && entry.name.endsWith('.go') && !entry.name.endsWith('_test.go'))
    .map(entry => entry.name)
    .sort();
  const re = /\b(?:os\.Getenv|os\.LookupEnv|envNumberOr)\(\s*"([A-Z][A-Z0-9_]*)"/g;
  for (const name of files) {
    const text = fs.readFileSync(path.join(appDir, name), 'utf8');
    for (const match of text.matchAll(re)) {
      const key = match[1];
      if (!found.has(key)) found.set(key, []);
      const rel = `app/${name}`;
      if (!found.get(key).includes(rel)) found.get(key).push(rel);
    }
  }
  return found;
}

function parseComposeEnv(root) {
  const composePath = path.join(root, 'compose.yaml');
  if (!fs.existsSync(composePath)) return null;
  const lines = fs.readFileSync(composePath, 'utf8').split(/\r?\n/);
  const arriboVars = new Set();
  const defaults = new Map();
  const hostInterpolatedVars = new Set();

  let inServices = false;
  let currentService = '';
  let inEnv = false;

  for (const line of lines) {
    if (/^services:\s*$/.test(line)) {
      inServices = true;
      continue;
    }
    if (!inServices) continue;
    if (/^[a-zA-Z0-9_-]+:/.test(line)) {
      inServices = false;
      currentService = '';
      inEnv = false;
      continue;
    }
    const svcMatch = line.match(/^  ([a-zA-Z0-9_-]+):\s*$/);
    if (svcMatch) {
      currentService = svcMatch[1];
      inEnv = false;
      continue;
    }
    if (/^    environment:\s*$/.test(line)) {
      inEnv = true;
      continue;
    }
    if (inEnv && /^    [a-zA-Z0-9_-]+:/.test(line)) {
      inEnv = false;
      continue;
    }
    if (!inEnv) continue;

    const itemMatch = line.match(/^\s*-\s*([A-Z][A-Z0-9_]*)=(.*)$/);
    if (!itemMatch) continue;
    const key = itemMatch[1];
    let rawVal = itemMatch[2].trim();
    if (
      (rawVal.startsWith('"') && rawVal.endsWith('"')) ||
      (rawVal.startsWith("'") && rawVal.endsWith("'"))
    ) {
      rawVal = rawVal.slice(1, -1);
    }

    if (currentService === 'arribo') {
      arriboVars.add(key);
    }

    const interpMatch = rawVal.match(/^\$\{([A-Z][A-Z0-9_]*)(?:(:?-)([^}]*)|(:?\?)([^}]*))\}$/);
    if (interpMatch) {
      const hostVar = interpMatch[1];
      const isDefaultForm = interpMatch[2] !== undefined;
      const defaultVal = isDefaultForm ? interpMatch[3] : '';
      const isRequiredForm = interpMatch[4] !== undefined;
      if (isRequiredForm || (isDefaultForm && defaultVal === '')) {
        hostInterpolatedVars.add(hostVar);
      } else if (isDefaultForm && defaultVal !== '' && currentService === 'arribo') {
        defaults.set(hostVar, defaultVal);
      }
    } else if (currentService === 'arribo' && rawVal !== '') {
      defaults.set(key, rawVal);
    }
  }

  return { arriboVars, defaults, hostInterpolatedVars };
}

function parseEnvExample(root) {
  const envPath = path.join(root, '.env.example');
  if (!fs.existsSync(envPath)) return null;
  const lines = fs.readFileSync(envPath, 'utf8').split(/\r?\n/);
  const entries = new Map();
  for (const line of lines) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const eq = trimmed.indexOf('=');
    if (eq <= 0) continue;
    const key = trimmed.slice(0, eq).trim();
    const val = trimmed.slice(eq + 1).trim();
    if (/^[A-Z][A-Z0-9_]*$/.test(key)) {
      entries.set(key, val);
    }
  }
  return entries;
}

function checkEnvParity(root, guideTexts, goVars, fail) {
  if (goVars.size > 0 && guideTexts.size > 0) {
    const allGuidesText = [...guideTexts.values()].join('\n');
    for (const key of [...goVars.keys()].sort()) {
      if (ENV_VAR_ALLOWLIST.has(key)) continue;
      if (!hasDocToken(allGuidesText, key)) {
        const sources = goVars.get(key).join(', ');
        fail(goVars.get(key)[0], `Undocumented Go environment variable: ${key} (used in ${sources}; document in OPERATIONS.md or another guide)`);
      }
    }
  }

  const composeEnv = parseComposeEnv(root);
  if (composeEnv && guideTexts.has('OPERATIONS.md')) {
    const opsText = guideTexts.get('OPERATIONS.md');
    for (const key of composeEnv.arriboVars) {
      if (ENV_VAR_ALLOWLIST.has(key)) continue;
      if (!hasDocToken(opsText, key)) {
        fail('OPERATIONS.md', `Missing compose.yaml arribo environment variable: ${key}`);
      }
    }
  }

  const envExample = parseEnvExample(root);
  if (composeEnv && envExample) {
    for (const hostVar of composeEnv.hostInterpolatedVars) {
      if (ENV_VAR_ALLOWLIST.has(hostVar)) continue;
      if (!envExample.has(hostVar)) {
        fail('.env.example', `Missing host-interpolated compose.yaml variable: ${hostVar}`);
      }
    }
    for (const [key, envVal] of envExample.entries()) {
      if (!composeEnv.defaults.has(key)) continue;
      const composeDefault = composeEnv.defaults.get(key);
      if (composeDefault !== '' && envVal !== '' && envVal !== composeDefault) {
        fail('.env.example', `Default mismatch for ${key}: .env.example has "${envVal}", compose.yaml has "${composeDefault}"`);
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
  const tokensPath = path.join(root, CSS_ROOT, 'core', 'tokens.css');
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
            fail('UI_GUIDE.md', `Token parity: ${name} (dark) at line ${i + 1} is not defined in ${CSS_ROOT}/core/tokens.css`);
          } else if (!matchesDocumentedTokenValue(docDark, actualDark)) {
            fail('UI_GUIDE.md', `Token parity mismatch for ${name} (dark) at line ${i + 1}: documented ${docDark}, tokens.css has ${actualDark.resolved}`);
          }
        }

        if (docLight !== null && hasLight) {
          const actualLight = getCssToken(tokens, 'light', name);
          if (!actualLight) {
            fail('UI_GUIDE.md', `Token parity: ${name} (light) at line ${i + 1} is not defined in ${CSS_ROOT}/core/tokens.css`);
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
          fail('UI_GUIDE.md', `Token parity: ${name} (${themeName}) at line ${i + 1} is not defined in ${CSS_ROOT}/core/tokens.css`);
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
        /@import\b/.test(fs.readFileSync(path.join(root, CSS_ROOT, name), 'utf8'))
      );
    for (const file of GUIDES) {
      const text = guideTexts.get(file);
      if (text === undefined) continue;
      if (!hasModularEntrypoints && !/\.css\b|src\/styles\//.test(text)) continue;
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
        fail('UI_GUIDE.md', `Missing ${CSS_ROOT}/core/ file reference: ${coreFile}`);
      }
    }
    checkUiGuideTokenParity(root, uiText, fail);
  }

  const i18nNamespaces = discoverI18nNamespaces(root);
  if (i18nNamespaces.length > 0) {
    for (const file of GUIDES) {
      const text = guideTexts.get(file);
      if (text === undefined) continue;
      const i18nSection = extractI18nDocSection(text);
      if (!i18nSection) {
        if (file === 'AGENTS.md') {
          fail('AGENTS.md', `Missing ${I18N_ROOT}/ namespace documentation`);
        }
        continue;
      }
      for (const ns of i18nNamespaces) {
        if (!hasDocToken(i18nSection, ns)) {
          fail(file, `Missing ${I18N_ROOT}/ namespace reference: ${ns}`);
        }
      }
    }
  }
}

function checkMarkdownLinksAndAnchors(root, file, nonFencedLines, slugCache, fail) {
  function getSlugs(absPath) {
    if (slugCache.has(absPath)) return slugCache.get(absPath);
    const slugs = extractMarkdownSlugs(fs.readFileSync(absPath, 'utf8'));
    slugCache.set(absPath, slugs);
    return slugs;
  }

  for (let i = 0; i < nonFencedLines.length; i++) {
    const rawLine = nonFencedLines[i];
    if (!rawLine || !rawLine.includes('](')) continue;
    const line = rawLine.replace(/`[^`]*`/g, '');

    for (const match of line.matchAll(/\[[^\]]*\]\(([^\s)]+)\)/g)) {
      const href = match[1];
      if (!href || /^[a-z]+:/i.test(href)) continue;

      const hashIdx = href.indexOf('#');
      const targetPart = hashIdx >= 0 ? href.slice(0, hashIdx) : href;
      const anchor = hashIdx >= 0 ? href.slice(hashIdx + 1) : '';

      let targetAbs;
      if (targetPart) {
        targetAbs = path.resolve(root, path.dirname(file), targetPart);
        if (!fs.existsSync(targetAbs)) {
          fail(file, `Missing link: ${targetPart}`);
          continue;
        }
      } else {
        targetAbs = path.join(root, file);
      }

      if (anchor && /\.md$/i.test(targetAbs) && fs.statSync(targetAbs).isFile()) {
        let decoded = anchor;
        try {
          decoded = decodeURIComponent(anchor);
        } catch {
          decoded = anchor;
        }
        const slugs = getSlugs(targetAbs);
        if (!slugs.has(decoded.toLowerCase())) {
          fail(file, `Broken anchor link at line ${i + 1}: ${href}`);
        }
      }
    }
  }
}

function checkFrontendBracePaths(root, file, nonFencedLines, fail) {
  for (let i = 0; i < nonFencedLines.length; i++) {
    const line = nonFencedLines[i];
    if (!line || !line.includes('{')) continue;

    for (const match of line.matchAll(/`((?:public|web)\/[^`\s)]+)`/g)) {
      const raw = match[1].replace(/(?::L?\d+(?:-L?\d+)?|#.*)$/, '');
      if (/[*?]/.test(raw) || isRetiredMonolithicI18nPath(raw)) continue;
      if (!raw.includes('{')) continue;
      const candidates = expandBraces(raw, MAX_BRACE_CANDIDATES);
      for (const relPath of candidates) {
        if (relPath.startsWith('public/') || !fs.existsSync(path.join(root, relPath))) {
          fail(file, `Missing frontend path at line ${i + 1}: ${relPath}`);
        }
      }
    }
  }
}

function normalizeMemUnit(val) {
  return String(val || '').replace(/\s+/g, '').toLowerCase();
}

function checkComposeParity(guideLinesMap, composeCfg, goEnvVars, fail) {
  if (!composeCfg) return;
  const knownFlags = new Set(composeCfg.envVars);
  if (goEnvVars) {
    for (const k of goEnvVars) knownFlags.add(k);
  }

  for (const file of COMPOSE_PARITY_GUIDES) {
    const nonFencedLines = guideLinesMap.get(file);
    if (!nonFencedLines) continue;

    for (let i = 0; i < nonFencedLines.length; i++) {
      const line = nonFencedLines[i];
      if (!line) continue;
      const lineNo = i + 1;

      if (composeCfg.gogc !== null) {
        for (const m of line.matchAll(/\bGOGC=(\d+)\b/g)) {
          if (m[1] !== composeCfg.gogc) {
            fail(file, `Mismatched GOGC at line ${lineNo}: documented ${m[1]}, compose.yaml has ${composeCfg.gogc}`);
          }
        }
      }

      if (composeCfg.gomemlimit !== null) {
        for (const m of line.matchAll(/\bGOMEMLIMIT=(\d+\s*[KMG]i?B)\b/gi)) {
          if (normalizeMemUnit(m[1]) !== normalizeMemUnit(composeCfg.gomemlimit)) {
            fail(file, `Mismatched GOMEMLIMIT at line ${lineNo}: documented ${m[1]}, compose.yaml has ${composeCfg.gomemlimit}`);
          }
        }
      }

      if (composeCfg.gogc !== null && composeCfg.gomemlimit !== null) {
        const tableMatch = /\|\s*`GOGC`\s*\/\s*`GOMEMLIMIT`\s*\|\s*`(\d+)`\s*\/\s*`(\d+\s*[KMG]i?B)`/i.exec(line);
        if (tableMatch) {
          if (tableMatch[1] !== composeCfg.gogc) {
            fail(file, `Mismatched GOGC at line ${lineNo}: documented ${tableMatch[1]}, compose.yaml has ${composeCfg.gogc}`);
          }
          if (normalizeMemUnit(tableMatch[2]) !== normalizeMemUnit(composeCfg.gomemlimit)) {
            fail(file, `Mismatched GOMEMLIMIT at line ${lineNo}: documented ${tableMatch[2]}, compose.yaml has ${composeCfg.gomemlimit}`);
          }
        }
      }

      if (composeCfg.memoryLimitMb !== null) {
        const limitPatterns = [
          /\b(\d+(?:\.\d+)?\s*[MG]i?B?)\s+Compose\s+limit\b/gi,
          /\bCompose(?:\s+retains|:)\s+(?:a\s+)?(\d+(?:\.\d+)?\s*[MG]i?B?)\s+limit\b/gi
        ];
        for (const re of limitPatterns) {
          for (const m of line.matchAll(re)) {
            const docMb = parseMemoryMb(m[1]);
            if (docMb !== null && docMb !== composeCfg.memoryLimitMb) {
              fail(file, `Mismatched Compose memory limit at line ${lineNo}: documented ${m[1]}, compose.yaml has ${composeCfg.memoryLimitMb}M`);
            }
          }
        }
      }

      for (const m of line.matchAll(/\b(ARRIBO_[A-Z0-9_]+)\b/g)) {
        const flag = m[1];
        if (!knownFlags.has(flag)) {
          fail(file, `Unknown ARRIBO_* flag at line ${lineNo}: ${flag}`);
        }
      }
    }
  }
}

function checkEnvVarParity(guideLinesMap, composeCfg, goEnvVars, fail) {
  if (!composeCfg && !goEnvVars) return;
  const knownEnvVars = new Set();
  if (composeCfg) {
    for (const k of composeCfg.envVars) knownEnvVars.add(k);
  }
  if (goEnvVars) {
    for (const k of goEnvVars) knownEnvVars.add(k);
  }

  for (const [file, nonFencedLines] of guideLinesMap.entries()) {
    let inEnvTable = false;

    for (let i = 0; i < nonFencedLines.length; i++) {
      const line = nonFencedLines[i].trim();
      if (!line.startsWith('|')) {
        inEnvTable = false;
        continue;
      }

      const cells = line.split('|').slice(1, -1).map(c => c.trim());
      if (cells.length === 0) continue;

      if (!inEnvTable) {
        if (/^Variable$/i.test(cells[0])) {
          inEnvTable = true;
        }
        continue;
      }

      if (/^:?-+:?$/.test(cells[0].replace(/\s+/g, ''))) continue;

      const firstCell = cells[0];
      let basePrefix = null;
      for (const m of firstCell.matchAll(/`([^`]+)`/g)) {
        const rawTok = m[1].trim();
        let varName = null;
        if (/^[A-Z][A-Z0-9_]{1,}$/.test(rawTok)) {
          varName = rawTok;
          if (!basePrefix) basePrefix = rawTok;
        } else if (/^_[A-Z0-9_]+$/.test(rawTok) && basePrefix) {
          varName = `${basePrefix}${rawTok}`;
        }
        if (varName && !knownEnvVars.has(varName)) {
          fail(file, `Unknown documented env var at line ${i + 1}: ${varName}`);
        }
      }
    }
  }
}

function isRouteRegistered(candidate, registeredRoutes) {
  if (candidate === '/api/*') return true;
  if (candidate.endsWith('*')) {
    const prefix = candidate.slice(0, -1);
    return registeredRoutes.some(r => r.route.startsWith(prefix));
  }
  return registeredRoutes.some(r => r.re.test(candidate));
}

function checkRouteParity(guideLinesMap, registeredRoutes, fail) {
  if (!registeredRoutes || registeredRoutes.length === 0) return;

  const routeRe = /(?:^|[\s(`'"]|localhost:\d+)(\/(?:api\/(?:[^\s`'")|,;{}]|\{[^{}\s`'")|;]+\})+|mcp(?=$|[\s`'")|,;?.])))/g;

  for (const [file, nonFencedLines] of guideLinesMap.entries()) {
    for (let i = 0; i < nonFencedLines.length; i++) {
      const line = nonFencedLines[i];
      if (!line || (!line.includes('/api/') && !line.includes('/mcp'))) continue;

      for (const match of line.matchAll(routeRe)) {
        let token = match[1];
        token = token.split('?')[0].split('#')[0].replace(/[.,;]+$/, '');
        if (!token || token === '/api/' || token === '/api/*') continue;

        const candidates = token.includes('{')
          ? expandBraces(token, MAX_BRACE_CANDIDATES)
          : [token];

        for (const candidate of candidates) {
          if (!isRouteRegistered(candidate, registeredRoutes)) {
            fail(file, `Unregistered API route at line ${i + 1}: ${candidate}`);
          }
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
      if (entry.name === 'node_modules' || entry.name === 'dist' || entry.name === 'dist-sw') continue;
      walkFiles(full, out);
    } else if (entry.isFile() && MONOLITH_SCAN_EXTS.has(path.extname(entry.name))) {
      out.push(full);
    }
  }
  return out;
}

function isValidModularPath(token) {
  const normalized = token.replace(/\\/g, '/');
  return VALID_MODULAR_SUFFIXES.some(suffix => normalized === suffix || normalized.endsWith('/' + suffix));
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
  for (const dir of ['scripts', 'web/src', 'web/test', 'web/scripts', 'test', 'docs']) {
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
  const webPkgPath = path.join(root, 'web', 'package.json');
  if (fs.existsSync(webPkgPath)) {
    Object.assign(scripts, JSON.parse(fs.readFileSync(webPkgPath, 'utf8')).scripts);
  }
  const actualSuiteCount = discoverNodeTestSuiteCount(root);
  const errors = [];
  const guideTexts = new Map();
  const guideLinesMap = new Map();
  const slugCache = new Map();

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
    const nonFencedLines = stripFencedCodeBlocks(lines);
    guideTexts.set(file, text);
    guideLinesMap.set(file, nonFencedLines);

    checkMarkdownLinksAndAnchors(root, file, nonFencedLines, slugCache, fail);
    for (const match of text.matchAll(/\bnpm run ([\w:-]+)/g)) {
      if (!Object.hasOwn(scripts, match[1])) fail(file, `Unknown npm script: ${match[1]}`);
    }
    for (const match of text.matchAll(/\bnode (scripts\/[\w.-]+\.js)/g)) {
      const bases = file.startsWith('web/') ? [root, path.join(root, 'web')] : [root];
      if (!bases.some(base => fs.existsSync(path.join(base, match[1])))) fail(file, `Missing script: ${match[1]}`);
    }

    checkCodeFences(file, lines, fail);
    checkBacktickedPaths(root, file, nonFencedLines, fail);
    checkStaleBuildClaims(file, lines, fail);
    checkStaleEnvClaims(file, lines, fail);
    checkFrontendBracePaths(root, file, nonFencedLines, fail);
    checkTestSuiteCounts(file, text, actualSuiteCount, fail);
  }

  const composeCfg = parseComposeConfig(root);
  const goEnvVarSources = discoverGoEnvVars(root);
  const goEnvVars = goEnvVarSources.size > 0 ? new Set(goEnvVarSources.keys()) : null;
  const registeredRoutes = discoverServerRoutes(root);

  checkFrontendParity(root, guideTexts, fail);
  checkEnvParity(root, guideTexts, goEnvVarSources, fail);
  checkComposeParity(guideLinesMap, composeCfg, goEnvVars, fail);
  checkEnvVarParity(guideLinesMap, composeCfg, goEnvVars, fail);
  checkRouteParity(guideLinesMap, registeredRoutes, fail);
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
  ENV_VAR_ALLOWLIST,
  BANNED_MONOLITH_NAMES,
  checkDocs
};
