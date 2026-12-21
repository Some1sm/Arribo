/**
 * test/design_system_test.js
 *
 * The Arribo! design system's foundation in public/css/{base,plan,dades}.css (UI_GUIDE.md).
 *  1. Every var(--name) the app uses without a fallback is defined. Undefined
 *     names painted nothing (the methodology card had no background).
 *  2. The pairs the system promises are legible: text-primary/secondary/muted
 *     on every surface, on-action on action, the brand and status colours as
 *     text on bg-surface, each line's ink on its colour: 4.5:1 or better, in
 *     both themes.
 *  3. One radius scale and one header-nav style (no per-destination hues).
 *  4. A ratchet: hard-coded colours outside the token blocks, light-theme
 *     overrides and inline style attributes may only go down. When a change
 *     removes some, lower the ceilings here in the same commit.
 */

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const read = f => fl.read(f).replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);
const cssFiles = ['public/css/base.css', 'public/css/index.css', 'public/css/plan.css', 'public/css/dades.css'];
const css = fl.readAllCss().replace(/\r\n/g, '\n');
const sources = [...fl.HTML_PAGE_FILES, ...fl.listJsFiles()];

const CEILING = { hex: 198, rgba: 250, lightRules: 17, inlineStyles: 61 };

console.log('🧪 Testing the design system foundation...');

// ── token blocks ──────────────────────────────────────────────────────
const block = (opener) => {
  const at = css.indexOf(opener);
  assert.ok(at >= 0, `missing ${opener}`);
  const end = css.indexOf('\n}\n', at);
  const vars = {};
  for (const m of css.slice(at, end).matchAll(/^\s*(--[a-z0-9-]+):\s*([^;]+);/gm)) vars[m[1]] = m[2].trim();
  return vars;
};
const dark = block(':root,\n[data-theme="dark"] {');
const light = block('[data-theme="light"] {');
const consts = block('/* Constants */\n:root {');
const resolve = (theme, value, depth = 0) => {
  const m = /^var\((--[a-z0-9-]+)\)$/.exec(value);
  if (!m || depth > 8) return value;
  const next = theme[m[1]] ?? consts[m[1]] ?? dark[m[1]];
  assert.ok(next, `unresolvable ${m[1]}`);
  return resolve(theme, next, depth + 1);
};
const tok = (theme, name) => resolve(theme, theme[name] ?? consts[name]);

// 1. No undefined custom properties.
{
  const defined = new Set([...css.matchAll(/(--[a-zA-Z0-9-]+)\s*:/g)].map(m => m[1]));
  const missing = {};
  for (const [f, text] of [...cssFiles.map(f => [f, fl.bundleCss(f).replace(/\r\n/g, '\n')]), ...sources.map(f => [f, read(f)])]) {
    for (const m of text.matchAll(/var\((--[a-zA-Z0-9-]+)\s*(,)?/g)) {
      if (!defined.has(m[1]) && !m[2]) missing[m[1]] = `${f}`;
    }
  }
  assert.deepEqual(missing, {}, 'every var() without a fallback is defined in public/css/*.css');
  ok('every var(--name) used without a fallback is defined');
}

// 2. Contrast.
{
  const hex = h => { const x = h.replace('#', ''); const f = x.length === 3 ? x.split('').map(c => c + c).join('') : x.slice(0, 6); return [0, 2, 4].map(i => parseInt(f.slice(i, i + 2), 16) / 255); };
  const parseRgba = s => {
    const m = /^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)$/.exec(s);
    assert.ok(m, `expected rgba() value, got ${s}`);
    return [Number(m[1]) / 255, Number(m[2]) / 255, Number(m[3]) / 255, m[4] === undefined ? 1 : Number(m[4])];
  };
  const composite = (fgRgba, bgRgb) => {
    const [r, g, b, a] = fgRgba;
    return [r * a + bgRgb[0] * (1 - a), g * a + bgRgb[1] * (1 - a), b * a + bgRgb[2] * (1 - a)];
  };
  const lumRgb = rgb => { const [r, g, b] = rgb.map(v => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)); return 0.2126 * r + 0.7152 * g + 0.0722 * b; };
  const ratioRgb = (a, b) => { const x = lumRgb(a); const y = lumRgb(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const ratio = (a, b) => ratioRgb(hex(a), hex(b));
  const pairs = [];
  const tintedPairs = [];
  const statusTints = [
    ['--brand', '--brand-tint'],
    ['--status-live', '--status-live-tint'],
    ['--status-estimated', '--status-estimated-tint'],
    ['--status-scheduled', '--status-scheduled-tint'],
    ['--status-regulating', '--status-regulating-tint'],
    ['--danger', '--danger-tint']
  ];
  for (const [name, theme] of [['dark', dark], ['light', light]]) {
    for (const fg of ['--text-primary', '--text-secondary', '--text-muted']) {
      for (const bg of ['--bg-main', '--bg-surface', '--bg-surface-elevated']) pairs.push([name, theme, fg, bg]);
    }
    pairs.push([name, theme, '--on-action', '--action'], [name, theme, '--on-action', '--action-hover']);
    for (const [fg, tint] of statusTints) {
      pairs.push([name, theme, fg, '--bg-surface'], [name, theme, fg, '--bg-surface-elevated']);
      tintedPairs.push([name, theme, fg, tint, '--bg-surface'], [name, theme, fg, tint, '--bg-surface-elevated']);
    }
  }
  for (const [name, theme, fg, bg] of pairs) {
    const r = ratio(tok(theme, fg), tok(theme, bg));
    assert.ok(r >= 4.5, `${name}: ${fg} on ${bg} is ${r.toFixed(2)}:1`);
  }
  for (const [name, theme, fg, tint, base] of tintedPairs) {
    const blended = composite(parseRgba(tok(theme, tint)), hex(tok(theme, base)));
    const r = ratioRgb(hex(tok(theme, fg)), blended);
    assert.ok(r >= 4.5, `${name}: ${fg} on ${tint} over ${base} is ${r.toFixed(2)}:1`);
  }
  for (let n = 1; n <= 8; n++) {
    const r = ratio(consts[`--on-line-${n}`], consts[`--line-${n}`]);
    assert.ok(r >= 4.5, `L${n} ink is ${r.toFixed(2)}:1`);
  }
  const nonTextPairs = [];
  for (const [name, theme] of [['dark', dark], ['light', light]]) {
    for (const fg of ['--border-control', '--focus-ring']) {
      for (const bg of ['--bg-main', '--bg-surface', '--bg-surface-elevated', '--bg-input']) {
        nonTextPairs.push([name, theme, fg, bg]);
      }
    }
  }
  for (const [name, theme, fg, bg] of nonTextPairs) {
    const r = ratio(tok(theme, fg), tok(theme, bg));
    assert.ok(r >= 3.0, `${name}: ${fg} on ${bg} is ${r.toFixed(2)}:1 (expected >= 3.0:1)`);
  }
  ok(`${pairs.length} solid pairs, ${tintedPairs.length} tinted pairs, 8 line inks (>=4.5:1), and ${nonTextPairs.length} non-text pairs (>=3:1) in both themes`);

  // 2b. Selector-level guards: secondary form controls use --border-control (SC 1.4.11)
  // and .stop-drilldown-line-badge pairs background + ink tokens without hardcoded foreground (SC 1.4.3 / F24).
  const cssNoComments = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const getRuleBodies = selector => {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const re = new RegExp(`(?:^|[}\\n])\\s*${escaped}\\s*\\{([^}]*)\\}`, 'g');
    return [...cssNoComments.matchAll(re)].map(m => m[1]);
  };
  const secondaryControls = [
    '.lang-select',
    '.sched-select',
    '.planner-native-input',
    '.monthly-report-month-input',
    '.dades-hourly-select'
  ];
  for (const sel of secondaryControls) {
    const bodies = getRuleBodies(sel);
    assert.ok(bodies.length > 0, `missing CSS rule for ${sel}`);
    const combined = bodies.join('\n');
    assert.match(combined, /border\s*:\s*1px\s+solid\s+var\(--border-control\)\s*;/, `${sel} must use border: 1px solid var(--border-control)`);
    assert.ok(!/border[^;]*var\(--border-(?:subtle|strong)/.test(combined), `${sel} must not use --border-subtle or --border-strong`);
    assert.ok(!/#[0-9a-fA-F]{3,8}\b/.test(combined), `${sel} must not carry legacy hex fallbacks`);
  }

  const badgeBodies = getRuleBodies('.stop-drilldown-line-badge');
  assert.ok(badgeBodies.length > 0, 'missing CSS rule for .stop-drilldown-line-badge');
  const badgeCss = badgeBodies.join('\n');
  assert.ok(!/(?:^|;)\s*color\s*:\s*(?:#[0-9a-fA-F]{3,8}\b|white\b)/i.test(badgeCss),
    '.stop-drilldown-line-badge must not hardcode a foreground color (WCAG F24)');
  assert.match(badgeCss, /background\s*:\s*var\(--line-color,\s*var\(--action\)\)\s*;/,
    '.stop-drilldown-line-badge must pair background with var(--line-color, var(--action))');
  assert.match(badgeCss, /color\s*:\s*var\(--line-ink,\s*var\(--on-action\)\)\s*;/,
    '.stop-drilldown-line-badge must pair color with var(--line-ink, var(--on-action))');

  const popupPillBodies = getRuleBodies('.map-popup-line-pill');
  assert.ok(popupPillBodies.length > 0, 'missing CSS rule for .map-popup-line-pill');
  const popupPillCss = popupPillBodies.join('\n');
  assert.ok(!/(?:^|;)\s*color\s*:\s*(?:#[0-9a-fA-F]{3,8}\b|white\b)/i.test(popupPillCss),
    '.map-popup-line-pill must not hardcode a foreground color (WCAG 1.4.3 / F24)');
  assert.ok(!/(?:^|;)\s*color\s*:[^;]*!important/i.test(popupPillCss),
    '.map-popup-line-pill must not force foreground color with !important');
  assert.ok(!/(?:^|;)\s*text-shadow\s*:/i.test(popupPillCss),
    '.map-popup-line-pill must not apply a dark text-shadow over dark contrast ink');
  assert.match(popupPillCss, /background\s*:\s*var\(--line-color,\s*var\(--action\)\)\s*;/,
    '.map-popup-line-pill must pair background with var(--line-color, var(--action))');
  assert.match(popupPillCss, /color\s*:\s*var\(--line-ink,\s*var\(--on-action\)\)\s*;/,
    '.map-popup-line-pill must pair color with var(--line-ink, var(--on-action))');

  const heroBadgeBodies = getRuleBodies('.line-badge-hero');
  assert.ok(heroBadgeBodies.length > 0, 'missing CSS rule for .line-badge-hero');
  const heroBadgeCss = heroBadgeBodies.join('\n');
  assert.ok(!/(?:^|;)\s*color\s*:\s*(?:#[0-9a-fA-F]{3,8}\b|white\b)/i.test(heroBadgeCss),
    '.line-badge-hero must not hardcode a foreground color (WCAG 1.4.3 / F24)');
  assert.ok(!/(?:^|;)\s*color\s*:[^;]*!important/i.test(heroBadgeCss),
    '.line-badge-hero must not force foreground color with !important');
  assert.match(heroBadgeCss, /color\s*:\s*var\(--line-ink,\s*var\(--on-action\)\)\s*;/,
    '.line-badge-hero must pair color with var(--line-ink, var(--on-action))');

  const trainPopupPillCss = getRuleBodies('.train-popup-card .map-popup-line-pill').join('\n');
  assert.ok(trainPopupPillCss.length > 0, 'missing CSS rule for .train-popup-card .map-popup-line-pill');
  assert.ok(!/!important/i.test(trainPopupPillCss),
    '.train-popup-card .map-popup-line-pill must not rely on !important overrides');

  const lineNotFoundActionCss = getRuleBodies('.line-not-found-action').join('\n');
  assert.ok(lineNotFoundActionCss.length > 0, 'missing CSS rule for .line-not-found-action');
  assert.match(lineNotFoundActionCss, /background\s*:\s*var\(--action\)\s*;/,
    '.line-not-found-action must use background: var(--action)');
  assert.match(lineNotFoundActionCss, /color\s*:\s*var\(--on-action\)\s*;/,
    '.line-not-found-action must use color: var(--on-action)');
  assert.ok(!/(?:^|;)\s*color\s*:\s*(?:#[0-9a-fA-F]{3,8}\b|white\b)/i.test(lineNotFoundActionCss),
    '.line-not-found-action must not hardcode a foreground color');
  const lineNotFoundHoverCss = getRuleBodies('.line-not-found-action:hover').join('\n');
  assert.ok(lineNotFoundHoverCss.length > 0, 'missing CSS rule for .line-not-found-action:hover');
  assert.match(lineNotFoundHoverCss, /background\s*:\s*var\(--action-hover\)\s*;/,
    '.line-not-found-action:hover must use background: var(--action-hover)');
  assert.match(lineNotFoundHoverCss, /color\s*:\s*var\(--on-action\)\s*;/,
    '.line-not-found-action:hover must keep color: var(--on-action)');
  const lineNotFoundFocusCss = getRuleBodies('.line-not-found-action:focus-visible').join('\n');
  assert.ok(lineNotFoundFocusCss.length > 0, 'missing CSS rule for .line-not-found-action:focus-visible');
  assert.match(lineNotFoundFocusCss, /outline\s*:\s*2px\s+solid\s+var\(--focus-ring\)\s*;/,
    '.line-not-found-action:focus-visible must use outline: 2px solid var(--focus-ring)');
  ok(`${secondaryControls.length} secondary form controls guarded on --border-control; .stop-drilldown-line-badge and .line-not-found-action pair semantic tokens`);
  const semanticPairedGuards = [
    { sel: '.line-badge-sm', bg: '--action', fg: '--on-action' },
    { sel: '.btn-start-guided-nav', bg: '--action', fg: '--on-action' },
    { sel: '.btn-start-guided-nav:hover', bg: '--action-hover', fg: '--on-action' },
    { sel: '.cancelled-stop-banner', bg: '--danger-tint', fg: '--danger' },
    { sel: '.stop-status-badge.cancelled', bg: '--danger-tint', fg: '--danger' },
    { sel: '.planner-status-badge.is-live', bg: '--status-live-tint', fg: '--status-live' },
    { sel: '.planner-eco-strip', bg: '--status-live-tint', fg: '--status-live' },
    { sel: '.planner-status-badge.is-scheduled', bg: '--status-estimated-tint', fg: '--status-estimated' },
    { sel: '.dep-map-cta', bg: '--brand-tint', fg: '--brand' },
    { sel: '.dep-tag-sub', bg: '--brand-tint', fg: '--brand' },
    { sel: '.dep-tag-sub.first-service', bg: '--status-estimated-tint', fg: '--status-estimated' },
    { sel: '.observatori-table-scroll-hint', bg: '--brand-tint', fg: '--brand', forbidOpacity: true },
    { sel: '.maps-link', bg: '--btn-secondary-bg', fg: '--btn-secondary-color' },
    { sel: '.maps-link:hover', bg: '--btn-secondary-bg-hover', fg: '--btn-secondary-color-hover' },
    { sel: '.btn-toggle-favorite-action:hover', bg: '--status-estimated-tint', fg: '--status-estimated' },
    { sel: '.btn-toggle-favorite-action.is-favorite', bg: '--status-estimated-tint', fg: '--status-estimated' },
    { sel: '.map-popup-chip.pmr', bg: '--status-scheduled-tint', fg: '--status-scheduled' },
    { sel: '.map-popup-chip.hybrid', bg: '--status-live-tint', fg: '--status-live' },
    { sel: '.map-popup-btn-share', bg: '--btn-secondary-bg', fg: '--btn-secondary-color' },
    { sel: '.map-popup-btn-share:hover', bg: '--btn-secondary-bg-hover', fg: '--btn-secondary-color-hover' },
    { sel: '.map-popup-btn-share.map-popup-btn-primary', bg: '--action', fg: '--on-action' },
    { sel: '.map-popup-btn-share.map-popup-btn-primary:hover', bg: '--action-hover', fg: '--on-action' },
    { sel: '.map-popup-status-badge.ghost', bg: '--status-estimated-tint', fg: '--status-estimated' },
    { sel: '.map-popup-ghost-notice', bg: '--status-estimated-tint', fg: '--status-estimated' },
    { sel: '.plan-preset-chip:hover', bg: '--status-scheduled-tint', fg: '--status-scheduled' },
    { sel: '.btn-trip-edit', bg: '--btn-secondary-bg', fg: '--btn-secondary-color' },
    { sel: '.plan-pref-pill.active', bg: '--status-scheduled-tint', fg: '--status-scheduled' },
    { sel: '.incident-badge-traffic', bg: '--status-scheduled-tint', fg: '--status-scheduled' },
    { sel: '.incident-badge-layover', bg: '--status-estimated-tint', fg: '--status-estimated' },
    { sel: '.schematic-bus-active-count', bg: '--status-live-tint', fg: '--status-live' },
    { sel: '.schematic-hub-badge', bg: '--status-scheduled-tint', fg: '--status-scheduled' },
    { sel: '.btn-proximity-alarm', bg: '--status-estimated-tint', fg: '--status-estimated' }
  ];
  for (const { sel, bg, fg, forbidOpacity } of semanticPairedGuards) {
    const bodies = getRuleBodies(sel);
    assert.ok(bodies.length > 0, `missing CSS rule for ${sel}`);
    const combined = bodies.join('\n');
    assert.ok(!/#[0-9a-fA-F]{3,8}\b/.test(combined), `${sel} must not hardcode hex colors`);
    assert.ok(!/rgba?\(/i.test(combined), `${sel} must not hardcode rgba() colors`);
    assert.ok(!/(?:^|;)\s*color\s*:\s*(?:#[0-9a-fA-F]{3,8}\b|white\b)/i.test(combined),
      `${sel} must not hardcode a foreground color (WCAG F24)`);
    assert.match(combined, new RegExp(`background\\s*:\\s*var\\(${bg}\\)\\s*;`),
      `${sel} must declare background: var(${bg})`);
    assert.match(combined, new RegExp(`color\\s*:\\s*var\\(${fg}\\)\\s*(?:!important\\s*)?;`),
      `${sel} must declare color: var(${fg})`);
    if (forbidOpacity) {
      assert.ok(!/(?:^|;)\s*opacity\s*:/i.test(combined),
        `${sel} must not apply opacity washout`);
    }
  }

  const semanticTokenGuards = [
    { sel: '.btn-primary:hover', prop: 'color', tokName: '--on-action' },
    { sel: '.calendar-tag-badge', prop: 'color', tokName: '--status-scheduled' },
    { sel: '.dep-mins.is-first-service', prop: 'color', tokName: '--status-estimated' },
    { sel: '.dep-mins.is-tomorrow', prop: 'color', tokName: '--text-muted' },
    { sel: '.stop-row-item.cancelled-stop', prop: 'background', tokName: '--danger-tint', forbidOpacity: true },
    { sel: '.stop-seq-badge.cancelled', prop: 'color', tokName: '--danger' },
    { sel: '.stop-row-name-cancelled', prop: 'color', tokName: '--danger' },
    { sel: '.planner-error-card', prop: 'background', tokName: '--danger-tint' },
    { sel: '.planner-error-title', prop: 'color', tokName: '--danger' },
    { sel: '.disruption-banner-card.planner-service-notice', prop: 'background', tokName: '--status-estimated-tint' },
    { sel: '.planner-service-notice .planner-service-notice-title', prop: 'color', tokName: '--status-estimated' },
    { sel: '.step-node.target', prop: 'color', tokName: '--status-estimated' },
    { sel: '.map-popup-metric-val.early', prop: 'color', tokName: '--status-scheduled' },
    { sel: '.map-popup-metric-val.ghost', prop: 'color', tokName: '--status-estimated' },
    { sel: '.nav-guide-badge', prop: 'color', tokName: '--status-scheduled' },
    { sel: '.drilldown-trip-delay.is-recovered', prop: 'color', tokName: '--status-live' },
    { sel: '.map-bus-counter-tag', prop: 'color', tokName: '--status-scheduled' }
  ];
  for (const { sel, prop, tokName, forbidOpacity } of semanticTokenGuards) {
    const bodies = getRuleBodies(sel);
    assert.ok(bodies.length > 0, `missing CSS rule for ${sel}`);
    const combined = bodies.join('\n');
    assert.ok(!/#[0-9a-fA-F]{3,8}\b/.test(combined), `${sel} must not hardcode hex colors`);
    assert.ok(!/rgba?\(/i.test(combined), `${sel} must not hardcode rgba() colors`);
    assert.ok(!/(?:^|;)\s*color\s*:\s*(?:#[0-9a-fA-F]{3,8}\b|white\b)/i.test(combined),
      `${sel} must not hardcode a foreground color`);
    assert.match(combined, new RegExp(`${prop}\\s*:\\s*var\\(${tokName}\\)\\s*(?:!important\\s*)?;`),
      `${sel} must declare ${prop}: var(${tokName})`);
    if (forbidOpacity) {
      assert.ok(!/(?:^|;)\s*opacity\s*:/i.test(combined),
        `${sel} must not apply opacity washout`);
    }
  }

  const pulseHintMatch = /@keyframes\s+pulseHint\s*\{([\s\S]*?\n)\}/.exec(cssNoComments);
  assert.ok(pulseHintMatch, 'missing @keyframes pulseHint definition');
  assert.ok(!/\bopacity\s*:/i.test(pulseHintMatch[1]),
    '@keyframes pulseHint must not modulate opacity below 1');
  assert.equal(getRuleBodies('.map-popup-btn-share').length, 1,
    '.map-popup-btn-share declarations must stay consolidated');

  ok(`${secondaryControls.length} secondary form controls guarded on --border-control; .stop-drilldown-line-badge and ${semanticPairedGuards.length + semanticTokenGuards.length} migrated status/action selectors guarded on semantic tokens`);
}

// 3. One radius scale, one nav style, flat primary buttons.
{
  assert.deepEqual(['--radius-xs', '--radius-sm', '--radius-md', '--radius-lg', '--radius-xl', '--radius-full'].map(n => consts[n]),
    ['4px', '6px', '8px', '12px', '16px', '9999px']);
  assert.ok(!/\.btn-header-nav\.(map|planner|journalism|incidents)-btn/.test(css), 'no per-destination header nav colours');
  for (const theme of [dark, light]) assert.equal(theme['--btn-primary-bg'], 'var(--action)', 'primary buttons are a flat action fill');
  ok('radius scale 4/6/8/12/16/full; header nav has one style; primary buttons are flat');
}

// 4. Ratchet.
{
  const start = css.indexOf(':root,\n[data-theme="dark"] {');
  const end = css.indexOf('\n}\n', css.indexOf('/* Constants */')) + 3;
  const rest = css.slice(0, start) + css.slice(end);
  const now = {
    hex: (rest.match(/#[0-9a-fA-F]{3,8}\b/g) || []).length,
    rgba: (rest.match(/rgba?\(/g) || []).length,
    lightRules: (rest.match(/\[data-theme="light"\]/g) || []).length,
    inlineStyles: sources.reduce((n, f) => n + read(f).split('style="').length - 1, 0)
  };
  for (const k of Object.keys(CEILING)) {
    assert.ok(now[k] <= CEILING[k], `${k}: ${now[k]} is above the ceiling ${CEILING[k]}; use a token or a class`);
  }
  ok(`ratchet holds: ${now.hex} hex, ${now.rgba} rgba, ${now.lightRules} light overrides, ${now.inlineStyles} inline styles`);
}

// 5. WCAG 2.2 SC 2.5.8 minimum target size token & shared controls.
{
  const parsePx = (raw) => {
    const resolved = resolve(dark, raw.trim());
    const px = /^([\d.]+)px$/.exec(resolved);
    if (px) return Number(px[1]);
    const rem = /^([\d.]+)rem$/.exec(resolved);
    if (rem) return Number(rem[1]) * 16;
    return NaN;
  };
  const ruleDecls = (selector) => {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const re = new RegExp(`(?:^|\\n)\\s*${escaped}\\s*\\{([^}]*)\\}`, 'g');
    const decls = {};
    for (const m of css.matchAll(re)) {
      for (const raw of m[1].split(';')) {
        const prop = /^\s*([a-z-]+)\s*:\s*(.+)$/.exec(raw.trim());
        if (prop) decls[prop[1].trim()] = prop[2].trim();
      }
    }
    return decls;
  };

  assert.ok(consts['--target-size-min'], 'missing --target-size-min token in /* Constants */ :root');
  const minTargetPx = parsePx(consts['--target-size-min']);
  assert.ok(minTargetPx >= 24, `--target-size-min must be >= 24px, got ${consts['--target-size-min']}`);

  const mobileTargetMatch = /@media\s*\(max-width:\s*768px\),\s*\(pointer:\s*coarse\)\s*\{\s*:root\s*\{([^}]*)\}\s*\}/.exec(css);
  assert.ok(mobileTargetMatch, 'missing mobile/coarse-pointer @media override for --target-size-min');
  const mobileTargetVal = /--target-size-min\s*:\s*([^;]+);/.exec(mobileTargetMatch[1]);
  assert.ok(mobileTargetVal, 'missing --target-size-min inside mobile @media :root');
  const mobileTargetPx = parsePx(mobileTargetVal[1]);
  assert.ok(mobileTargetPx >= 40, `mobile --target-size-min must be >= 40px, got ${mobileTargetVal[1]}`);

  const sharedControls = [
    { selector: '.btn-share-bus', requireWidth: true, requireHeight: true },
    { selector: '.user-location-badge-retry', requireWidth: false, requireHeight: true },
    { selector: '.user-location-badge-close', requireWidth: true, requireHeight: true },
    { selector: '.nav-guide-close-btn', requireWidth: true, requireHeight: true },
    { selector: '.target-stop-select', requireWidth: false, requireHeight: true },
    { selector: '.network-map-help-btn', requireWidth: true, requireHeight: true },
    { selector: '.zone-radius-pill', requireWidth: true, requireHeight: true },
    { selector: '.map-resize-bar', requireWidth: false, requireHeight: true },
    { selector: '.map-resize-step-btn', requireWidth: true, requireHeight: true },
    { selector: '.modal-hub-toggle', requireWidth: true, requireHeight: true },
    { selector: '.modal-hub-pill', requireWidth: false, requireHeight: true }
  ];

  for (const { selector, requireWidth, requireHeight } of sharedControls) {
    const decls = ruleDecls(selector);
    if (requireHeight) {
      const hRaw = decls['min-height'] || decls.height;
      assert.ok(hRaw, `${selector} must declare min-height or height >= 24px`);
      const hPx = parsePx(hRaw);
      assert.ok(hPx >= 24, `${selector} height (${hRaw} -> ${hPx}px) must be >= 24px`);
    }
    if (requireWidth) {
      const wRaw = decls['min-width'] || decls.width;
      assert.ok(wRaw, `${selector} must declare min-width or width >= 24px`);
      const wPx = parsePx(wRaw);
      assert.ok(wPx >= 24, `${selector} width (${wRaw} -> ${wPx}px) must be >= 24px`);
    }
  }

  const mobileControls = [
    { selector: '.btn-header-nav', requireWidth: true, requireHeight: true },
    { selector: '.btn-icon', requireWidth: true, requireHeight: true },
    { selector: '.sheet-toggle-btn', requireWidth: false, requireHeight: true },
    { selector: '.plan-pref-pill', requireWidth: false, requireHeight: true },
    { selector: '.btn-planner-map-pick', requireWidth: true, requireHeight: true },
    { selector: '.btn-planner-swap', requireWidth: true, requireHeight: true },
    { selector: '.observatori-page .line-filter-tab', requireWidth: false, requireHeight: true },
    { selector: '.stop-heat-col-expand', requireWidth: true, requireHeight: true },
    { selector: '.gps-gaps-filters .observatori-pill-btn', requireWidth: true, requireHeight: true },
    { selector: '.network-map-filter-close', requireWidth: true, requireHeight: true },
    { selector: '.network-map-filter-toggle-all', requireWidth: false, requireHeight: true },
    { selector: '.network-map-filter-chip', requireWidth: false, requireHeight: true },
    { selector: '.network-map-filter-row', requireWidth: false, requireHeight: true },
    { selector: '.planner-input', requireWidth: false, requireHeight: true },
    { selector: '.landing-search-clear-btn', requireWidth: true, requireHeight: true },
    { selector: '.btn-clear-search', requireWidth: true, requireHeight: true },
    { selector: '.zone-address-clear', requireWidth: true, requireHeight: true },
    { selector: '.app-toast-close', requireWidth: true, requireHeight: true }
  ];

  // Stop search clear button in index.html must expose an accessible name (SC 4.1.2)
  const indexHtml = read('public/index.html');
  const clearStopBtn = /<button[^>]*id="btn-clear-stop-search"[^>]*>/.exec(indexHtml);
  assert.ok(clearStopBtn, 'missing #btn-clear-stop-search in public/index.html');
  assert.match(clearStopBtn[0], /aria-label="/, '#btn-clear-stop-search must declare aria-label');
  assert.match(clearStopBtn[0], /data-i18n-aria-label="/, '#btn-clear-stop-search must declare data-i18n-aria-label');

  // Migrated Observatory & notice contrast selectors must use semantic tokens (no hardcoded hex)
  for (const sel of [
    '.termometre-scorecard',
    '.termometre-grade-letter',
    '.termometre-metric-tile',
    '.drilldown-delay.is-high',
    '.drilldown-delay.is-mid',
    '.drilldown-kpi-val.severe',
    '.drilldown-kpi-val.warning',
    '.drilldown-kpi-val.ok',
    '.trajectory-end.is-recovered',
    '.gps-gaps-rank',
    '.app-toast-item',
    '.app-toast-close'
  ]) {
    const decls = ruleDecls(sel);
    const joined = Object.values(decls).join(' ');
    assert.ok(joined.includes('var(--'), `${sel} must use semantic CSS tokens`);
    assert.ok(!/#[0-9a-fA-F]{3,8}\b/.test(joined), `${sel} must not hardcode hex colors: ${joined}`);
  }

  for (const { selector, requireWidth, requireHeight } of mobileControls) {
    const decls = ruleDecls(selector);
    if (requireHeight) {
      const hRaw = decls['min-height'] || decls.height;
      assert.equal(hRaw, 'var(--target-size-min)', `${selector} must use var(--target-size-min) for mobile height`);
    }
    if (requireWidth) {
      const wRaw = decls['min-width'] || decls.width;
      assert.equal(wRaw, 'var(--target-size-min)', `${selector} must use var(--target-size-min) for mobile width`);
    }
  }
  ok(`--target-size-min (${consts['--target-size-min']} desktop / ${mobileTargetVal[1].trim()} mobile) enforced on ${sharedControls.length} shared controls and ${mobileControls.length} mobile controls`);
}

// 6. Static HTML chrome parity across all five shells.
{
  const EXPECTED_HEADER_HREFS = ['/', '/plan', '/dades'];
  const EXPECTED_FOOTER_HREFS = [
    '/',
    '/plan',
    '/dades',
    '/fonts',
    '/sobre',
    'mailto:suport@arribo.cat?subject=Incid%C3%A8ncia%20Arribo!'
  ];
  const SHELL_ROUTES = {
    'public/index.html': { headerCurrent: '/', footerCurrent: '/', expectBadge: false, expectDeepLinks: false },
    'public/plan.html': { headerCurrent: '/plan', footerCurrent: '/plan', expectBadge: true, expectDeepLinks: true },
    'public/dades.html': { headerCurrent: '/dades', footerCurrent: '/dades', expectBadge: true, expectDeepLinks: true },
    'public/fonts.html': { headerCurrent: null, footerCurrent: '/fonts', expectBadge: true, expectDeepLinks: true },
    'public/sobre.html': { headerCurrent: null, footerCurrent: '/sobre', expectBadge: true, expectDeepLinks: true }
  };
  const CANONICAL_DADES_SVG = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><line x1="18" y1="20" x2="18" y2="10"/><line x1="12" y1="20" x2="12" y2="4"/><line x1="6" y1="20" x2="6" y2="14"/></svg>';

  const extractLinks = (fragment) => {
    const out = [];
    for (const m of fragment.matchAll(/<a\b([^>]*)>([\s\S]*?)<\/a>/gi)) {
      const attrs = m[1];
      const inner = m[2];
      const href = /\bhref="([^"]+)"/i.exec(attrs)?.[1] || '';
      const ariaCurrent = /\baria-current="([^"]+)"/i.exec(attrs)?.[1] || null;
      const svg = /<svg\b[\s\S]*?<\/svg>/i.exec(inner)?.[0]?.replace(/\s+/g, ' ').trim() || null;
      out.push({ href, ariaCurrent, svg });
    }
    return out;
  };

  assert.equal(fl.HTML_PAGE_FILES.length, 5, 'expected 5 HTML shells in fl.HTML_PAGE_FILES');
  const seenNavSvgs = new Map();

  for (const rel of fl.HTML_PAGE_FILES) {
    const cfg = SHELL_ROUTES[rel];
    assert.ok(cfg, `missing SHELL_ROUTES config for ${rel}`);
    const html = read(rel);

    // Header <nav class="header-nav">
    const navMatch = /<nav\b[^>]*class="[^"]*\bheader-nav\b[^"]*"[^>]*>([\s\S]*?)<\/nav>/i.exec(html);
    assert.ok(navMatch, `${rel} must render <nav class="header-nav">`);
    const navLinks = extractLinks(navMatch[1]);
    assert.deepEqual(
      navLinks.map(l => l.href),
      EXPECTED_HEADER_HREFS,
      `${rel} <nav class="header-nav"> must render ${EXPECTED_HEADER_HREFS.join(', ')} in fixed order`
    );

    const activeNavLinks = navLinks.filter(l => l.ariaCurrent === 'page');
    if (cfg.headerCurrent) {
      assert.deepEqual(
        activeNavLinks.map(l => l.href),
        [cfg.headerCurrent],
        `${rel} <nav class="header-nav"> must set aria-current="page" only on ${cfg.headerCurrent}`
      );
    } else {
      assert.deepEqual(activeNavLinks, [], `${rel} <nav class="header-nav"> must not set aria-current="page" on primary links`);
    }

    for (const link of navLinks) {
      assert.ok(link.svg, `${rel} nav link ${link.href} must include an inline SVG icon`);
      if (link.href === '/dades') {
        assert.equal(link.svg, CANONICAL_DADES_SVG, `${rel} /dades nav link must use the canonical 3-bar chart SVG`);
      }
      if (!seenNavSvgs.has(link.href)) {
        seenNavSvgs.set(link.href, link.svg);
      } else {
        assert.equal(link.svg, seenNavSvgs.get(link.href), `${rel} nav icon for ${link.href} diverged from canonical SVG`);
      }
    }

    // .brand-badge-pill presence on all non-home shells
    const headerMatch = /<header\b[^>]*>([\s\S]*?)<\/header>/i.exec(html);
    assert.ok(headerMatch, `${rel} must render <header>`);
    const hasBadge = /class="[^"]*\bbrand-badge-pill\b[^"]*"/.test(headerMatch[1]);
    if (cfg.expectBadge) {
      assert.ok(hasBadge, `${rel} header must render .brand-badge-pill`);
    }

    // Lightweight /#favorites and /#alerts deep-links on non-home shells
    if (cfg.expectDeepLinks) {
      const headerLinks = extractLinks(headerMatch[1]).map(l => l.href);
      assert.ok(headerLinks.includes('/#favorites'), `${rel} header must include /#favorites deep-link`);
      assert.ok(headerLinks.includes('/#alerts'), `${rel} header must include /#alerts deep-link`);
    }

    // Footer <footer class="app-footer">
    const footerMatch = /<footer\b[^>]*class="[^"]*\bapp-footer\b[^"]*"[^>]*>([\s\S]*?)<\/footer>/i.exec(html);
    assert.ok(footerMatch, `${rel} must render <footer class="app-footer">`);
    const footerLinks = extractLinks(footerMatch[1]);
    assert.deepEqual(
      footerLinks.map(l => l.href),
      EXPECTED_FOOTER_HREFS,
      `${rel} <footer class="app-footer"> must render all 6 canonical links in fixed order`
    );
    const activeFooterLinks = footerLinks.filter(l => l.ariaCurrent === 'page');
    assert.deepEqual(
      activeFooterLinks.map(l => l.href),
      [cfg.footerCurrent],
      `${rel} <footer class="app-footer"> must set aria-current="page" only on ${cfg.footerCurrent}`
    );
  }
  ok(`static HTML chrome parity holds across all ${fl.HTML_PAGE_FILES.length} shells (3-link nav, aria-current, canonical /dades SVG, .brand-badge-pill, deep-links, 6-link footer)`);
}

console.log('🎉 ALL DESIGN SYSTEM ASSERTIONS PASSED!');
