'use strict';

/**
 * scripts/minify_public.js
 *
 * Minifies a COPY of public/ in place:
 *  - Parses each HTML page's ordered local `/js/...` `<script defer>` tags,
 *    extracts shared classic chunks (`js/bundles/common.bundle.js` for scripts
 *    shared by all pages, `js/bundles/shared-requests.bundle.js` for scripts
 *    shared by `index.html`, `plan.html`, and `dades.html`,
 *    `js/bundles/feature-map.bundle.js` for scripts shared by `index.html` and
 *    `plan.html`, and `js/bundles/shared-static.bundle.js` for scripts shared
 *    by `fonts.html` and `sobre.html`), concatenates remaining page scripts
 *    into `<dir>/js/bundles/<page>.bundle.js`, minifies with esbuild,
 *    validates syntax with `new vm.Script`, and rewrites each HTML page to load
 *    its ordered shared chunks followed by its slim page bundle (preserving
 *    external `<script>` tags such as Leaflet).
 *  - Minifies and keeps split on-demand locale files (`/js/i18n/{common,main,dades,plan,static}/{es,en}.js`)
 *    for `WARM_LOCALE` and removes superseded individual JS source files.
 *  - Bundles top-level `<dir>/css/*.css` entrypoints via css_bundle.js, minifies
 *    them with esbuild, and removes CSS module subdirectories.
 *  - Rewrites `<dir>/sw.js` so `STATIC_SHELL_ASSETS` precaches the emitted core
 *    shell + `common.bundle.js`, `shared-requests.bundle.js`,
 *    `feature-map.bundle.js`, and `index.bundle.js` atomically, while
 *    `OPTIONAL_SHELL_ASSETS` warms secondary HTML shells, stylesheets,
 *    secondary shared chunks (`shared-static.bundle.js`), and page bundles
 *    with `Promise.allSettled` so transient fetch errors cannot abort install.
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
  'js/i18n/main/es.js',
  'js/i18n/main/en.js',
  'js/i18n/dades/es.js',
  'js/i18n/dades/en.js',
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

function rewriteHtmlScripts(html, bundleSrcs) {
  let index = 0;
  return html.replace(LOCAL_DEFER_SCRIPT_RE, (_fullMatch, indent, _urlPath, _query, newline) => {
    const current = index++;
    if (current === 0) {
      const nl = newline || '\n';
      return bundleSrcs
        .map((src, i) => `${indent}<script defer src="${src}"></script>${i < bundleSrcs.length - 1 ? nl : (newline || '')}`)
        .join('');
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

function assertConsistentOrder(pages, scriptList, chunkName) {
  if (scriptList.length <= 1) return;
  const targetSet = new Set(scriptList);
  for (const p of pages) {
    const pageOrder = p.matches.map((m) => m.urlPath).filter((u) => targetSet.has(u));
    if (pageOrder.length !== scriptList.length) continue;
    for (let i = 0; i < scriptList.length; i++) {
      if (pageOrder[i] !== scriptList[i]) {
        throw new Error(
          `inconsistent script order for ${chunkName} chunk in ${p.page}.html: ` +
          `expected ${scriptList[i]} at position ${i}, found ${pageOrder[i]}`
        );
      }
    }
  }
}

function emitBundle(root, bundlesDir, name, urlPaths) {
  const sourceFiles = urlPaths.map((urlPath) => resolveLocalScriptPath(root, urlPath));
  const combined = sourceFiles.map((file) => fs.readFileSync(file, 'utf8')).join('\n;\n');

  fs.mkdirSync(bundlesDir, { recursive: true });
  const bundleRel = path.posix.join('js', 'bundles', `${name}.bundle.js`);
  const bundlePath = path.join(root, ...bundleRel.split('/'));
  const code = transformAndValidateJs(combined, bundlePath);
  fs.writeFileSync(bundlePath, code);

  return {
    name,
    bundlePath,
    bundleRel,
    bundleUrlPath: `/${bundleRel}`,
    scripts: [...urlPaths],
    scriptCount: urlPaths.length,
    bytesBefore: Buffer.byteLength(combined),
    bytesAfter: Buffer.byteLength(code)
  };
}

function buildPageBundles(root) {
  const htmlFiles = listHtmlPages(root);
  const bundlesDir = path.join(root, 'js', 'bundles');
  const pages = [];

  for (const htmlFile of htmlFiles) {
    const html = fs.readFileSync(htmlFile, 'utf8');
    const matches = parseLocalScripts(html);
    if (matches.length === 0) continue;
    pages.push({
      page: path.basename(htmlFile, '.html'),
      htmlFile,
      html,
      matches,
      urlSet: new Set(matches.map((m) => m.urlPath)),
      query: matches.find((m) => m.query)?.query || ''
    });
  }

  if (pages.length === 0) {
    return { bundles: [], bytesBefore: 0, bytesAfter: 0 };
  }

  const bundles = [];
  let bytesBefore = 0;
  let bytesAfter = 0;

  const sharedChunks = [];
  const claimedScripts = new Set();

  // 1. Detect scripts shared by all HTML pages -> common.bundle.js
  const commonScripts = pages.length > 1
    ? pages[0].matches
      .map((m) => m.urlPath)
      .filter((urlPath) => pages.every((p) => p.urlSet.has(urlPath)))
    : [];
  if (commonScripts.length > 0) {
    assertConsistentOrder(pages, commonScripts, 'common');
    const commonBundle = emitBundle(root, bundlesDir, 'common', commonScripts);
    commonBundle.shared = true;
    bundles.push(commonBundle);
    bytesBefore += commonBundle.bytesBefore;
    bytesAfter += commonBundle.bytesAfter;
    for (const urlPath of commonScripts) claimedScripts.add(urlPath);
    sharedChunks.push({ bundle: commonBundle, scripts: commonScripts });
  }

  // 2. Detect non-common scripts shared by specific page subsets (in load order)
  const subsetChunkSpecs = [
    { name: 'shared-requests', pageNames: ['index', 'plan', 'dades'] },
    { name: 'feature-map', pageNames: ['index', 'plan'] },
    { name: 'shared-static', pageNames: ['fonts', 'sobre'] }
  ];
  for (const spec of subsetChunkSpecs) {
    const targetPages = spec.pageNames
      .map((name) => pages.find((p) => p.page === name))
      .filter(Boolean);
    if (targetPages.length !== spec.pageNames.length) continue;

    const subsetScripts = targetPages[0].matches
      .map((m) => m.urlPath)
      .filter((urlPath) => !claimedScripts.has(urlPath) && targetPages.every((p) => p.urlSet.has(urlPath)));
    if (subsetScripts.length === 0) continue;

    assertConsistentOrder(targetPages, subsetScripts, spec.name);
    const subsetBundle = emitBundle(root, bundlesDir, spec.name, subsetScripts);
    subsetBundle.shared = true;
    bundles.push(subsetBundle);
    bytesBefore += subsetBundle.bytesBefore;
    bytesAfter += subsetBundle.bytesAfter;
    for (const urlPath of subsetScripts) claimedScripts.add(urlPath);
    sharedChunks.push({ bundle: subsetBundle, scripts: subsetScripts });
  }

  // 3. Emit slim per-page bundles and rewrite HTML script tags
  for (const p of pages) {
    const pageSharedChunks = sharedChunks.filter(
      (chunk) => chunk.scripts.every((urlPath) => p.urlSet.has(urlPath))
    );
    const pageSharedSet = new Set();
    for (const chunk of pageSharedChunks) {
      for (const urlPath of chunk.scripts) pageSharedSet.add(urlPath);
    }
    const remainingScripts = p.matches
      .map((m) => m.urlPath)
      .filter((urlPath) => !pageSharedSet.has(urlPath));

    const bundleSrcs = pageSharedChunks.map((chunk) => `${chunk.bundle.bundleUrlPath}${p.query}`);

    if (remainingScripts.length > 0) {
      const pageBundle = emitBundle(root, bundlesDir, p.page, remainingScripts);
      pageBundle.page = p.page;
      pageBundle.htmlFile = p.htmlFile;
      pageBundle.query = p.query;
      pageBundle.shared = false;
      bundles.push(pageBundle);
      bytesBefore += pageBundle.bytesBefore;
      bytesAfter += pageBundle.bytesAfter;
      bundleSrcs.push(`${pageBundle.bundleUrlPath}${p.query}`);
    }

    const rewrittenHtml = rewriteHtmlScripts(p.html, bundleSrcs);
    fs.writeFileSync(p.htmlFile, rewrittenHtml);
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

  const coreBundleNames = ['common', 'shared-requests', 'feature-map', 'index'];
  for (const name of coreBundleNames) {
    const bundle = bundles.find((b) => b.name === name);
    if (bundle) {
      coreShell.push(`  \`${bundle.bundleUrlPath}?v=\${VERSION}\``);
    }
  }

  const optionalShell = [];
  for (const rel of ['plan.html', 'dades.html', 'fonts.html', 'sobre.html']) {
    if (fs.existsSync(path.join(root, rel))) {
      optionalShell.push(`  '/${rel}'`);
    }
  }
  for (const cssFile of ['plan.css', 'dades.css']) {
    if (fs.existsSync(path.join(root, 'css', cssFile))) {
      optionalShell.push(`  \`/css/${cssFile}?v=\${VERSION}\``);
    }
  }

  const coreSet = new Set(coreBundleNames);
  const optionalBundles = bundles
    .filter((b) => !coreSet.has(b.name))
    .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
    .map((b) => `  \`${b.bundleUrlPath}?v=\${VERSION}\``);
  const optionalAssets = [...optionalShell, ...optionalBundles];

  const staticAssetsDecl = [
    'const STATIC_SHELL_ASSETS = [',
    coreShell.join(',\n'),
    '];',
    'const OPTIONAL_SHELL_ASSETS = [',
    optionalAssets.join(',\n'),
    '];'
  ].join('\n');

  const staticAssetsRe = /const STATIC_SHELL_ASSETS = \[[\s\S]*?\n\];(?:\s*const OPTIONAL_SHELL_ASSETS = \[[\s\S]*?\n\];)?/;
  if (!staticAssetsRe.test(swSrc)) {
    throw new Error('sw.js does not contain expected STATIC_SHELL_ASSETS block');
  }
  let rewritten = swSrc.replace(staticAssetsRe, staticAssetsDecl);

  const installRe = /self\.addEventListener\('install',\s*event\s*=>\s*\{\s*event\.waitUntil\(caches\.open\(CACHE_NAME\)\.then\((?:cache\s*=>\s*cache\.addAll\(STATIC_SHELL_ASSETS\)|async\s+cache\s*=>\s*\{\s*await\s+cache\.addAll\(STATIC_SHELL_ASSETS\);\s*await\s+Promise\.allSettled\(OPTIONAL_SHELL_ASSETS\.map\(url\s*=>\s*cache\.add\(url\)\)\);\s*\})\)\);\s*\}\);/;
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
