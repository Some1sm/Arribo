/// <reference types="vitest/config" />
import { existsSync, readdirSync } from 'node:fs';
import { createRequire } from 'node:module';
import { resolve } from 'node:path';
import solid from '@solidjs/vite-plugin';
import { defineConfig, type Plugin } from 'vite';

const WEB = import.meta.dirname;
const STYLES = resolve(WEB, 'src/styles');
const { bundleCss } = createRequire(import.meta.url)('../scripts/lib/css_bundle.js') as { bundleCss: (file: string) => string };

/** Every web/*.html is a page: scripts/build_public.js uses the same rule. */
const pages = Object.fromEntries(
  readdirSync(WEB)
    .filter((name) => name.endsWith('.html'))
    .map((name) => [name.slice(0, -'.html'.length), resolve(WEB, name)]),
);

/**
 * The entry stylesheets (src/styles/*.css) hold only `@import`s, in the order of the cascade. They
 * are bundled by scripts/lib/css_bundle.js, which the style tests of the repository use too.
 */
function entryStylesheets(): Plugin {
  return {
    name: 'arribo-entry-stylesheets',
    enforce: 'pre',
    load(id) {
      const file = id.split('?')[0] ?? id;
      if (!file.startsWith(`${STYLES}/`) || !file.endsWith('.css') || file.slice(STYLES.length + 1).includes('/')) return null;
      return bundleCss(file);
    },
  };
}

const ALIASES: Record<string, string> = {
  '/plan': '/plan.html', '/com-anar-hi': '/plan.html', '/rutes': '/plan.html', '/itinerari': '/plan.html',
  '/dades': '/dades.html', '/observatori': '/dades.html', '/analytics': '/dades.html',
  '/fonts': '/fonts.html', '/sources': '/fonts.html', '/fuentes': '/fonts.html',
  '/sobre': '/sobre.html', '/about': '/sobre.html', '/info': '/sobre.html',
  '/contacte': '/sobre.html', '/contacto': '/sobre.html',
};

/** Dev server only: the Go server's page aliases. */
function devLikeGo(): Plugin {
  return {
    name: 'arribo-dev-like-go',
    apply: 'serve',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const path = (req.url ?? '/').split('?')[0] ?? '/';
        const page = ALIASES[path] ?? (/^\/(es\/linea|en\/line|linia)\//.test(path) ? '/index.html' : undefined);
        if (page && existsSync(resolve(WEB, `.${page}`))) req.url = page + (req.url?.slice(path.length) ?? '');
        next();
      });
    },
  };
}

export default defineConfig({
  plugins: [solid(), entryStylesheets(), devLikeGo()],
  server: { proxy: { '/api': 'http://localhost:3000' } },
  build: {
    manifest: true,
    // The polyfill is not needed by any browser that can run these pages.
    modulePreload: { polyfill: false },
    rollupOptions: { input: pages },
  },
  test: {
    environment: 'jsdom',
    include: ['test/**/*.test.{ts,tsx}'],
    restoreMocks: true,
    unstubGlobals: true,
  },
});
