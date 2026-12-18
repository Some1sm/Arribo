'use strict';

/**
 * scripts/minify_public.js
 *
 * Minifies a COPY of public/ in place:
 *  - Parses each HTML page's ordered local `/js/...` `<script defer>` tags,
 *    concatenates them in declaration order, minifies with esbuild into
 *    `<dir>/js/bundles/<page>.bundle.js`, validates syntax with `new vm.Script`,
 *    and rewrites the HTML page to load that single local bundle (preserving
 *    external `<script>` tags such as Leaflet).
 *  - Minifies and keeps on-demand locale files (`/js/i18n/es.js`, `/js/i18n/en.js`)
 *    for `WARM_LOCALE` and removes superseded individual JS source files.
 *  - Bundles top-level `<dir>/css/*.css` entrypoints via css_bundle.js, minifies
 *    them with esbuild, and removes CSS module subdirectories.
 *  - Rewrites `<dir>/sw.js` so `STATIC_SHELL_ASSETS` precaches the emitted core
 *    shell + `index.bundle.js` atomically, while `OPTIONAL_SHELL_ASSETS` warms
 *    secondary page bundles with `Promise.allSettled` so transient fetch errors
 *    cannot abort installation.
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
const PRESERVED_LOCALE_FILES = [
  'js/i18n/common/es.js',
  'js/i18n/common/en.js',
  'js/i18n/main-landing/es.js',
  'js/i18n/main-landing/en.js',
  'js/i18n/main-line/es.js',
  'js/i18n/main-line/en.js',
  'js/i18n/dades-core/es.js',
  'js/i18n/dades-core/en.js',
  'js/i18n/dades-gps/es.js',
  'js/i18n/dades-gps/en.js',
  'js/i18n/dades-incidents/es.js',
  'js/i18n/dades-incidents/en.js',
  'js/i18n/plan/es.js',
  'js/i18n/plan/en.js',
  'js/i18n/static/es.js',
  'js/i18n/static/en.js'
];
const LOCAL_DEFER_SCRIPT_RE = /^([ \t]*)<script\s+defer\s+src="(\/js\/[^"?#]+\.js)(\?[^"]*)?"\s*><\/script>[ \t]*(\r?\n)?/gm;

function samePath(a, b) {
  return process.platform === 'win32' ? a.toLowerCase() === b.toLowerCase() : a === b;
}

function byName(a, b) {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

function listHtmlPages(root) {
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

function resolveLocalScriptPath(root, urlPath) {
  const jsRoot = path.resolve(root, 'js');
  const candidate = path.resolve(root, urlPath.replace(/^\/+/, ''));
  if (!candidate.startsWith(jsRoot + path.sep)) {
    throw new Error(`local script path escapes js/ directory: ${urlPath}`);
  }
  if (!fs.existsSync(candidate)) {
    throw new Error(`referenced local script not found: ${urlPath}`);
  }
  return candidate;
}

function parseLocalScripts(html) {
  const matches = [];
  for (const match of html.matchAll(LOCAL_DEFER_SCRIPT_RE)) {
    matches.push({
      fullMatch: match[0],
      indent: match[1] || '',
      urlPath: match[2],
      query: match[3] || '',
      newline: match[4] || ''
    });
  }
  return matches;
}

function rewriteHtmlScripts(html, matches, bundleSrc) {
  let index = 0;
  return html.replace(LOCAL_DEFER_SCRIPT_RE, (fullMatch, indent, _urlPath, _query, newline) => {
    const current = index++;
    if (current === 0) {
      return `${indent}<script defer src="${bundleSrc}"></script>${newline || ''}`;
    }
    return '';
  });
}

function transformAndValidateJs(source, filename) {
  const { code } = esbuild.transformSync(source, {
    loader: 'js',
    minify: true,
    charset: 'utf8',
    legalComments: 'eof'
  });
  new vm.Script(code, { filename });
  return code;
}

function buildPageBundles(root) {
  const htmlFiles = listHtmlPages(root);
  const bundlesDir = path.join(root, 'js', 'bundles');
  const bundles = [];
  let bytesBefore = 0;
  let bytesAfter = 0;

  for (const htmlFile of htmlFiles) {
    const html = fs.readFileSync(htmlFile, 'utf8');
    const matches = parseLocalScripts(html);
    if (matches.length === 0) continue;

    const page = path.basename(htmlFile, '.html');
    const query = matches.find((m) => m.query)?.query || '';
    const sourceFiles = matches.map((m) => resolveLocalScriptPath(root, m.urlPath));
    const combined = sourceFiles.map((file) => fs.readFileSync(file, 'utf8')).join('\n;\n');

    fs.mkdirSync(bundlesDir, { recursive: true });
    const bundleRel = path.posix.join('js', 'bundles', `${page}.bundle.js`);
    const bundlePath = path.join(root, ...bundleRel.split('/'));
    const code = transformAndValidateJs(combined, bundlePath);
    fs.writeFileSync(bundlePath, code);

    const bundleUrlPath = `/${bundleRel}`;
    const rewrittenHtml = rewriteHtmlScripts(html, matches, `${bundleUrlPath}${query}`);
    fs.writeFileSync(htmlFile, rewrittenHtml);

    const before = Buffer.byteLength(combined);
    const after = Buffer.byteLength(code);
    bytesBefore += before;
    bytesAfter += after;

    bundles.push({
      page,
      htmlFile,
      bundlePath,
      bundleRel,
      bundleUrlPath,
      query,
      scriptCount: matches.length
    });
  }

  return { bundles, bytesBefore, bytesAfter };
}

function minifyPreservedLocales(root) {
  const kept = new Set();
  let files = 0;
  let bytesBefore = 0;
  let bytesAfter = 0;

  for (const rel of PRESERVED_LOCALE_FILES) {
    const file = path.join(root, ...rel.split('/'));
    if (!fs.existsSync(file)) continue;
    const source = fs.readFileSync(file, 'utf8');
    const code = transformAndValidateJs(source, file);
    fs.writeFileSync(file, code);
    kept.add(file);
    files++;
    bytesBefore += Buffer.byteLength(source);
    bytesAfter += Buffer.byteLength(code);
  }

  return { kept, files, bytesBefore, bytesAfter };
}

function pruneSupersededJs(root, keptFiles) {
  const jsDir = path.join(root, 'js');
  if (!fs.existsSync(jsDir)) return;

  function walk(dir) {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(full);
        if (fs.readdirSync(full).length === 0) {
          fs.rmdirSync(full);
        }
      } else if (entry.isFile() && entry.name.endsWith('.js') && !keptFiles.has(full)) {
        fs.unlinkSync(full);
      }
    }
  }

  walk(jsDir);
}

function rewriteServiceWorker(root, bundles) {
  const swPath = path.join(root, 'sw.js');
  if (!fs.existsSync(swPath)) return;

  const swSrc = fs.readFileSync(swPath, 'utf8');
  if (!/const VERSION = '[^']+';/.test(swSrc)) {
    throw new Error('sw.js does not define VERSION');
  }

  const coreShell = [];
  for (const rel of ['index.html', 'manifest.webmanifest', 'icons/icon-192.png', 'icons/icon-512.png']) {
    if (fs.existsSync(path.join(root, ...rel.split('/')))) {
      coreShell.push(`  '/${rel}'`);
    }
  }
  if (fs.existsSync(path.join(root, 'css', 'base.css'))) {
    coreShell.push('  `/css/base.css?v=${VERSION}`');
  }
  if (fs.existsSync(path.join(root, 'css', 'index.css'))) {
    coreShell.push('  `/css/index.css?v=${VERSION}`');
  }

  const indexBundle = bundles.find((b) => b.page === 'index');
  if (indexBundle) {
    coreShell.push(`  \`${indexBundle.bundleUrlPath}?v=\${VERSION}\``);
  }

  const optionalBundles = bundles
    .filter((b) => b.page !== 'index')
    .sort((a, b) => (a.page < b.page ? -1 : a.page > b.page ? 1 : 0))
    .map((b) => `  \`${b.bundleUrlPath}?v=\${VERSION}\``);

  const staticAssetsDecl = [
    'const STATIC_SHELL_ASSETS = [',
    coreShell.join(',\n'),
    '];',
    'const OPTIONAL_SHELL_ASSETS = [',
    optionalBundles.join(',\n'),
    '];'
  ].join('\n');

  const staticAssetsRe = /const STATIC_SHELL_ASSETS = \[[\s\S]*?\n\];/;
  if (!staticAssetsRe.test(swSrc)) {
    throw new Error('sw.js does not contain expected STATIC_SHELL_ASSETS block');
  }
  let rewritten = swSrc.replace(staticAssetsRe, staticAssetsDecl);

  const installRe = /self\.addEventListener\('install',\s*event\s*=>\s*\{\s*event\.waitUntil\(caches\.open\(CACHE_NAME\)\.then\(cache\s*=>\s*cache\.addAll\(STATIC_SHELL_ASSETS\)\)\);\s*\}\);/;
  if (!installRe.test(rewritten)) {
    throw new Error('sw.js does not contain expected install listener');
  }
  const newInstall = [
    "self.addEventListener('install', event => {",
    '  event.waitUntil(caches.open(CACHE_NAME).then(async cache => {',
    '    await cache.addAll(STATIC_SHELL_ASSETS);',
    '    await Promise.allSettled(OPTIONAL_SHELL_ASSETS.map(url => cache.add(url)));',
    '  }));',
    '});'
  ].join('\n');
  rewritten = rewritten.replace(installRe, newInstall);

  new vm.Script(rewritten, { filename: swPath });
  fs.writeFileSync(swPath, rewritten);
}

function minifyPublicDir(dir) {
  const root = path.resolve(dir);
  if (samePath(root, SOURCE_PUBLIC)) {
    throw new Error('refusing to minify the source public/ directory; pass a copy');
  }

  const cssTargets = listCssEntrypoints(root);
  const { bundles, bytesBefore: bundleBefore, bytesAfter: bundleAfter } = buildPageBundles(root);
  const { kept: keptLocales, files: localeCount, bytesBefore: localeBefore, bytesAfter: localeAfter } = minifyPreservedLocales(root);

  if (bundles.length === 0 && localeCount === 0 && cssTargets.length === 0) {
    throw new Error('no js/css files found to minify');
  }

  const keptJs = new Set(keptLocales);
  for (const b of bundles) keptJs.add(b.bundlePath);
  pruneSupersededJs(root, keptJs);

  let bytesBefore = bundleBefore + localeBefore;
  let bytesAfter = bundleAfter + localeAfter;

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
  }
  removeCssSubdirs(root);

  if (bundles.length > 0) {
    rewriteServiceWorker(root, bundles);
  }

  return {
    files: bundles.length + localeCount + cssTargets.length,
    bundles: bundles.length,
    bytesBefore,
    bytesAfter
  };
}

if (require.main === module) {
  const dir = process.argv[2];
  if (!dir) {
    console.error('Usage: node scripts/minify_public.js <publicDir>');
    process.exit(2);
  }
  try {
    const { files, bytesBefore, bytesAfter } = minifyPublicDir(dir);
    console.log(`[minify] ${files} files: ${bytesBefore} -> ${bytesAfter} bytes`);
  } catch (err) {
    console.error(`[minify] ${err.message}`);
    process.exit(1);
  }
}

module.exports = { minifyPublicDir };
