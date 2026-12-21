'use strict';

/**
 * scripts/minify_public.js
 *
 * Minifies a COPY of public/ in place:
 *  - Parses each HTML page's ordered local `/js/...` `<script defer>` tags,
 *    extracts shared classic chunks (`js/bundles/common.bundle.js` for scripts
 *    shared by all pages and `js/bundles/feature-map.bundle.js` for scripts
 *    shared by `index.html` and `plan.html`), concatenates remaining page
 *    scripts into `<dir>/js/bundles/<page>.bundle.js`, minifies with esbuild,
 *    validates syntax with `new vm.Script`, and rewrites each HTML page to load
 *    its ordered shared chunks followed by its slim page bundle (preserving
 *    external `<script>` tags such as Leaflet).
 *  - Minifies and keeps split on-demand locale files (`/js/i18n/{common,main,dades,plan,static}/{es,en}.js`)
 *    for `WARM_LOCALE` and removes superseded individual JS source files.
 *  - Bundles top-level `<dir>/css/*.css` entrypoints via css_bundle.js, minifies
 *    them with esbuild, and removes CSS module subdirectories.
 *  - Rewrites `<dir>/sw.js` so `STATIC_SHELL_ASSETS` precaches the emitted core
 *    shell + `common.bundle.js`, `feature-map.bundle.js`, and `index.bundle.js`
 *    atomically, while `OPTIONAL_SHELL_ASSETS` warms secondary HTML shells,
 *    stylesheets, and page bundles with `Promise.allSettled` so transient
 *    fetch errors cannot abort install.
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
const REQUIRED_PRESERVED_LOCALE_LANGS = ['en', 'es'];
const SCRIPT_OR_COMMENT_RE = /(<!--[\s\S]*?-->)|([ \t]*)<script\b([^>]*)><\/script\s*>([ \t]*\r?\n)?/gi;
const ANY_SCRIPT_TAG_RE = /<script\b([^>]*)>/gi;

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

function extractAttrValue(attrs, name) {
  const re = new RegExp(`(?:^|\\s)${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s"'=<>\`]+))`, 'i');
  const match = attrs.match(re);
  if (!match) return null;
  return match[1] ?? match[2] ?? match[3] ?? '';
}

function parseLocalDeferScriptAttrs(attrs) {
  const hasDefer = /(?:^|\s)defer(?:\s*=\s*(?:"(?:defer)?"|'(?:defer)?'|defer))?(?=\s|$)/i.test(attrs);
  if (!hasDefer) return null;
  if (/(?:^|\s)async(?:\s|=|$)/i.test(attrs)) return null;

  const typeVal = extractAttrValue(attrs, 'type');
  if (typeVal !== null) {
    const normalizedType = typeVal.trim().toLowerCase();
    if (normalizedType !== '' && normalizedType !== 'text/javascript' && normalizedType !== 'application/javascript') {
      return null;
    }
  }

  const srcMatch = attrs.match(/(?:^|\s)src\s*=\s*(?:"([^"]*)"|'([^']*)')/i);
  if (!srcMatch) return null;
  const rawSrc = srcMatch[1] ?? srcMatch[2];
  const localMatch = rawSrc.match(/^(\/js\/[^"?#]+\.js)(\?[^#]*)?$/);
  if (!localMatch) return null;

  return {
    urlPath: localMatch[1],
    query: localMatch[2] || ''
  };
}

function extractNewline(trailing) {
  if (!trailing) return '';
  return trailing.includes('\r\n') ? '\r\n' : '\n';
}

function parseLocalScripts(html) {
  const matches = [];
  for (const match of html.matchAll(SCRIPT_OR_COMMENT_RE)) {
    if (match[1]) continue;
    const parsed = parseLocalDeferScriptAttrs(match[3] || '');
    if (!parsed) continue;
    matches.push({
      fullMatch: match[0],
      indent: match[2] || '',
      urlPath: parsed.urlPath,
      query: parsed.query,
      newline: extractNewline(match[4])
    });
  }
  return matches;
}

function rewriteHtmlScripts(html, bundleSrcs) {
  let index = 0;
  return html.replace(SCRIPT_OR_COMMENT_RE, (fullMatch, comment, indent, attrs, trailing) => {
    if (comment) return fullMatch;
    if (!parseLocalDeferScriptAttrs(attrs || '')) return fullMatch;
    const current = index++;
    if (current === 0) {
      const newline = extractNewline(trailing);
      const nl = newline || '\n';
      return bundleSrcs
        .map((src, i) => `${indent || ''}<script defer src="${src}"></script>${i < bundleSrcs.length - 1 ? nl : newline}`)
        .join('');
    }
    return '';
  });
}

function validateRewrittenHtmlScripts(root, keptJs, bundlePaths) {
  const jsRoot = path.resolve(root, 'js');
  for (const htmlFile of listHtmlPages(root)) {
    const html = fs.readFileSync(htmlFile, 'utf8').replace(/<!--[\s\S]*?-->/g, '');
    const pageName = path.basename(htmlFile);
    for (const match of html.matchAll(ANY_SCRIPT_TAG_RE)) {
      const rawSrc = extractAttrValue(match[1] || '', 'src');
      if (!rawSrc || !rawSrc.startsWith('/js/')) continue;
      const urlPath = rawSrc.split(/[?#]/)[0];
      const resolved = path.resolve(root, urlPath.replace(/^\/+/, ''));
      if (!resolved.startsWith(jsRoot + path.sep)) {
        throw new Error(`${pageName} references local script outside js/: ${rawSrc}`);
      }
      if (!keptJs.has(resolved) || !bundlePaths.has(resolved)) {
        throw new Error(`${pageName} retains unbundled or dangling local script: ${rawSrc}`);
      }
    }
  }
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

  // 1. Detect scripts shared by all HTML pages -> common.bundle.js
  const commonScripts = pages.length > 1
    ? pages[0].matches
      .map((m) => m.urlPath)
      .filter((urlPath) => pages.every((p) => p.urlSet.has(urlPath)))
    : [];
  const commonSet = new Set(commonScripts);
  let commonBundle = null;
  if (commonScripts.length > 0) {
    assertConsistentOrder(pages, commonScripts, 'common');
    commonBundle = emitBundle(root, bundlesDir, 'common', commonScripts);
    commonBundle.shared = true;
    bundles.push(commonBundle);
    bytesBefore += commonBundle.bytesBefore;
    bytesAfter += commonBundle.bytesAfter;
  }

  // 2. Detect non-common scripts shared by index.html and plan.html -> feature-map.bundle.js
  const indexPage = pages.find((p) => p.page === 'index');
  const planPage = pages.find((p) => p.page === 'plan');
  const featureMapScripts = indexPage && planPage
    ? indexPage.matches
      .map((m) => m.urlPath)
      .filter((urlPath) => !commonSet.has(urlPath) && planPage.urlSet.has(urlPath))
    : [];
  const featureMapSet = new Set(featureMapScripts);
  let featureMapBundle = null;
  if (featureMapScripts.length > 0) {
    assertConsistentOrder([indexPage, planPage], featureMapScripts, 'feature-map');
    featureMapBundle = emitBundle(root, bundlesDir, 'feature-map', featureMapScripts);
    featureMapBundle.shared = true;
    bundles.push(featureMapBundle);
    bytesBefore += featureMapBundle.bytesBefore;
    bytesAfter += featureMapBundle.bytesAfter;
  }

  // 3. Emit slim per-page bundles and rewrite HTML script tags
  for (const p of pages) {
    const usesFeatureMap = Boolean(
      featureMapBundle && featureMapScripts.every((urlPath) => p.urlSet.has(urlPath))
    );
    const remainingScripts = p.matches
      .map((m) => m.urlPath)
      .filter((urlPath) => !commonSet.has(urlPath) && (!usesFeatureMap || !featureMapSet.has(urlPath)));

    const bundleSrcs = [];
    if (commonBundle) {
      bundleSrcs.push(`${commonBundle.bundleUrlPath}${p.query}`);
    }
    if (usesFeatureMap) {
      bundleSrcs.push(`${featureMapBundle.bundleUrlPath}${p.query}`);
    }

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

function listI18nNamespaces(root) {
  const i18nDir = path.join(root, 'js', 'i18n');
  if (!fs.existsSync(i18nDir)) return null;
  return fs.readdirSync(i18nDir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .sort(byName)
    .map((entry) => entry.name);
}

function parseStringArrayConst(filePath, constName) {
  if (!fs.existsSync(filePath)) return null;
  const source = fs.readFileSync(filePath, 'utf8');
  const match = source.match(new RegExp(`\\bconst\\s+${constName}\\s*=\\s*\\[([\\s\\S]*?)\\]\\s*;`));
  if (!match) return null;
  return [...match[1].matchAll(/(['"])([^'"]+)\1/g)].map((m) => m[2]);
}

function validateI18nNamespaces(root, discoveredNamespaces) {
  const discoveredSet = new Set(discoveredNamespaces);
  const checks = [
    { file: path.join(root, ...'js/i18n/i18n.js'.split('/')), label: 'js/i18n/i18n.js', constName: 'ALLOWED_NAMESPACES' },
    { file: path.join(root, 'sw.js'), label: 'sw.js', constName: 'ALLOWED_I18N_NAMESPACES' }
  ];

  for (const { file, label, constName } of checks) {
    const declared = parseStringArrayConst(file, constName);
    if (declared === null) continue;
    const declaredSet = new Set(declared);
    const missingFromDeclared = discoveredNamespaces.filter((ns) => !declaredSet.has(ns));
    const missingOnDisk = [...declaredSet].sort().filter((ns) => !discoveredSet.has(ns));
    if (missingFromDeclared.length > 0 || missingOnDisk.length > 0) {
      const details = [];
      if (missingFromDeclared.length > 0) {
        details.push(`missing from ${constName}: ${missingFromDeclared.join(', ')}`);
      }
      if (missingOnDisk.length > 0) {
        details.push(`missing on disk: ${missingOnDisk.join(', ')}`);
      }
      throw new Error(`i18n namespace mismatch in ${label} (${details.join('; ')})`);
    }
  }
}

function minifyPreservedLocales(root) {
  const kept = new Set();
  let files = 0;
  let bytesBefore = 0;
  let bytesAfter = 0;

  const namespaces = listI18nNamespaces(root);
  if (namespaces === null) {
    return { kept, files, bytesBefore, bytesAfter };
  }

  validateI18nNamespaces(root, namespaces);

  for (const ns of namespaces) {
    for (const lang of REQUIRED_PRESERVED_LOCALE_LANGS) {
      const rel = path.posix.join('js', 'i18n', ns, `${lang}.js`);
      const file = path.join(root, ...rel.split('/'));
      if (!fs.existsSync(file)) {
        throw new Error(`missing required locale file: ${rel}`);
      }
      const source = fs.readFileSync(file, 'utf8');
      const code = transformAndValidateJs(source, file);
      fs.writeFileSync(file, code);
      kept.add(file);
      files++;
      bytesBefore += Buffer.byteLength(source);
      bytesAfter += Buffer.byteLength(code);
    }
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

  const coreBundleNames = ['common', 'feature-map', 'index'];
  for (const name of coreBundleNames) {
    const bundle = bundles.find((b) => b.name === name);
    if (bundle) {
      coreShell.push(`  \`${bundle.bundleUrlPath}?v=\${VERSION}\``);
    }
  }

  const optionalShell = [];
  for (const htmlFile of listHtmlPages(root)) {
    const rel = path.basename(htmlFile);
    if (rel === 'index.html') continue;
    optionalShell.push(`  '/${rel}'`);
  }
  const coreCssFiles = new Set(['base.css', 'index.css']);
  for (const cssPath of listCssEntrypoints(root)) {
    const cssFile = path.basename(cssPath);
    if (coreCssFiles.has(cssFile)) continue;
    optionalShell.push(`  \`/css/${cssFile}?v=\${VERSION}\``);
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

  const keptJs = new Set(keptLocales);
  const bundlePaths = new Set();
  for (const b of bundles) {
    keptJs.add(b.bundlePath);
    bundlePaths.add(b.bundlePath);
  }
  validateRewrittenHtmlScripts(root, keptJs, bundlePaths);

  if (bundles.length === 0 && localeCount === 0 && cssTargets.length === 0) {
    throw new Error('no js/css files found to minify');
  }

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
