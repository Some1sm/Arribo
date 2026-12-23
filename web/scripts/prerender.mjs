/**
 * Puts each page's Catalan shell into its built HTML, so the first paint does not wait for
 * JavaScript. The client then renders over it (shared/ui/mountPage.tsx). Also adds the script
 * that runs before that first paint (src/boot/).
 */
import { createHash } from 'node:crypto';
import { readFileSync, rmSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import solid from '@solidjs/vite-plugin';
import { build } from 'vite';

const root = resolve(import.meta.dirname, '..');
const dist = resolve(root, 'dist');
const out = resolve(root, 'dist-sw/prerender');
const MARK = '<!--app-->';

await build({
  root,
  configFile: false,
  logLevel: 'warn',
  publicDir: false,
  plugins: [solid({ ssr: true })],
  build: { ssr: 'src/pages/prerender.tsx', outDir: out, emptyOutDir: true, rollupOptions: { output: { entryFileNames: 'prerender.mjs' } } },
  ssr: { noExternal: true },
});

await build({
  root,
  configFile: false,
  logLevel: 'warn',
  publicDir: false,
  build: { outDir: out, emptyOutDir: false, lib: { entry: resolve(root, 'src/boot/main.ts'), formats: ['iife'], name: 'arriboBoot', fileName: () => 'boot.js' } },
});
const boot = bootScript();

const { pages, namespaces } = await import(pathToFileURL(resolve(out, 'prerender.mjs')).href);
for (const [name, html] of Object.entries(pages)) {
  const file = resolve(dist, `${name}.html`);
  const source = readFileSync(file, 'utf8');
  if (!source.includes(MARK)) throw new Error(`${name}.html has no ${MARK}`);
  const charset = '<meta charset="UTF-8">';
  if (!source.includes(charset)) throw new Error(`${name}.html has no ${charset}`);
  // The styles hold back the first paint: asked for before the scripts, which do not.
  const styles = source.match(/<link rel="stylesheet"[^>]*>/g) ?? [];
  const rest = source.replace(/\n? *<link rel="stylesheet"[^>]*>/g, '');
  const first = `<script src="${boot}" data-page="${name}" data-ns="${namespaces[name].join(' ')}"></script>`; // before the styles, or it waits for them
  writeFileSync(file, rest.replace(charset, [charset, first, ...styles].join('\n  ')).replace(MARK, () => html));
}

/** Writes /assets/boot-<hash>.js with the names of this build's files in front. */
function bootScript() {
  const manifest = JSON.parse(readFileSync(resolve(dist, '.vite/manifest.json'), 'utf8'));
  const files = { locales: { es: {}, en: {} }, views: {}, maps: {} };
  for (const [key, chunk] of Object.entries(manifest)) {
    const locale = /src\/shared\/i18n\/dict\/(\w+)\/(es|en)\.ts$/.exec(key);
    if (locale) files.locales[locale[2]][locale[1]] = `/${chunk.file}`;
  }
  const views = {
    index: ['index.html', 'src/map/networkMap.ts'],
    line: ['index.html', 'src/pages/home/line/LineView.tsx'],
    plan: ['plan.html', 'src/map/itineraryMap.ts'],
  };
  // Below the arrivals: after everything else.
  const maps = { line: ['index.html', 'src/pages/home/line/LineView.tsx', 'src/map/lineMap.ts'] };
  // The HTML already names the files of the page itself.
  for (const [view, [page, ...onDemand]] of Object.entries(views)) files.views[view] = beyond([page], onDemand);
  for (const [view, sources] of Object.entries(maps)) files.maps[view] = beyond(sources.slice(0, -1), sources.slice(-1));
  const source = `var __BOOT_FILES__=${JSON.stringify(files)};${readFileSync(resolve(out, 'boot.js'), 'utf8')}`;
  const name = `/assets/boot-${createHash('sha256').update(source).digest('base64url').slice(0, 8)}.js`;
  writeFileSync(resolve(dist, `.${name}`), source);
  return name;

  /** The files of `wanted` that `have` does not need already. */
  function beyond(have, wanted) {
    const known = new Set();
    for (const key of have) collect(key, known);
    const all = new Set(known);
    for (const key of wanted) collect(key, all);
    return [...all].filter((file) => !known.has(file)).map((file) => `/${file}`);
  }

  function collect(key, into) {
    const chunk = manifest[key];
    if (!chunk) throw new Error(`the build has no ${key}`);
    if (into.has(chunk.file)) return;
    into.add(chunk.file);
    for (const css of chunk.css ?? []) into.add(css);
    for (const next of chunk.imports ?? []) collect(next, into);
  }
}
rmSync(out, { recursive: true, force: true });
console.log(`[prerender] ${Object.keys(pages).join(', ')}`);
