/**
 * Puts each page's Catalan shell into its built HTML, so the first paint does not wait for
 * JavaScript. The client then renders over it (shared/ui/mountPage.tsx).
 */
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

const { pages } = await import(pathToFileURL(resolve(out, 'prerender.mjs')).href);
for (const [name, html] of Object.entries(pages)) {
  const file = resolve(dist, `${name}.html`);
  const source = readFileSync(file, 'utf8');
  if (!source.includes(MARK)) throw new Error(`${name}.html has no ${MARK}`);
  writeFileSync(file, source.replace(MARK, () => html));
}
rmSync(out, { recursive: true, force: true });
console.log(`[prerender] ${Object.keys(pages).join(', ')}`);
