'use strict';

/**
 * scripts/build_public.js
 *
 * Assembles the folder the server serves while the frontend is being rewritten:
 *  - the pages already ported (every web/*.html) from the Vite build, with their /assets/;
 *  - the old, not yet ported pages of public/, minified by scripts/minify_public.js;
 *  - icons, manifest, and the service worker of web/src/sw with the list of this build's files.
 *
 * The old pages are minified from the whole of public/, so their bundles are byte for byte the
 * ones served today under the same `?v=`; bundles only a ported page used are then removed.
 *
 * Usage: node scripts/build_public.js <outDir>     (npm ci in the root and in web/ first)
 */

const crypto = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');
const { execFileSync } = require('node:child_process');
const { minifyPublicDir } = require('./minify_public');

const ROOT = path.resolve(__dirname, '..');
const ASSET_REF = /(?:src|href)="(\/(?:assets|js|css)\/[^"]+)"/g;
const LOCALE_CHUNK = /src\/shared\/i18n\/dict\/(common|main|dades|plan|static)\/(es|en)\.ts$/;
const SHELL_FILES = ['manifest.webmanifest', 'icons/icon-192.png', 'icons/icon-512.png'];

const htmlNames = (dir) => (fs.existsSync(dir) ? fs.readdirSync(dir).filter((f) => f.endsWith('.html')).sort() : []);
const inside = (child, parent) => child === parent || child.startsWith(parent + path.sep);

function walk(dir) {
  if (!fs.existsSync(dir)) return [];
  return fs.readdirSync(dir, { withFileTypes: true })
    .sort((a, b) => (a.name < b.name ? -1 : 1))
    .flatMap((e) => (e.isDirectory() ? walk(path.join(dir, e.name)) : [path.join(dir, e.name)]));
}

/** Every file a ported page may load: its chunks, their imports, lazy imports and styles. */
function manifestFiles(manifest, key, seen = new Set(), out = new Set()) {
  if (seen.has(key) || LOCALE_CHUNK.test(key) || !manifest[key]) return out;
  seen.add(key);
  const chunk = manifest[key];
  for (const file of [chunk.file, ...(chunk.css || []), ...(chunk.assets || [])]) {
    if (file && !file.endsWith('.html')) out.add(`/${file}`);
  }
  for (const next of [...(chunk.imports || []), ...(chunk.dynamicImports || [])]) manifestFiles(manifest, next, seen, out);
  return out;
}

function workerBuildInfo(out, ported, manifest, version, hash) {
  const exists = (url) => fs.existsSync(path.join(out, url.split('?')[0]));
  const filesOf = (name) => {
    const html = fs.readFileSync(path.join(out, name), 'utf8');
    const refs = new Set([...html.matchAll(ASSET_REF)].map((m) => m[1]));
    if (ported.includes(name)) for (const file of manifestFiles(manifest, name)) refs.add(file);
    return [...refs];
  };
  const pages = htmlNames(out);
  const core = new Set();
  if (pages.includes('index.html')) {
    core.add('/index.html');
    for (const url of filesOf('index.html')) core.add(url);
  }
  for (const rel of SHELL_FILES) if (exists(`/${rel}`)) core.add(`/${rel}`);
  const optional = new Set();
  for (const name of pages) {
    if (name === 'index.html') continue;
    optional.add(`/${name}`);
    for (const url of filesOf(name)) if (!core.has(url)) optional.add(url);
  }

  const locales = { es: {}, en: {} };
  const add = (lang, ns, url) => (locales[lang][ns] ||= []).push(url);
  for (const [key, chunk] of Object.entries(manifest)) {
    const match = LOCALE_CHUNK.exec(key);
    if (match) add(match[2], match[1], `/${chunk.file}`);
  }
  for (const lang of ['es', 'en']) {
    for (const ns of ['common', 'main', 'dades', 'plan', 'static']) {
      const url = `/js/i18n/${ns}/${lang}.js`;
      if (exists(url)) add(lang, ns, `${url}?v=${version}`);
    }
  }
  return { version, cache: `arribo-mataro-cache-v260-${hash}`, core: [...core], optional: [...optional], locales };
}

/** Compressed copies next to each text file; the server sends them as they are (app/compress.go). */
function precompress(out) {
  for (const file of walk(out)) {
    if (!/\.(?:js|css|html|svg|json|webmanifest)$/.test(file)) continue;
    const source = fs.readFileSync(file);
    if (source.length < 1024) continue;
    const params = { [zlib.constants.BROTLI_PARAM_QUALITY]: 11, [zlib.constants.BROTLI_PARAM_SIZE_HINT]: source.length };
    fs.writeFileSync(`${file}.br`, zlib.brotliCompressSync(source, { params }));
    fs.writeFileSync(`${file}.gz`, zlib.gzipSync(source, { level: 9 }));
  }
}

function buildPublic(outDir, { publicDir = path.join(ROOT, 'public'), webDir = path.join(ROOT, 'web'), buildWeb = true } = {}) {
  const out = path.resolve(outDir);
  if (inside(out, path.resolve(publicDir)) || inside(out, path.resolve(webDir)) || inside(path.resolve(publicDir), out)) {
    throw new Error('refusing to build over the sources; pass another folder');
  }
  const ported = htmlNames(webDir);
  if (buildWeb) execFileSync('npm', ['run', 'build'], { cwd: webDir, stdio: 'inherit' });
  const dist = path.join(webDir, 'dist');
  for (const name of ported) {
    if (!fs.existsSync(path.join(dist, name))) throw new Error(`web build has no ${name}`);
  }

  fs.rmSync(out, { recursive: true, force: true });
  fs.cpSync(publicDir, out, { recursive: true });
  const oldSw = fs.readFileSync(path.join(out, 'sw.js'), 'utf8');
  const oldVersion = /const VERSION = '([^']+)';/.exec(oldSw)?.[1];
  if (!oldVersion) throw new Error('public/sw.js does not define VERSION');
  const unported = htmlNames(out).filter((name) => !ported.includes(name));
  if (unported.length) {
    minifyPublicDir(out);
    const used = unported.map((name) => fs.readFileSync(path.join(out, name), 'utf8')).join('\n');
    for (const file of walk(path.join(out, 'js', 'bundles'))) {
      if (!used.includes(`/js/bundles/${path.basename(file)}`)) fs.rmSync(file);
    }
  } else {
    for (const dir of ['js', 'css']) fs.rmSync(path.join(out, dir), { recursive: true, force: true });
  }
  for (const name of [...ported, 'sw.js']) fs.rmSync(path.join(out, name), { force: true });

  const worker = fs.readFileSync(path.join(webDir, 'dist-sw', 'sw.js'), 'utf8');
  const manifest = JSON.parse(fs.readFileSync(path.join(dist, '.vite', 'manifest.json'), 'utf8'));
  fs.cpSync(dist, out, { recursive: true, filter: (src) => path.basename(src) !== '.vite' });

  const digest = crypto.createHash('sha256').update(worker);
  for (const file of walk(out)) digest.update(path.relative(out, file)).update(fs.readFileSync(file));
  const hash = digest.digest('hex').slice(0, 8);

  const info = workerBuildInfo(out, ported, manifest, oldVersion, hash);
  fs.writeFileSync(path.join(out, 'sw.js'), `self.__ARRIBO_BUILD__=${JSON.stringify(info)};\n${worker}`);
  precompress(out);
  return { ported, unported, info };
}

if (require.main === module) {
  const dir = process.argv[2];
  if (!dir) {
    console.error('Usage: node scripts/build_public.js <outDir>');
    process.exit(2);
  }
  try {
    const { ported, unported, info } = buildPublic(dir);
    console.log(`[build_public] ported: ${ported.join(', ')}; old: ${unported.join(', ')}; ${info.cache}`);
  } catch (err) {
    console.error(`[build_public] ${err.message}`);
    process.exit(1);
  }
}

module.exports = { buildPublic };
