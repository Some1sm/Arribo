/** The service worker: one classic script, `dist-sw/sw.js`. */
import { resolve } from 'node:path';
import { defineConfig } from 'vite';

export default defineConfig({
  publicDir: false,
  build: {
    outDir: 'dist-sw',
    lib: { entry: resolve(import.meta.dirname, 'src/sw/sw.ts'), formats: ['iife'], name: 'arriboSw', fileName: () => 'sw.js' },
  },
});
