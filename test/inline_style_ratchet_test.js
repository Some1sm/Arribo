/**
 * test/inline_style_ratchet_test.js
 *
 * Automated regression ratchet enforcing the inline-style migration contract:
 *  1. Zero inline `style` attributes in public/*.html.
 *  2. Zero static inline `style` attributes in public/js/**\/*.js.
 *  3. Zero mixed static+dynamic inline `style` attributes in public/js/**\/*.js
 *     (static layout/typography declarations must live in CSS classes).
 *  4. Only explicitly allowlisted files may emit runtime-driven dynamic inline
 *     styles (brand colors, widths, transforms, CSS custom properties), and
 *     their per-file counts may only go down.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.join(__dirname, '..');
const PUBLIC_DIR = path.join(ROOT, 'public');
const JS_DIR = path.join(PUBLIC_DIR, 'js');

const ok = msg => console.log(`  ✓ ${msg}`);

// Per-file ceiling for runtime-driven dynamic inline style="..." attributes.
// Lower these numbers whenever a dynamic style is simplified or removed.
const DYNAMIC_STYLE_ALLOWLIST = {
  'public/js/features/map/map-stops.js': 8,
  'public/js/features/map/map-vehicles.js': 12,
  'public/js/features/map/network-core.js': 1,
  'public/js/features/map/network-vehicles.js': 1,
  'public/js/features/stops/stopFeatures.js': 2,
  'public/js/screens/main/landing-favorites.js': 1,
  'public/js/screens/main/landing-search.js': 3,
  'public/js/screens/main/planner-modal.js': 1,
  'public/js/screens/main/stops-schematic.js': 8,
  'public/js/screens/observatori/obs-drilldown.js': 2,
  'public/js/screens/observatori/obs-health.js': 1,
  'public/js/screens/observatori/obs-heatmap.js': 4,
  'public/js/screens/observatori/obs-incidents.js': 3,
  'public/js/screens/observatori/obs-report-render.js': 4,
  'public/js/screens/observatori/obs-report.js': 7,
  'public/js/screens/observatori/obs-termometre.js': 2,
  'public/js/screens/planner/planner-guide.js': 1,
  'public/js/screens/planner/planner-results.js': 1
};

// Static layout/typography CSS properties that must never be mixed into a
// dynamic inline style attribute alongside interpolated values.
const FORBIDDEN_MIXED_STATIC_PROPS = [
  /(?:^|;)\s*display\s*:/i,
  /(?:^|;)\s*padding(?:-(?:top|right|bottom|left))?\s*:/i,
  /(?:^|;)\s*margin(?:-(?:top|right|bottom|left))?\s*:/i,
  /(?:^|;)\s*font-size\s*:/i,
  /(?:^|;)\s*border-radius\s*:/i,
  /(?:^|;)\s*flex(?:-(?:direction|wrap|grow|shrink|basis))?\s*:/i,
  /(?:^|;)\s*gap\s*:/i,
  /(?:^|;)\s*align-items\s*:/i,
  /(?:^|;)\s*justify-content\s*:/i,
  /(?:^|;)\s*text-align\s*:/i,
  /(?:^|;)\s*white-space\s*:/i,
  /(?:^|;)\s*cursor\s*:/i,
  /(?:^|;)\s*line-height\s*:/i,
  /(?:^|;)\s*text-decoration\s*:/i
];

function walkJs(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walkJs(full));
    else if (entry.isFile() && entry.name.endsWith('.js')) out.push(full);
  }
  return out.sort();
}

function stripTemplateExpressions(str) {
  // Replace ${...} interpolations so static-property regexes only inspect
  // literal CSS declarations outside dynamic expressions.
  let out = '';
  let i = 0;
  while (i < str.length) {
    if (str[i] === '$' && str[i + 1] === '{') {
      let depth = 1;
      i += 2;
      while (i < str.length && depth > 0) {
        if (str[i] === '{') depth++;
        else if (str[i] === '}') depth--;
        i++;
      }
      out += '__EXPR__';
    } else {
      out += str[i++];
    }
  }
  return out;
}

console.log('🧪 Testing inline-style migration ratchet...');

// 1. Zero inline style attributes in public/*.html
{
  const htmlFiles = fs.readdirSync(PUBLIC_DIR)
    .filter(name => name.endsWith('.html'))
    .sort();
  assert.ok(htmlFiles.length >= 4, `expected at least 4 HTML files in public/, found ${htmlFiles.length}`);

  // /dades is built from web/, so its shell is checked there.
  const shells = [
    ...htmlFiles.map(name => [`public/${name}`, path.join(PUBLIC_DIR, name)]),
    ['web/dades.html', path.join(PUBLIC_DIR, '..', 'web', 'dades.html')]
  ];

  const htmlViolations = [];
  for (const [name, file] of shells) {
    const content = fs.readFileSync(file, 'utf8');
    const lines = content.split(/\r?\n/);
    lines.forEach((line, idx) => {
      const matches = line.match(/\sstyle\s*=\s*(?:"[^"]*"|'[^']*')/gi) || [];
      for (const m of matches) {
        htmlViolations.push(`${name}:${idx + 1}: ${m.trim()}`);
      }
    });
  }
  assert.deepEqual(
    htmlViolations,
    [],
    `Found inline style attributes in the HTML shells:\n${htmlViolations.join('\n')}`
  );
  ok(`0 inline style attributes across ${shells.length} HTML shells`);
}

// 2. Scan public/js/**/*.js for static, mixed, or unallowlisted inline styles
{
  const jsFiles = walkJs(JS_DIR);
  const staticViolations = [];
  const mixedViolations = [];
  const countsByFile = {};

  for (const fullPath of jsFiles) {
    const rel = path.relative(ROOT, fullPath).replace(/\\/g, '/');
    const content = fs.readFileSync(fullPath, 'utf8');
    const lines = content.split(/\r?\n/);

    lines.forEach((line, idx) => {
      // Match HTML attribute style="..." or style='...' (requires preceding whitespace,
      // excluding JS default parameters like `style = ''`).
      const matches = line.matchAll(/\sstyle=("([^"]*)"|'([^']*)')/g);
      for (const m of matches) {
        const value = m[2] !== undefined ? m[2] : m[3];
        const loc = `${rel}:${idx + 1}`;

        if (!value.includes('${')) {
          staticViolations.push(`${loc}: style="${value}"`);
          continue;
        }

        const literalOnly = stripTemplateExpressions(value);
        for (const propRe of FORBIDDEN_MIXED_STATIC_PROPS) {
          if (propRe.test(literalOnly)) {
            mixedViolations.push(`${loc}: style="${value}" (matched ${propRe})`);
            break;
          }
        }

        countsByFile[rel] = (countsByFile[rel] || 0) + 1;
      }
    });
  }

  assert.deepEqual(
    staticViolations,
    [],
    `Found static inline style attributes in public/js/:\n${staticViolations.join('\n')}`
  );
  ok('0 static inline style attributes in public/js/**/*.js');

  assert.deepEqual(
    mixedViolations,
    [],
    `Found mixed static+dynamic inline style attributes in public/js/:\n${mixedViolations.join('\n')}`
  );
  ok('0 mixed static+dynamic inline style attributes in public/js/**/*.js');

  // Verify every file with dynamic inline styles is allowlisted and within ceiling
  const ceilingViolations = [];
  let totalDynamic = 0;
  for (const [rel, count] of Object.entries(countsByFile).sort()) {
    totalDynamic += count;
    const allowed = DYNAMIC_STYLE_ALLOWLIST[rel];
    if (allowed === undefined) {
      ceilingViolations.push(`${rel}: ${count} dynamic inline style(s) found, but file is not in DYNAMIC_STYLE_ALLOWLIST`);
    } else if (count > allowed) {
      ceilingViolations.push(`${rel}: ${count} dynamic inline style(s) exceeds ceiling ${allowed}`);
    }
  }
  assert.deepEqual(
    ceilingViolations,
    [],
    `Dynamic inline-style allowlist violations:\n${ceilingViolations.join('\n')}`
  );
  ok(`all ${totalDynamic} dynamic inline styles are within per-file allowlist ceilings (${Object.keys(countsByFile).length} files)`);
}

console.log('🎉 ALL INLINE-STYLE RATCHET ASSERTIONS PASSED!');
