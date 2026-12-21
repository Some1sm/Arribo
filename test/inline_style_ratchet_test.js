/**
 * test/inline_style_ratchet_test.js
 *
 * Automated regression ratchet enforcing the inline-style migration contract:
 *  1. Zero inline `style` attributes in public/*.html.
 *  2. Zero static inline `style` attributes in public/js/**\/*.js.
 *  3. Zero mixed static+dynamic inline `style` attributes in public/js/**\/*.js
 *     (static layout/typography declarations must live in CSS classes, including
 *     static CSS strings embedded inside `${...}` template expressions).
 *  4. Only explicitly allowlisted files may emit runtime-driven dynamic inline
 *     styles (brand colors, widths, transforms, CSS custom properties), and
 *     their per-file counts may only go down.
 *  5. Only explicitly allowlisted files may write static imperative
 *     `el.style.<prop>` assignments, and their per-file counts may only go down.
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
  'public/js/features/map/map-vehicles.js': 10,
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

// Per-file ceiling for legacy static imperative `el.style.<prop> = ...` writes.
// Lower or remove entries whenever a file is migrated to CSS classes or `.hidden`.
const IMPERATIVE_STYLE_ALLOWLIST = {
  'public/js/features/map/map-core.js': 4,
  'public/js/features/map/map-stops.js': 2,
  'public/js/features/map/network-core.js': 2,
  'public/js/features/stops/stopFeatures.js': 4,
  'public/js/screens/main/app-core.js': 1,
  'public/js/screens/main/departures.js': 2,
  'public/js/screens/main/fleet-realtime.js': 2,
  'public/js/screens/main/landing-favorites.js': 2,
  'public/js/screens/main/landing-search.js': 4,
  'public/js/screens/main/line-status.js': 2,
  'public/js/screens/main/network-controls.js': 1,
  'public/js/screens/main/network-lifecycle.js': 7,
  'public/js/screens/main/telemetry-timeline.js': 4,
  'public/js/screens/observatori/obs-drilldown.js': 3,
  'public/js/screens/observatori/obs-gps-gaps.js': 4,
  'public/js/screens/observatori/obs-heatmap.js': 4,
  'public/js/screens/observatori/obs-incidents.js': 5,
  'public/js/screens/observatori/obs-monthly.js': 5,
  'public/js/screens/observatori/obs-report.js': 5,
  'public/js/screens/observatori/obs-termometre.js': 5,
  'public/js/screens/planner/planner-bindings.js': 4,
  'public/js/screens/planner/planner-core.js': 9,
  'public/js/screens/planner/planner-form.js': 5,
  'public/js/shared/clipboard.js': 3,
  'public/js/shared/combobox.js': 2,
  'public/js/shared/pwa.js': 3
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

const STATIC_STR_PATTERN = `(?:'(?:\\\\.|[^'\\\\])*'|"(?:\\\\.|[^"\\\\])*"|\`(?:\\\\.|[^\`$\\\\]|\\$(?!\\{))*\`)`;
const STATIC_RHS_RE = new RegExp(`^${STATIC_STR_PATTERN}$`);
const STATIC_TERNARY_RE = new RegExp(`^[^;]+\\?\\s*${STATIC_STR_PATTERN}\\s*:\\s*${STATIC_STR_PATTERN}$`);

function walkJs(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walkJs(full));
    else if (entry.isFile() && entry.name.endsWith('.js')) out.push(full);
  }
  return out.sort();
}

function extractStaticLiteralsFromExpr(expr) {
  const literals = [];
  let i = 0;
  while (i < expr.length) {
    const ch = expr[i];
    if (ch === "'" || ch === '"') {
      const quote = ch;
      i++;
      let buf = '';
      while (i < expr.length && expr[i] !== quote) {
        if (expr[i] === '\\' && i + 1 < expr.length) {
          buf += expr[i + 1];
          i += 2;
        } else {
          buf += expr[i++];
        }
      }
      if (i < expr.length) i++;
      if (buf.trim()) literals.push(buf);
    } else if (ch === '`') {
      i++;
      let buf = '';
      while (i < expr.length && expr[i] !== '`') {
        if (expr[i] === '\\' && i + 1 < expr.length) {
          buf += expr[i + 1];
          i += 2;
        } else if (expr[i] === '$' && expr[i + 1] === '{') {
          let depth = 1;
          i += 2;
          const start = i;
          while (i < expr.length && depth > 0) {
            if (expr[i] === '{') depth++;
            else if (expr[i] === '}') depth--;
            i++;
          }
          literals.push(...extractStaticLiteralsFromExpr(expr.slice(start, i - 1)));
          buf += '__EXPR__';
        } else {
          buf += expr[i++];
        }
      }
      if (i < expr.length) i++;
      if (buf.trim()) literals.push(buf);
    } else {
      i++;
    }
  }
  return literals;
}

function stripTemplateExpressions(str) {
  // Replace ${...} interpolations with __EXPR__, while preserving any static
  // string/template literals inside ${...} so forbidden static CSS declarations
  // such as `${isSelected ? '' : 'display:none;'}` are still inspected.
  let out = '';
  let i = 0;
  while (i < str.length) {
    if (str[i] === '$' && str[i + 1] === '{') {
      let depth = 1;
      i += 2;
      const start = i;
      while (i < str.length && depth > 0) {
        if (str[i] === '{') depth++;
        else if (str[i] === '}') depth--;
        i++;
      }
      const expr = str.slice(start, i - 1);
      const staticLiterals = extractStaticLiteralsFromExpr(expr);
      out += staticLiterals.length ? `__EXPR__;${staticLiterals.join(';')};__EXPR__` : '__EXPR__';
    } else {
      out += str[i++];
    }
  }
  return out;
}

function stripJsComments(code) {
  let out = '';
  let i = 0;
  let state = 'code';
  let quote = '';
  while (i < code.length) {
    const ch = code[i];
    const next = code[i + 1];
    if (state === 'code') {
      if (ch === '/' && next === '/') {
        state = 'lineComment';
        i += 2;
      } else if (ch === '/' && next === '*') {
        state = 'blockComment';
        i += 2;
      } else if (ch === '"' || ch === "'" || ch === '`') {
        state = 'string';
        quote = ch;
        out += ch;
        i++;
      } else {
        out += ch;
        i++;
      }
    } else if (state === 'lineComment') {
      if (ch === '\n') {
        state = 'code';
        out += '\n';
      }
      i++;
    } else if (state === 'blockComment') {
      if (ch === '*' && next === '/') {
        state = 'code';
        i += 2;
      } else {
        if (ch === '\n') out += '\n';
        i++;
      }
    } else if (state === 'string') {
      out += ch;
      if (ch === '\\' && i + 1 < code.length) {
        out += code[i + 1];
        i += 2;
      } else if (ch === quote) {
        state = 'code';
        i++;
      } else {
        i++;
      }
    }
  }
  return out;
}

function isStaticStyleRhs(rhs) {
  const trimmed = rhs.trim().replace(/[;,}\]]+$/, '').trim();
  return STATIC_RHS_RE.test(trimmed) || STATIC_TERNARY_RE.test(trimmed);
}

function scanJsTemplateStyles(rel, content) {
  const staticViolations = [];
  const mixedViolations = [];
  let dynamicCount = 0;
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

      const inspectable = stripTemplateExpressions(value);
      for (const propRe of FORBIDDEN_MIXED_STATIC_PROPS) {
        if (propRe.test(inspectable)) {
          mixedViolations.push(`${loc}: style="${value}" (matched ${propRe})`);
          break;
        }
      }

      dynamicCount++;
    }
  });

  return { staticViolations, mixedViolations, dynamicCount };
}

function scanImperativeStaticStyles(rel, content) {
  const hits = [];
  const cleaned = stripJsComments(content);
  const lines = cleaned.split(/\r?\n/);

  lines.forEach((line, idx) => {
    const re = /\.style\.([a-zA-Z_$][a-zA-Z0-9_$]*)\s*=(?!=)\s*([^;]+)/g;
    let m;
    while ((m = re.exec(line)) !== null) {
      const prop = m[1];
      const rhs = m[2].trim();
      if (isStaticStyleRhs(rhs)) {
        hits.push(`${rel}:${idx + 1}: .style.${prop} = ${rhs}`);
      }
    }
  });

  return hits;
}

console.log('🧪 Testing inline-style migration ratchet...');

// 0. Self-tests for scanner fixtures (template ${...} bypass & imperative static writes)
{
  const tplBypass = scanJsTemplateStyles(
    'fixture/bypass.js',
    'const html = `<div class="ring" style="${isSelected ? \'\' : \'display:none;\'}"></div>`;'
  );
  assert.equal(tplBypass.mixedViolations.length, 1, 'must catch display:none inside ${...} template style expression');

  const nestedTplBypass = scanJsTemplateStyles(
    'fixture/nested.js',
    'const html = `<div style="color:${c}; ${pad ? `padding: 4px;` : \'\'}"></div>`;'
  );
  assert.equal(nestedTplBypass.mixedViolations.length, 1, 'must catch static CSS inside nested template literals');

  const legitDynamicTpl = scanJsTemplateStyles(
    'fixture/dynamic.js',
    'const html = `<div style="background:${isGhost ? \'rgba(15,23,42,0.88)\' : pinBg}; transform:rotate(${deg}deg);"></div>`;'
  );
  assert.equal(legitDynamicTpl.staticViolations.length, 0);
  assert.equal(legitDynamicTpl.mixedViolations.length, 0);
  assert.equal(legitDynamicTpl.dynamicCount, 1);

  const staticImp = scanImperativeStaticStyles(
    'fixture/unallowlisted.js',
    [
      "el.style.display = 'none';",
      "el.style.display = show ? 'flex' : 'none';",
      "el.style.transform = 'scale(2.2)';",
      "if (el.style.display === 'flex') return;",
      '// el.style.display = "none";',
      "el.style.setProperty('--stop-color', color);",
      'cone.style.transform = `rotate(${angle}deg)`;',
      'bar.style.width = `${pct}%`;',
      'pin.style.background = pinBg;'
    ].join('\n')
  );
  assert.equal(staticImp.length, 3, 'must flag static imperative style writes while allowing dynamic writes, setProperty, comparisons, and comments');
  ok('scanner self-tests catch template ${...} static CSS bypasses and static imperative el.style.* writes');
}

// 1. Zero inline style attributes in public/*.html
{
  const htmlFiles = fs.readdirSync(PUBLIC_DIR)
    .filter(name => name.endsWith('.html'))
    .sort();
  assert.ok(htmlFiles.length >= 5, `expected at least 5 HTML files in public/, found ${htmlFiles.length}`);

  const htmlViolations = [];
  for (const name of htmlFiles) {
    const content = fs.readFileSync(path.join(PUBLIC_DIR, name), 'utf8');
    const lines = content.split(/\r?\n/);
    lines.forEach((line, idx) => {
      const matches = line.match(/\sstyle\s*=\s*(?:"[^"]*"|'[^']*')/gi) || [];
      for (const m of matches) {
        htmlViolations.push(`public/${name}:${idx + 1}: ${m.trim()}`);
      }
    });
  }
  assert.deepEqual(
    htmlViolations,
    [],
    `Found inline style attributes in public/*.html:\n${htmlViolations.join('\n')}`
  );
  ok(`0 inline style attributes across ${htmlFiles.length} public/*.html files`);
}

// 2. Scan public/js/**/*.js for static, mixed, unallowlisted inline styles, and imperative static writes
{
  const jsFiles = walkJs(JS_DIR);
  const staticViolations = [];
  const mixedViolations = [];
  const countsByFile = {};
  const imperativeByFile = {};

  for (const fullPath of jsFiles) {
    const rel = path.relative(ROOT, fullPath).replace(/\\/g, '/');
    const content = fs.readFileSync(fullPath, 'utf8');

    const tpl = scanJsTemplateStyles(rel, content);
    staticViolations.push(...tpl.staticViolations);
    mixedViolations.push(...tpl.mixedViolations);
    if (tpl.dynamicCount > 0) countsByFile[rel] = tpl.dynamicCount;

    const impHits = scanImperativeStaticStyles(rel, content);
    if (impHits.length > 0) imperativeByFile[rel] = impHits;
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

  // Verify every file with static imperative el.style.* writes is allowlisted and within ceiling
  const imperativeViolations = [];
  let totalImperative = 0;
  for (const [rel, hits] of Object.entries(imperativeByFile).sort()) {
    const count = hits.length;
    totalImperative += count;
    const allowed = IMPERATIVE_STYLE_ALLOWLIST[rel];
    if (allowed === undefined) {
      imperativeViolations.push(`${rel}: ${count} static imperative el.style.* write(s) found, but file is not in IMPERATIVE_STYLE_ALLOWLIST:\n  ${hits.join('\n  ')}`);
    } else if (count > allowed) {
      imperativeViolations.push(`${rel}: ${count} static imperative el.style.* write(s) exceeds ceiling ${allowed}:\n  ${hits.join('\n  ')}`);
    }
  }
  assert.deepEqual(
    imperativeViolations,
    [],
    `Imperative static inline-style allowlist violations:\n${imperativeViolations.join('\n')}`
  );
  ok(`all ${totalImperative} legacy static imperative el.style.* writes are within per-file allowlist ceilings (${Object.keys(imperativeByFile).length} files)`);
}

console.log('🎉 ALL INLINE-STYLE RATCHET ASSERTIONS PASSED!');
