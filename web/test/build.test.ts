// @vitest-environment node
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterAll, describe, expect, it } from 'vitest';

const root = join(import.meta.dirname, '../..');
describe('build_public', () => {
  const tmp = mkdtempSync(join(tmpdir(), 'arribo-build-'));
  afterAll(() => rmSync(tmp, { recursive: true, force: true }));
  const { buildPublic } = createRequire(import.meta.url)('../../scripts/build_public.js') as {
    buildPublic: (out: string, opts: object) => { pages: string[]; info: { cache: string; core: string[]; optional: string[]; locales: Record<string, Record<string, string[]>> } };
  };

  // A web project with one page, already built.
  const webDir = join(tmp, 'web');
  const write = (file: string, text: string) => {
    mkdirSync(join(webDir, file, '..'), { recursive: true });
    writeFileSync(join(webDir, file), text);
  };
  write('fonts.html', '');
  write('dist/fonts.html', '<script type="module" src="/assets/fonts-a.js"></script><p>new</p>');
  write('index.html', '');
  write('dist/index.html', '<script type="module" src="/assets/index-c.js"></script>');
  write('dist/assets/index-c.js', '3');
  write('dist/assets/fonts-a.js', '1');
  write('dist/assets/en-common-b.js', '2');
  write('dist/.vite/manifest.json', JSON.stringify({
    'fonts.html': { file: 'assets/fonts-a.js', dynamicImports: ['src/shared/i18n/dict/common/en.ts'] },
    'src/shared/i18n/dict/common/en.ts': { file: 'assets/en-common-b.js' },
  }));
  write('dist-sw/sw.js', '/*worker*/');

  it('puts the pages together with a worker that lists them', () => {
    const out = join(tmp, 'out');
    const { pages, info } = buildPublic(out, { webDir, buildWeb: false });
    expect(pages).toEqual(['fonts.html', 'index.html']);
    expect(readFileSync(join(out, 'fonts.html'), 'utf8')).toContain('<p>new</p>');
    expect(existsSync(join(out, '.vite'))).toBe(false);
    expect(readFileSync(join(out, 'sw.js'), 'utf8')).toMatch(/^self\.__ARRIBO_BUILD__=\{.*\};\n\/\*worker\*\/$/s);
    expect(info.cache).toMatch(/^arribo-mataro-cache-v300-[0-9a-f]{8}$/);
    expect(info.core).toContain('/index.html');
    expect(info.optional).toEqual(expect.arrayContaining(['/fonts.html', '/assets/fonts-a.js']));
    expect([...info.core, ...info.optional]).not.toContain('/assets/en-common-b.js');
    expect(info.locales.en!.common).toEqual(['/assets/en-common-b.js']);
    // Every file the worker will cache exists.
    for (const url of [...info.core, ...info.optional]) expect([url, existsSync(join(out, url.split('?')[0]!))]).toEqual([url, true]);
    expect(buildPublic(join(tmp, 'again'), { webDir, buildWeb: false }).info.cache).toBe(info.cache);
  }, 60000);

  it('refuses to build over the sources', () => {
    expect(() => buildPublic(join(root, 'web'), { buildWeb: false })).toThrow(/refusing/);
    expect(() => buildPublic(webDir, { webDir: join(webDir, 'inner'), buildWeb: false })).toThrow(/refusing/);
    expect(() => buildPublic(join(webDir, 'x'), { webDir, buildWeb: false })).toThrow(/refusing/);
    const other = join(tmp, 'other');
    mkdirSync(other);
    writeFileSync(join(other, 'mine.txt'), 'x');
    expect(() => buildPublic(other, { webDir, buildWeb: false })).toThrow(/other files/);
  });
});
