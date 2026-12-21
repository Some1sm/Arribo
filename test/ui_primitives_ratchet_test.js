/**
 * test/ui_primitives_ratchet_test.js
 *
 * Unit tests and automated regression ratchets for shared UI primitives
 * (`public/js/shared/ui.js` exposed as `TransitUtils.icon` and `TransitUtils.lineBadge`):
 *  1. Unit tests covering escaping, variants, catalog/mataro modes, WCAG contrast ink,
 *     color sanitization/fallbacks, <button> tag, rotate, ARIA attributes, and unknown icons.
 *  2. Zero inline `<svg` tags in `public/js/**\/*.js` outside `public/js/shared/ui.js`
 *     and the 3 explicitly allowlisted data-visualization SVGs.
 *  3. Zero ad-hoc inline-styled color badges (`style="...background:..."`) in `public/js/**\/*.js`.
 *  4. Zero duplicate contrast wrappers or global bus/train SVG constants.
 *  5. Self-test verifying the ratchet detectors catch synthetic violations.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const fl = require('./helpers/frontendLoader.cjs');

const ROOT = path.join(__dirname, '..');
const JS_DIR = path.join(ROOT, 'public', 'js');

const ok = msg => console.log(`  ✓ ${msg}`);

// Standalone data-visualization SVGs intentionally kept out of shared/ui.js.
const DATAVIZ_SVG_ALLOWLIST = {
  'public/js/screens/observatori/obs-adapters.js': 1,
  'public/js/screens/observatori/obs-termometre.js': 1,
  'public/js/screens/observatori/operators.js': 1
};

const ADHOC_BADGE_RE = /<(?:span|button)\b[^>]*class="[^"]*(?:badge|pill|chip|tag|line-code)[^"]*"[^>]*style="[^"]*background(?:-color)?\s*:/gi;
const DUPLICATE_SYMBOL_RE = /\b(?:CANONICAL_BUS_ICON_INNER_SVG|CANONICAL_BUS_ICON_SVG|TRAIN_ICON_INNER_SVG)\b|function\s+getContrastColor\b|(?:const|let|var|function)\s+chipInk\b/g;

function walkJs(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walkJs(full));
    else if (entry.isFile() && entry.name.endsWith('.js')) out.push(full);
  }
  return out.sort();
}

function findSvgViolations(relPath, content) {
  if (relPath === 'public/js/shared/ui.js') return [];
  const matches = content.match(/<svg\b/gi) || [];
  const ceiling = Object.prototype.hasOwnProperty.call(DATAVIZ_SVG_ALLOWLIST, relPath)
    ? DATAVIZ_SVG_ALLOWLIST[relPath]
    : 0;
  if (matches.length <= ceiling) return [];
  return [`${relPath}: found ${matches.length} <svg> tag(s) (ceiling: ${ceiling})`];
}

function findAdHocBadgeViolations(relPath, content) {
  const matches = content.match(ADHOC_BADGE_RE) || [];
  return matches.map(m => `${relPath}: ad-hoc inline-styled badge: ${m.slice(0, 96)}`);
}

function findDuplicateSymbolViolations(relPath, content) {
  const matches = content.match(DUPLICATE_SYMBOL_RE) || [];
  return matches.map(m => `${relPath}: forbidden duplicate helper/constant: ${m}`);
}

console.log('🧪 Testing shared UI primitives (icon & lineBadge) and regression ratchets...');

// 1. Unit tests for TransitUtils.icon() and TransitUtils.lineBadge()
{
  const ctx = fl.loadSharedUtils({ window: {} });
  const TU = ctx.window.TransitUtils;
  assert.equal(typeof TU.icon, 'function', 'TransitUtils.icon is exposed');
  assert.equal(typeof TU.lineBadge, 'function', 'TransitUtils.lineBadge is exposed');
  assert.equal(Object.isFrozen(TU), true, 'TransitUtils remains frozen');

  // 1a. Icon rendering across all canonical names
  const expectedIcons = [
    'bus', 'train', 'metro', 'tram',
    'chevron-right', 'chevron-left', 'chevron-down', 'arrow-right', 'circle-arrow-left',
    'repeat', 'clock', 'copy', 'map-folded', 'navigation-arrow', 'navigation-pointer',
    'map-pin', 'speed', 'progress', 'share', 'link', 'refresh', 'zoom-in', 'printer', 'download'
  ];
  for (const name of expectedIcons) {
    const svg = TU.icon(name);
    assert.ok(svg.startsWith('<svg ') && svg.endsWith('</svg>'), `icon("${name}") renders an <svg>`);
    assert.ok(svg.includes('width="14" height="14"'), `icon("${name}") defaults to 14x14`);
    assert.ok(svg.includes('aria-hidden="true"'), `icon("${name}") defaults to aria-hidden="true"`);
  }

  // 1b. Icon options, rotation, ARIA label, attrs, and XSS escaping
  const customIcon = TU.icon('chevron-down', {
    size: 16,
    strokeWidth: 2.5,
    className: 'my-icon "bad"',
    rotate: 90,
    ariaLabel: 'Expand <section>',
    attrs: { 'data-test': 'a"b', 'bad key!': 'ignored', 'data-flag': true, 'data-skip': false }
  });
  assert.ok(customIcon.includes('width="16" height="16"'));
  assert.ok(customIcon.includes('stroke-width="2.5"'));
  assert.ok(customIcon.includes('class="my-icon &quot;bad&quot;"'));
  assert.ok(customIcon.includes('style="transform: rotate(90deg);"'));
  assert.ok(customIcon.includes('role="img" aria-label="Expand &lt;section&gt;"'));
  assert.ok(!customIcon.includes('aria-hidden="true"'));
  assert.ok(customIcon.includes('data-test="a&quot;b"'));
  assert.ok(customIcon.includes(' data-flag'));
  assert.ok(!customIcon.includes('bad key'));
  assert.ok(!customIcon.includes('data-skip'));

  // 1c. Unknown or non-string icon names return empty string
  assert.equal(TU.icon('nonexistent-icon'), '');
  assert.equal(TU.icon(null), '');
  assert.equal(TU.icon(123), '');
  ok('TransitUtils.icon() covers all 24 icons, options, ARIA modes, escaping, and unknown names');

  // 1d. lineBadge: dynamic hex colors & WCAG contrast ink
  const darkBg = TU.lineBadge({ code: 'L1', color: '#804000' });
  assert.equal(darkBg, '<span class="line-badge" style="--line-color:#804000;--line-ink:#ffffff;">L1</span>');

  const lightBg = TU.lineBadge({ code: 'L5', color: '#febf01' });
  assert.equal(lightBg, '<span class="line-badge" style="--line-color:#febf01;--line-ink:#111315;">L5</span>');

  const greenBg = TU.lineBadge({ code: 'L2', color: '#00ea00' });
  assert.ok(greenBg.includes('--line-ink:#111315;'), 'bright green gets dark ink');

  const cyanBg = TU.lineBadge({ code: 'L8', color: '#80ffff' });
  assert.ok(cyanBg.includes('--line-ink:#111315;'), 'cyan gets dark ink');

  // Passing vs failing explicit textColor
  const passingInk = TU.lineBadge({ code: 'R1', color: '#1d4ed8', textColor: '#ffffff' });
  assert.ok(passingInk.includes('--line-ink:#ffffff;'));
  const failingInk = TU.lineBadge({ code: 'L5', color: '#febf01', textColor: '#ffffff' });
  assert.ok(failingInk.includes('--line-ink:#111315;'), 'failing white-on-yellow textColor is overridden');

  // 1e. lineBadge: sanitization & fallback
  const sanitizedFallback = TU.lineBadge({
    code: 'X1',
    color: 'javascript:alert(1)',
    fallbackColor: '#009485'
  });
  assert.equal(sanitizedFallback, '<span class="line-badge" style="--line-color:#009485;--line-ink:#111315;">X1</span>');

  const sanitizedNoFallback = TU.lineBadge({ code: 'X2', color: 'red; position:fixed' });
  assert.equal(sanitizedNoFallback, '<span class="line-badge">X2</span>');

  // 1f. lineBadge: catalog modes (mataroLine & lineKey) emit zero inline style
  const mataroBadge = TU.lineBadge({ code: '1', mataroLine: 3, variant: 'compact' });
  assert.equal(mataroBadge, '<span class="line-badge line-badge--compact line-3">1</span>');

  const catalogBadge = TU.lineBadge({ code: 'R1', lineKey: 'rodalies:R1', variant: 'pill' });
  assert.equal(catalogBadge, '<span class="line-badge line-badge--pill" data-line="rodalies:R1">R1</span>');

  // 1g. lineBadge: <button> tag, variants, attrs, and XSS escaping
  const btnBadge = TU.lineBadge({
    tag: 'button',
    code: '<script>1</script>',
    color: '#009485',
    variant: 'mobile',
    className: 'extra "cls"',
    attrs: { 'data-line-id': 'L1"x', 'aria-label': 'Line <1>' }
  });
  assert.ok(btnBadge.startsWith('<button class="line-badge line-badge--mobile extra &quot;cls&quot;"'));
  assert.ok(btnBadge.includes(' type="button"'));
  assert.ok(btnBadge.includes('data-line-id="L1&quot;x"'));
  assert.ok(btnBadge.includes('aria-label="Line &lt;1&gt;"'));
  assert.ok(btnBadge.endsWith('>&lt;script&gt;1&lt;/script&gt;</button>'));
  ok('TransitUtils.lineBadge() covers hex colors, WCAG ink, sanitization, catalog modes, variants, buttons, and escaping');
}

// 2. Static ratchet across public/js/**/*.js
{
  const jsFiles = walkJs(JS_DIR);
  assert.ok(jsFiles.length >= 20, `expected >= 20 JS files under public/js/, found ${jsFiles.length}`);

  const svgViolations = [];
  const badgeViolations = [];
  const symbolViolations = [];

  for (const full of jsFiles) {
    const rel = path.relative(ROOT, full).replace(/\\/g, '/');
    const src = fs.readFileSync(full, 'utf8');
    svgViolations.push(...findSvgViolations(rel, src));
    badgeViolations.push(...findAdHocBadgeViolations(rel, src));
    symbolViolations.push(...findDuplicateSymbolViolations(rel, src));
  }

  assert.deepEqual(svgViolations, [], `Duplicate inline <svg> found:\n${svgViolations.join('\n')}`);
  assert.deepEqual(badgeViolations, [], `Ad-hoc inline-styled badge found:\n${badgeViolations.join('\n')}`);
  assert.deepEqual(symbolViolations, [], `Forbidden duplicate helper/constant found:\n${symbolViolations.join('\n')}`);
  ok(`all ${jsFiles.length} JS files pass inline <svg>, ad-hoc color badge, and duplicate-symbol ratchets`);
}

// 3. Self-test: prove ratchet detectors catch synthetic violations
{
  const fakeSvg = findSvgViolations('public/js/screens/main/example.js', 'const h = `<svg viewBox="0 0 24 24"><path d="M0 0"/></svg>`;');
  assert.equal(fakeSvg.length, 1, 'detector must flag duplicate inline <svg>');

  const fakeBadge = findAdHocBadgeViolations(
    'public/js/screens/main/example.js',
    'const h = `<span class="line-badge" style="background: #009485; color: #fff;">L1</span>`;'
  );
  assert.equal(fakeBadge.length, 1, 'detector must flag ad-hoc inline-styled badge');

  const fakeSymbol = findDuplicateSymbolViolations(
    'public/js/screens/main/example.js',
    'function getContrastColor(hex) { return "#fff"; }'
  );
  assert.equal(fakeSymbol.length, 1, 'detector must flag duplicate contrast wrapper');
  ok('ratchet self-test confirms synthetic inline <svg>, ad-hoc badge, and duplicate wrapper violations fail');
}

console.log('🎉 ALL SHARED UI PRIMITIVES & RATCHET ASSERTIONS PASSED!');
