'use strict';

/**
 * scripts/build_public.js
 *
 * Builds the folder the server serves: the Vite build of web/ (every web/*.html is a page), the
 * service worker with the list of this build's files, and a .br and .gz copy of every text file.
 *
 * Usage: node scripts/build_public.js [outDir]     (npm ci in the root and in web/ first)
 * The default is public/, where the Go server looks for it; that folder is generated, never edited.
 */

const crypto = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');
const { execFileSync } = require('node:child_process');

const ROOT = path.resolve(__dirname, '..');
const ASSET_REF = /(?:src|href)="(\/assets\/[^"]+)"/g;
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

/** Every file a page may load: its chunks, their imports, lazy imports and styles. */
function manifestFiles(manifest, key, seen = new Set(), out = new Set()) {
  if (seen.has(key) || LOCALE_CHUNK.test(key) || !manifest[key]) return out;
  seen.add(key);
  const chunk = manifest[key];
  for (const file of [chunk.file, ...(chunk.css || []), ...(chunk.assets || [])]) {
    // The -ext fonts hold letters our texts hardly use: fetched when one appears.
    if (file && !file.endsWith('.html') && !/-ext-[^/]*\.woff2$/.test(file)) out.add(`/${file}`);
  }
  for (const next of [...(chunk.imports || []), ...(chunk.dynamicImports || [])]) manifestFiles(manifest, next, seen, out);
  return out;
}

function workerBuildInfo(out, pages, manifest, hash) {
  const filesOf = (name) => {
    const html = fs.readFileSync(path.join(out, name), 'utf8');
    return new Set([...[...html.matchAll(ASSET_REF)].map((m) => m[1]), ...manifestFiles(manifest, name)]);
  };
  const core = new Set();
  if (pages.includes('index.html')) {
    core.add('/index.html');
    for (const url of filesOf('index.html')) core.add(url);
  }
  for (const rel of SHELL_FILES) if (fs.existsSync(path.join(out, rel))) core.add(`/${rel}`);
  const optional = new Set();
  // facts.html is what the saved timetables open in without a signal.
  for (const name of pages) {
    if (name === 'index.html') continue;
    optional.add(`/${name}`);
    for (const url of filesOf(name)) if (!core.has(url)) optional.add(url);
  }

  const locales = { es: {}, en: {} };
  for (const [key, chunk] of Object.entries(manifest)) {
    const match = LOCALE_CHUNK.exec(key);
    if (match) locales[match[2]][match[1]] = [`/${chunk.file}`];
  }
  return { cache: `arribo-mataro-cache-v300-${hash}`, core: [...core], optional: [...optional], locales };
}

/** The licences of the libraries in the scripts (and what they need), which the minifier drops, and of the fonts. */
function licenceTexts(webDir) {
  const read = (dir) => JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
  const texts = new Map();
  const add = (name) => {
    if (texts.has(name)) return;
    const dir = path.join(webDir, 'node_modules', name);
    const { version, homepage = '', dependencies = {} } = read(dir);
    const file = fs.readdirSync(dir).find((f) => /^licen[sc]e/i.test(f));
    if (!file) throw new Error(`${name} has no licence file`);
    texts.set(name, `${name} ${version} ${homepage}`.trim() + `\n\n${fs.readFileSync(path.join(dir, file), 'utf8').trim()}\n`);
    Object.keys(dependencies).forEach(add);
  };
  Object.keys(read(webDir).dependencies).forEach(add);
  const fonts = path.join(webDir, 'src', 'fonts');
  for (const file of fs.existsSync(fonts) ? fs.readdirSync(fonts).filter((f) => f.endsWith('.OFL.txt')) : []) {
    texts.set(`~${file}`, `Font: ${file.replace('.OFL.txt', '')}\n\n${fs.readFileSync(path.join(fonts, file), 'utf8').trim()}\n`);
  }
  const rule = `\n${'-'.repeat(72)}\n\n`;
  return `Third-party software and fonts of this site\n${rule}${[...texts.keys()].sort().map((name) => texts.get(name)).join(rule)}`;
}

/** Compressed copies next to each text file; the server sends them as they are (app/compress.go). */
function precompress(out) {
  for (const file of walk(out)) {
    if (!/\.(?:js|css|html|svg|json|webmanifest)$/.test(file) || file.includes(`${path.sep}.pages${path.sep}`)) continue;
    const source = fs.readFileSync(file);
    if (source.length < 1024) continue;
    const params = { [zlib.constants.BROTLI_PARAM_QUALITY]: 11, [zlib.constants.BROTLI_PARAM_SIZE_HINT]: source.length };
    fs.writeFileSync(`${file}.br`, zlib.brotliCompressSync(source, { params }));
    fs.writeFileSync(`${file}.gz`, zlib.gzipSync(source, { level: 9 }));
  }
}

function buildPublic(outDir = path.join(ROOT, 'public'), { webDir = path.join(ROOT, 'web'), buildWeb = true } = {}) {
  const out = path.resolve(outDir);
  if (inside(out, path.resolve(webDir)) || inside(path.resolve(webDir), out)) {
    throw new Error('refusing to build over the sources; pass another folder');
  }
  const pages = htmlNames(webDir);
  if (buildWeb) execFileSync('npm', ['run', 'build'], { cwd: webDir, stdio: 'inherit' });
  const dist = path.join(webDir, 'dist');
  for (const name of pages) {
    if (!fs.existsSync(path.join(dist, name))) throw new Error(`web build has no ${name}`);
  }
  if (fs.existsSync(out) && fs.readdirSync(out).length && !fs.existsSync(path.join(out, 'sw.js'))) {
    throw new Error(`${out} has other files in it; pass an empty folder`);
  }

  fs.rmSync(out, { recursive: true, force: true });
  fs.cpSync(dist, out, { recursive: true, filter: (src) => path.basename(src) !== '.vite' });
  fs.writeFileSync(path.join(out, 'licenses.txt'), licenceTexts(webDir));

  const worker = fs.readFileSync(path.join(webDir, 'dist-sw', 'sw.js'), 'utf8');
  const manifest = JSON.parse(fs.readFileSync(path.join(dist, '.vite', 'manifest.json'), 'utf8'));
  const digest = crypto.createHash('sha256').update(worker);
  for (const file of walk(out)) digest.update(path.relative(out, file)).update(fs.readFileSync(file));
  const info = workerBuildInfo(out, pages, manifest, digest.digest('hex').slice(0, 8));
  fs.writeFileSync(path.join(out, 'sw.js'), `self.__ARRIBO_BUILD__=${JSON.stringify(info)};\n${worker}`);
  precompress(out);
  return { pages, info };
}

if (require.main === module) {
  try {
    const { pages, info } = buildPublic(process.argv[2]);
    console.log(`[build_public] ${pages.join(', ')}; ${info.cache}`);
  } catch (err) {
    console.error(`[build_public] ${err.message}`);
    process.exit(1);
  }
}

module.exports = { buildPublic };
