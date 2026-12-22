/**
 * test/inline_style_ratchet_test.js
 *
 * Styles belong in CSS classes; the style attribute is for values known only at run time:
 *  1. No style attribute in web/*.html, and no constant one in web/src/.
 *  2. No fixed layout or typography mixed into a run-time style.
 *  3. The number of run-time styles may only go down.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const WEB = path.join(__dirname, '..', 'web');
const ok = msg => console.log(`  ✓ ${msg}`);

/** Lower it whenever a run-time style is removed. */
const MAX_DYNAMIC = 999;

const LAYOUT = 'display|padding(?:-(?:top|right|bottom|left))?|margin(?:-(?:top|right|bottom|left))?|font-size|border-radius|flex(?:-(?:direction|wrap|grow|shrink|basis))?|gap|align-items|justify-content|text-align|white-space|cursor|line-height|text-decoration';
/** In HTML text: `padding: 4px` next to `${...}`. */
const FIXED_IN_TEXT = new RegExp(`(?:^|;)\\s*(?:${LAYOUT})\\s*:(?!\\s*__EXPR__)`, 'i');
/** In a Solid style object: `padding: '4px'`, but not `display: open() ? 'flex' : 'none'`. */
const FIXED_IN_OBJECT = new RegExp(`(?:^|[{,])\\s*'?(?:${LAYOUT})'?\\s*:\\s*(?:'[^']*'|"[^"]*"|\\d+)\\s*(?=[,}]|$)`, 'i');

/** The text between the brace at `open` and its partner. */
function balanced(text, open) {
  let depth = 0;
  for (let i = open; i < text.length; i++) {
    if (text[i] === '{') depth++;
    else if (text[i] === '}' && --depth === 0) return text.slice(open + 1, i);
  }
  return text.slice(open + 1);
}

function withoutExpressions(text) {
  let out = '';
  for (let i = 0; i < text.length; i++) {
    if (text[i] === '$' && text[i + 1] === '{') {
      i += balanced(text, i + 1).length + 2;
      out += '__EXPR__';
    } else out += text[i];
  }
  return out;
}

/** Every style attribute of a source text, as { value, problem }. */
function styles(source) {
  const found = [];
  for (const m of source.matchAll(/\sstyle=(["'{])/g)) {
    const start = m.index + m[0].length - 1;
    if (m[1] === '{') {
      const value = balanced(source, start).trim();
      const object = /^(?:[^{}]*\?\s*)?\{/.test(value);
      found.push({ value, problem: object && FIXED_IN_OBJECT.test(value) && !/\?\s*\{/.test(value) ? 'fixed layout' : /^(["'`])[^$]*\1$/.test(value) ? 'constant' : null });
      continue;
    }
    const plain = withoutExpressions(source.slice(start + 1));
    const value = plain.slice(0, plain.indexOf(m[1]));
    found.push({ value, problem: !value.includes('__EXPR__') ? 'constant' : FIXED_IN_TEXT.test(value) ? 'fixed layout' : null });
  }
  return found;
}

console.log('🧪 Testing inline styles...');

assert.deepEqual(styles('<b style="color:red">').map(s => s.problem), ['constant']);
assert.deepEqual(styles('<b style="padding:4px;color:${c}">').map(s => s.problem), ['fixed layout']);
assert.deepEqual(styles('<b style="color:${c ? "a" : `b`};">').map(s => s.problem), [null]);
assert.deepEqual(styles("<b style={{ padding: '4px', color: c() }}>").map(s => s.problem), ['fixed layout']);
assert.deepEqual(styles("<b style={{ display: open() ? 'flex' : 'none' }}>").map(s => s.problem), [null]);
assert.deepEqual(styles("<b style={open() ? { display: 'block' } : undefined}>").map(s => s.problem), [null]);
ok('the scanner tells constant, mixed and run-time styles apart');

const pages = fs.readdirSync(WEB).filter(f => f.endsWith('.html'));
assert.equal(pages.length, 5);
for (const page of pages) {
  assert.deepEqual(styles(fs.readFileSync(path.join(WEB, page), 'utf8')), [], `web/${page} has style attributes`);
}
ok(`no style attribute in ${pages.length} pages`);

const src = path.join(WEB, 'src');
const problems = [];
let dynamic = 0;
for (const file of fs.readdirSync(src, { recursive: true }).filter(f => /\.tsx?$/.test(f)).sort()) {
  for (const { value, problem } of styles(fs.readFileSync(path.join(src, file), 'utf8'))) {
    if (problem) problems.push(`web/src/${file}: ${problem}: ${value}`);
    else dynamic++;
  }
}
assert.deepEqual(problems, []);
ok('every style in web/src/ depends on run-time values');
assert.ok(dynamic <= MAX_DYNAMIC, `${dynamic} run-time styles, ceiling ${MAX_DYNAMIC}: use a class`);
ok(`${dynamic} run-time styles (ceiling ${MAX_DYNAMIC})`);

console.log('🎉 ALL INLINE-STYLE ASSERTIONS PASSED!');
