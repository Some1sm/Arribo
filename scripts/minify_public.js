'use strict';

/**
 * scripts/minify_public.js
 *
 * Minifies and bundles a COPY of public/ in place:
 * - For each HTML page in <dir>, concatenates and minifies its ordered
 *   `<script defer src="/js/...">` files into `/js/bundles/<page>.js` and
 *   rewrites the copied HTML to load that single bundle.
 * - Keeps `/js/i18n/{ca,es,en}.js` minified on disk for dynamic locale
 *   switching and Service Worker `WARM_LOCALE`, removing individual JS files
 *   that were folded into page bundles.
 * - Rewrites `<dir>/sw.js` so `STATIC_SHELL_ASSETS` precaches the compact
 *   production home shell (6 entries instead of 45).
 * - Bundles and minifies top-level *.css entrypoints inside <dir>/css (via
 *   css_bundle.js) and removes CSS module subdirectories afterwards.
 *
 * The repository's own public/ directory is refused, so the readable sources
 * are never overwritten. Used by the Dockerfile asset stage.
 *
 * esbuild's transform API keeps top-level names (classes, functions, globals)
 * unrenamed, which the pages rely on because they share them across scripts.
 *
 * Usage: node scripts/minify_public.js <publicDir>
 */

const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const esbuild = require('esbuild');
const { bundleCss } = require('./lib/css_bundle');

const SOURCE_PUBLIC = path.resolve(__dirname, '..', 'public');
const KEEP_RUNTIME_JS = new Set([
  'js/i18n/ca.js',
  'js/i18n/es.js',
  'js/i18n/en.js'
]);
const LOCAL_DEFER_SCRIPT_RE = /^([ \t]*)<script\s+defer\s+src="(\/js\/[^"?]+\.js)(\?[^"]*)?"><\/script>[ \t]*$/gm;
const STATIC_SHELL_RE = /const STATIC_SHELL_ASSETS = \[[\s\S]*?\n\];/;

function samePath(a, b) {
  return process.platform === 'win32' ? a.toLowerCase() === b.toLowerCase() : a === b;
}

function byName(a, b) {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

function toPosixRel(root, file) {
  return path.relative(root, file).split(path.sep).join('/');
}

function listJsTargets(root) {
  const targets = [];
  const jsDir = path.join(root, 'js');
  if (!fs.existsSync(jsDir)) return targets;
  function walk(dir) {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true }).sort(byName)) {
      const file = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(file);
      else if (entry.isFile() && entry.name.endsWith('.js')) targets.push(file);
    }
  }
  walk(jsDir);
  return targets;
}

function listHtmlFiles(root) {
  if (!fs.existsSync(root)) return [];
  return fs.readdirSync(root, { withFileTypes: true })
    .sort(byName)
    .filter((entry) => entry.isFile() && entry.name.endsWith('.html'))
    .map((entry) => path.join(root, entry.name));
}

function listCssEntrypoints(root) {
  const cssDir = path.join(root, 'css');
  if (!fs.existsSync(cssDir)) return [];
  return fs.readdirSync(cssDir, { withFileTypes: true })
    .sort(byName)
    .filter((entry) => entry.isFile() && entry.name.endsWith('.css'))
    .map((entry) => path.join(cssDir, entry.name));
}

function removeCssSubdirs(root) {
  const cssDir = path.join(root, 'css');
  if (!fs.existsSync(cssDir)) return;
  for (const entry of fs.readdirSync(cssDir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      fs.rmSync(path.join(cssDir, entry.name), { recursive: true, force: true });
    }
  }
}

function pruneEmptyDirs(dir) {
  if (!fs.existsSync(dir)) return;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      const child = path.join(dir, entry.name);
      pruneEmptyDirs(child);
      if (fs.readdirSync(child).length === 0) {
        fs.rmdirSync(child);
      }
    }
  }
}

function minifyJsCode(source, filename) {
  const { code } = esbuild.transformSync(source, {
    loader: 'js',
    minify: true,
    charset: 'utf8',
    legalComments: 'eof'
  });
  new vm.Script(code, { filename });
  return code;
}

function bundlePageScripts(root) {
  const htmlFiles = listHtmlFiles(root);
  const bundledSources = new Set();
  const pagePlans = [];

  for (const htmlFile of htmlFiles) {
    const html = fs.readFileSync(htmlFile, 'utf8');
    const matches = [...html.matchAll(LOCAL_DEFER_SCRIPT_RE)];
    if (matches.length === 0) continue;

    const pageName = path.basename(htmlFile, '.html');
    const bundleRel = `js/bundles/${pageName}.js`;
    const versionQuery = matches[0][3] || '';
    const scriptFiles = [];

    for (const match of matches) {
      const srcPath = match[2];
      const query = match[3] || '';
      if (query !== versionQuery) {
        throw new Error(`${path.basename(htmlFile)} has mismatched script query "${query}" vs "${versionQuery}"`);
      }
      const rel = srcPath.replace(/^\//, '');
      const abs = path.join(root, rel);
      if (!fs.existsSync(abs)) {
        throw new Error(`missing script ${srcPath} referenced by ${path.basename(htmlFile)}`);
      }
      scriptFiles.push({ rel, abs });
      bundledSources.add(rel);
    }

    pagePlans.push({ htmlFile, html, pageName, bundleRel, versionQuery, scriptFiles });
  }

  let bytesBefore = 0;
  let bytesAfter = 0;
  const bundles = [];

  if (pagePlans.length > 0) {
    fs.mkdirSync(path.join(root, 'js', 'bundles'), { recursive: true });
  }

  for (const plan of pagePlans) {
    const parts = plan.scriptFiles.map(({ abs }) => fs.readFileSync(abs, 'utf8'));
    const rawConcat = parts.join('\n;\n');
    const rawBytes = parts.reduce((sum, src) => sum + Buffer.byteLength(src), 0);
    const minified = minifyJsCode(rawConcat, plan.bundleRel);
    const outPath = path.join(root, plan.bundleRel);
    fs.writeFileSync(outPath, minified);

    let replacedFirst = false;
    const rewrittenHtml = plan.html.replace(
      /^([ \t]*)<script\s+defer\s+src="(\/js\/[^"?]+\.js)(\?[^"]*)?"><\/script>[ \t]*(\r?\n)?/gm,
      (full, indent, _src, _query, eol = '') => {
        if (!replacedFirst) {
          replacedFirst = true;
          return `${indent}<script defer src="/${plan.bundleRel}${plan.versionQuery}"></script>${eol}`;
        }
        return '';
      }
    );
    fs.writeFileSync(plan.htmlFile, rewrittenHtml);

    bytesBefore += rawBytes;
    bytesAfter += Buffer.byteLength(minified);
    bundles.push(plan.bundleRel);
  }

  return { bundles, bundledSources, bytesBefore, bytesAfter };
}

function rewriteServiceWorker(root, homeBundleRel) {
  const swPath = path.join(root, 'sw.js');
  if (!fs.existsSync(swPath)) return;
  const swSrc = fs.readFileSync(swPath, 'utf8');
  if (!STATIC_SHELL_RE.test(swSrc)) {
    throw new Error('cannot locate STATIC_SHELL_ASSETS in sw.js');
  }
  const replacement = [
    'const STATIC_SHELL_ASSETS = [',
    "  '/index.html',",
    "  '/manifest.webmanifest',",
    "  '/icons/icon-192.png',",
    "  '/icons/icon-512.png',",
    '  `/css/base.css?v=${VERSION}`,',
    `  \`/${homeBundleRel}?v=\${VERSION}\``,
    '];'
  ].join('\n');
  const rewritten = swSrc.replace(STATIC_SHELL_RE, replacement);
  new vm.Script(rewritten, { filename: swPath });
  fs.writeFileSync(swPath, rewritten);
}

function minifyPublicDir(dir) {
  const root = path.resolve(dir);
  if (samePath(root, SOURCE_PUBLIC)) {
    throw new Error('refusing to minify the source public/ directory; pass a copy');
  }
  const jsTargets = listJsTargets(root);
  const cssTargets = listCssEntrypoints(root);
  if (jsTargets.length === 0 && cssTargets.length === 0) {
    throw new Error('no js/css files found to minify');
  }

  let bytesBefore = 0;
  let bytesAfter = 0;
  let outputFiles = 0;

  const {
    bundles,
    bundledSources,
    bytesBefore: bundleBefore,
    bytesAfter: bundleAfter
  } = bundlePageScripts(root);
  bytesBefore += bundleBefore;
  bytesAfter += bundleAfter;
  outputFiles += bundles.length;

  for (const file of jsTargets) {
    const rel = toPosixRel(root, file);
    if (bundledSources.has(rel) && !KEEP_RUNTIME_JS.has(rel)) {
      fs.rmSync(file, { force: true });
      continue;
    }
    const source = fs.readFileSync(file, 'utf8');
    const code = minifyJsCode(source, file);
    fs.writeFileSync(file, code);
    bytesBefore += Buffer.byteLength(source);
    bytesAfter += Buffer.byteLength(code);
    outputFiles += 1;
  }
  pruneEmptyDirs(path.join(root, 'js'));

  if (bundles.includes('js/bundles/index.js')) {
    rewriteServiceWorker(root, 'js/bundles/index.js');
  }

  for (const file of cssTargets) {
    const expanded = bundleCss(file);
    const { code } = esbuild.transformSync(expanded, {
      loader: 'css',
      minify: true,
      charset: 'utf8',
      legalComments: 'eof'
    });
    fs.writeFileSync(file, code);
    bytesBefore += Buffer.byteLength(expanded);
    bytesAfter += Buffer.byteLength(code);
    outputFiles += 1;
  }
  removeCssSubdirs(root);

  return { files: outputFiles, bundles, bytesBefore, bytesAfter };
}

if (require.main === module) {
  const dir = process.argv[2];
  if (!dir) {
    console.error('Usage: node scripts/minify_public.js <publicDir>');
    process.exit(2);
  }
  try {
    const { files, bundles, bytesBefore, bytesAfter } = minifyPublicDir(dir);
    console.log(`[minify] ${files} files (${bundles.length} JS bundles): ${bytesBefore} -> ${bytesAfter} bytes`);
  } catch (err) {
    console.error(`[minify] ${err.message}`);
    process.exit(1);
  }
}

module.exports = { minifyPublicDir };
