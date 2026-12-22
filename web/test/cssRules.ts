/** Reads the bundled stylesheets of web/src/styles and finds rules in them. */
import { createRequire } from 'node:module';
import { resolve } from 'node:path';
import { expect } from 'vitest';

const { bundleCss } = createRequire(import.meta.url)('../../scripts/lib/css_bundle.js') as { bundleCss: (file: string) => string };

/** One or more entry stylesheets, imports inlined, comments removed. */
export const bundled = (...entries: string[]) => entries
  .map((entry) => bundleCss(resolve(import.meta.dirname, '../src/styles', `${entry}.css`)))
  .join('\n').replace(/\r\n/g, '\n').replace(/\/\*[\s\S]*?\*\//g, '');

const escape = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\s+/g, '\\s+');

/** Every `@media <query>` block of that query, joined. */
export function media(css: string, query: string): string {
  const blocks: string[] = [];
  const head = `@media ${query} {`;
  for (let at = css.indexOf(head); at >= 0; at = css.indexOf(head, at + 1)) {
    let depth = 0;
    for (let i = css.indexOf('{', at); i < css.length; i += 1) {
      if (css[i] === '{') depth += 1;
      else if (css[i] === '}' && (depth -= 1) === 0) {
        blocks.push(css.slice(at, i + 1));
        break;
      }
    }
  }
  expect(blocks.length, `@media ${query}`).toBeGreaterThan(0);
  return blocks.join('\n');
}

/** The declarations of every rule whose selector list is exactly `selector`; '' when there is none. */
export function declarations(css: string, selector: string): string {
  const found = css.matchAll(new RegExp(`(?<=^|[{}])\\s*${escape(selector)}\\s*\\{([^{}]*)\\}`, 'gm'));
  return [...found].map((match) => match[1]).join('\n');
}

/** Checks that the rule for `selector` declares each of `wanted`, e.g. 'overflow-x: hidden'. */
export function declares(css: string, selector: string, ...wanted: string[]): void {
  const body = declarations(css, selector);
  expect(body, `rule ${selector}`).not.toBe('');
  for (const item of wanted) expect(body, `${selector} { ${item} }`).toMatch(new RegExp(`(?<![\\w-])${escape(item)}`));
}
