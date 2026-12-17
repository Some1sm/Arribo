'use strict';

/**
 * scripts/lib/vm_bundle_worker.js
 *
 * Tiny async esbuild runner invoked synchronously via execFileSync by
 * scripts/lib/js_bundle.js ONLY when a VM test pre-seeds sandbox mocks
 * (e.g. sandbox.ArriboI18n, sandbox.TransitPwa, sandbox.TransitMap) that
 * need an esbuild plugin to resolve module imports to `globalThis.<Name>`.
 */

const fs = require('node:fs');
const path = require('node:path');
const esbuild = require('esbuild');

async function main() {
  const input = JSON.parse(fs.readFileSync(0, 'utf8'));
  const { root, absFiles, externalEntries } = input;
  const externalMap = new Map(externalEntries);

  const lines = absFiles.map((abs, idx) => {
    const spec = JSON.stringify(abs);
    return `export * from ${spec};\nimport * as __m${idx} from ${spec};\nvoid __m${idx};`;
  });
  const virtualEntry = lines.join('\n');

  const plugins = [
    {
      name: 'vm-sandbox-externals',
      setup(build) {
        build.onResolve({ filter: /^\./ }, (args) => {
          const resolved = path.normalize(path.resolve(args.resolveDir, args.path));
          if (externalMap.has(resolved)) {
            return { path: resolved, namespace: 'vm-external' };
          }
          return null;
        });
        build.onLoad({ filter: /.*/, namespace: 'vm-external' }, (args) => {
          const entry = externalMap.get(args.path) || {};
          const exportsCode = (entry.exports || []).map((name) => {
            if (name === 'default') {
              const fallback = entry.defaultGlobal || (entry.exports || []).find((n) => n !== 'default') || 'default';
              return `export default globalThis[${JSON.stringify(fallback)}];`;
            }
            return `export const ${name} = globalThis[${JSON.stringify(name)}];`;
          }).join('\n');
          return { contents: exportsCode, loader: 'js' };
        });
      }
    }
  ];

  const result = await esbuild.build({
    stdin: {
      contents: virtualEntry,
      resolveDir: root,
      sourcefile: 'vm-entry.js',
      loader: 'js'
    },
    bundle: true,
    format: 'iife',
    globalName: '__arriboVmExports',
    target: 'es2022',
    write: false,
    plugins
  });

  process.stdout.write(result.outputFiles[0].text);
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
