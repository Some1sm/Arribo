/**
 * test/reduced_motion_test.js
 *
 * Verifies WCAG 2.2 SC 2.2.2 (Pause, Stop, Hide) and SC 2.3.3 (Animation from
 * Interactions) compliance across Arribo:
 *  1. Global reduced-motion CSS policy covers both @media (prefers-reduced-motion: reduce)
 *     and :root[data-motion="reduced"], overriding root scroll-behavior to auto and
 *     disabling animations/transitions globally.
 *  2. All 14 auto-starting ambient pulsing animations are capped to finite cycles <= 5s.
 *  3. Static live indicators (.beacon-pulse-dot, .chip-live) remain visible under reduced motion,
 *     while loading spinners and active alarms fall back to static visual cues.
 *  4. All four HTML pages include the shared Design System v1 .btn-icon motion toggle
 *     next to .btn-theme-toggle with aria-pressed and localized aria-label.
 *  5. public/js/utils.js persists data-motion="reduced" in localStorage, updates aria-pressed,
 *     and falls back cleanly to OS prefers-reduced-motion when localStorage is unavailable.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..');
const read = f => fs.readFileSync(path.join(root, f), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const css = fs.readdirSync(path.join(root, 'public/css')).filter(f => f.endsWith('.css')).sort().map(f => read(`public/css/${f}`)).join('\n');
const utilsSrc = read('public/js/utils.js');
const swSrc = read('public/sw.js');

const extractMediaBlocks = (query) => {
  const blocks = [];
  let at = css.indexOf(`@media ${query} {`);
  while (at >= 0) {
    let depth = 0;
    for (let i = css.indexOf('{', at); i < css.length; i++) {
      if (css[i] === '{') depth++;
      else if (css[i] === '}' && --depth === 0) {
        blocks.push(css.slice(at, i + 1));
        break;
      }
    }
    at = css.indexOf(`@media ${query} {`, at + 1);
  }
  return blocks;
};

console.log('🧪 Testing global reduced-motion policy, finite beacons, and motion toggle...');

// 1. Unified global reduced-motion policy for both media query and :root[data-motion="reduced"].
{
  const reduceBlocks = extractMediaBlocks('(prefers-reduced-motion: reduce)');
  assert.equal(reduceBlocks.length, 1, 'exactly one unified @media (prefers-reduced-motion: reduce) block');
  const mq = reduceBlocks[0];

  assert.ok(/html\s*\{[^}]*scroll-behavior:\s*auto\s*!important/s.test(mq),
    'prefers-reduced-motion overrides html scroll-behavior to auto');
  assert.ok(/\*\s*,\s*\*::before\s*,\s*\*::after\s*\{[^}]*animation:\s*none\s*!important[^}]*transition:\s*none\s*!important/s.test(mq),
    'prefers-reduced-motion disables animations and transitions globally');
  assert.ok(/::view-transition-group\(\*\)[\s\S]*animation:\s*none\s*!important/.test(mq),
    'prefers-reduced-motion disables view transitions');

  assert.ok(/:root\[data-motion="reduced"\]\s*\{[^}]*scroll-behavior:\s*auto\s*!important/s.test(css),
    ':root[data-motion="reduced"] overrides scroll-behavior to auto');
  assert.ok(/:root\[data-motion="reduced"\]\s*\*,\s*:root\[data-motion="reduced"\]\s*\*::before,\s*:root\[data-motion="reduced"\]\s*\*::after\s*\{[^}]*animation:\s*none\s*!important[^}]*transition:\s*none\s*!important/s.test(css),
    ':root[data-motion="reduced"] disables animations and transitions globally');

  // Static cues for loading spinners and active alarms under both modes.
  for (const selector of [
    '.btn-direction.loading::after',
    '.loading-spinner-inline',
    '.eta-loading-box',
    '.btn-proximity-alarm.active',
    '.alarm-alert-card'
  ]) {
    assert.ok(mq.includes(selector), `prefers-reduced-motion gates ${selector}`);
    assert.ok(css.includes(`:root[data-motion="reduced"] ${selector}`), `:root[data-motion="reduced"] gates ${selector}`);
  }

  // Static live status indicators must not be hidden.
  assert.ok(!/\.beacon-pulse-dot\s*\{[^}]*display:\s*none/s.test(mq), '.beacon-pulse-dot stays visible');
  assert.ok(!/\.chip-live\s*\{[^}]*display:\s*none/s.test(mq), '.chip-live stays visible');
  ok('global reduced-motion CSS policy covers OS preference and :root[data-motion="reduced"] with scroll-behavior: auto and static cues');
}

// 2. All 14 ambient pulsing animations are finite and complete within 5 seconds.
{
  const ambientAnimations = [
    ['.beacon-pulse-ring', 'ping'],
    ['.live-dot', 'pulse-dot'],
    ['.stat-pulse-dot', 'statDotPulse'],
    ['.telemetry-live-radar', 'radar-blip'],
    ['.status-pulse-dot', 'pulse-dot'],
    ['.live-bus-marker-wrap.selected .live-bus-pin', 'selected-bus-pulse'],
    ['.bus-selection-ring', 'rotate-selection-ring'],
    ['.live-bus-marker-wrap.ghost-bus .bus-status-dot.ghost', 'ghost-dot-pulse'],
    ['.user-location-pulse', 'user-location-pulse-anim'],
    ['.itinerary-node-badge', 'pulse-node'],
    ['.observatori-table-scroll-hint', 'pulseHint'],
    ['.observatori-table-scroll-hint .scroll-hint-chevron', 'bounceChevron'],
    ['.schematic-bus-pulse-dot', 'busPulse'],
    ['.schematic-bus-chip.spotlight-active', 'busSpotlightPulse']
  ];

  for (const [selector, keyframe] of ambientAnimations) {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const ruleRe = new RegExp(`(?:^|\\n)\\s*${escaped}\\s*\\{([^}]*)\\}`);
    const match = ruleRe.exec(css);
    assert.ok(match, `missing CSS rule for ${selector}`);
    const animMatch = /animation:\s*([^;]+);/.exec(match[1]);
    assert.ok(animMatch, `missing animation declaration on ${selector}`);
    const decl = animMatch[1].trim();
    assert.ok(decl.includes(keyframe), `${selector} uses ${keyframe} (got: ${decl})`);
    assert.ok(!/\binfinite\b/i.test(decl), `${selector} must not run infinitely (got: ${decl})`);

    const durMatch = /(\d+(?:\.\d+)?)(m?s)\b/.exec(decl);
    assert.ok(durMatch, `${selector} has explicit duration (got: ${decl})`);
    const durSec = durMatch[2] === 'ms' ? Number(durMatch[1]) / 1000 : Number(durMatch[1]);

    // Extract iteration count token (integer not part of duration or cubic-bezier).
    const stripped = decl.replace(/cubic-bezier\([^)]*\)/g, '').replace(/\d+(?:\.\d+)?m?s\b/g, '');
    const iterMatch = /\b(\d+)\b/.exec(stripped);
    const iterations = iterMatch ? Number(iterMatch[1]) : 1;
    const totalSec = durSec * iterations;
    assert.ok(totalSec <= 5.0 + 1e-9, `${selector} total duration ${totalSec}s exceeds 5s cap (${decl})`);
  }
  ok(`all ${ambientAnimations.length} ambient pulsing animations are capped to <= 5 seconds`);
}

// 3. Shared header motion toggle button present across all four HTML pages next to .btn-theme-toggle.
{
  const pages = ['public/index.html', 'public/plan.html', 'public/dades.html', 'public/fonts.html'];
  const swVer = /const VERSION = '([^']+)';/.exec(swSrc)?.[1];
  assert.ok(swVer, 'sw.js declares VERSION');

  for (const page of pages) {
    const html = read(page);
    const themeIdx = html.indexOf('btn-theme-toggle');
    const motionIdx = html.indexOf('btn-motion-toggle');
    assert.ok(themeIdx >= 0, `${page} has .btn-theme-toggle`);
    assert.ok(motionIdx > themeIdx, `${page} places .btn-motion-toggle next to .btn-theme-toggle`);

    const btnTagMatch = /<button[^>]*btn-motion-toggle[^>]*>/.exec(html);
    assert.ok(btnTagMatch, `${page} renders a <button> for .btn-motion-toggle`);
    const tag = btnTagMatch[0];
    assert.ok(tag.includes('btn-icon'), `${page} motion toggle uses .btn-icon`);
    assert.ok(tag.includes('data-motion-toggle'), `${page} motion toggle has data-motion-toggle`);
    assert.ok(tag.includes('aria-pressed="false"'), `${page} motion toggle initializes aria-pressed="false"`);
    assert.ok(tag.includes('data-i18n-aria-label="motion.reduceAria"'), `${page} motion toggle has localized aria-label`);
    assert.ok(!tag.includes('style="'), `${page} motion toggle has no inline style attribute`);
    assert.ok(html.includes(`/css/base.css?v=${swVer}`), `${page} loads base.css?v=${swVer}`);
  }
  ok('all four HTML pages include the shared .btn-icon motion toggle and aligned shell asset versions');
}

// 4. utils.js persistence, aria-pressed sync, and OS fallback without localStorage.
{
  function runUtilsSandbox({ initialStorage = {}, osReduced = false, throwStorage = false } = {}) {
    const attrs = new Map();
    const btnAttrs = new Map([['aria-pressed', 'false']]);
    const docListeners = new Map();
    const btnListeners = new Map();
    const storageMap = new Map(Object.entries(initialStorage));

    const toggleBtn = {
      setAttribute(k, v) { btnAttrs.set(k, String(v)); },
      getAttribute(k) { return btnAttrs.has(k) ? btnAttrs.get(k) : null; },
      addEventListener(type, fn) {
        if (!btnListeners.has(type)) btnListeners.set(type, []);
        btnListeners.get(type).push(fn);
      },
      click() {
        for (const fn of btnListeners.get('click') || []) fn();
      }
    };

    const documentObj = {
      documentElement: {
        setAttribute(k, v) { attrs.set(k, String(v)); },
        getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
        removeAttribute(k) { attrs.delete(k); }
      },
      getElementById() { return null; },
      querySelectorAll(sel) { return sel === '[data-motion-toggle]' ? [toggleBtn] : []; },
      addEventListener(type, fn) {
        if (!docListeners.has(type)) docListeners.set(type, []);
        docListeners.get(type).push(fn);
      }
    };

    const sandbox = {
      console,
      Date,
      Math,
      Number,
      String,
      Array,
      Object,
      Map,
      Set,
      RegExp,
      document: documentObj,
      matchMedia: () => ({ matches: osReduced, addEventListener() {} }),
      localStorage: throwStorage
        ? {
            getItem() { throw new Error('blocked'); },
            setItem() { throw new Error('blocked'); },
            removeItem() { throw new Error('blocked'); }
          }
        : {
            getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
            setItem(k, v) { storageMap.set(k, String(v)); },
            removeItem(k) { storageMap.delete(k); }
          }
    };
    sandbox.window = sandbox;
    sandbox.self = sandbox;

    vm.createContext(sandbox);
    vm.runInContext(utilsSrc, sandbox, { filename: 'public/js/utils.js' });
    for (const fn of docListeners.get('DOMContentLoaded') || []) fn();

    return { sandbox, attrs, btnAttrs, storageMap, toggleBtn };
  }

  // Default mode -> click enables reduced motion -> click disables -> persists across reload.
  const s1 = runUtilsSandbox();
  assert.equal(s1.attrs.get('data-motion'), undefined);
  assert.equal(s1.btnAttrs.get('aria-pressed'), 'false');
  assert.equal(s1.sandbox.TransitUtils.prefersReducedMotion(), false);

  s1.toggleBtn.click();
  assert.equal(s1.attrs.get('data-motion'), 'reduced');
  assert.equal(s1.btnAttrs.get('aria-pressed'), 'true');
  assert.equal(s1.storageMap.get('arribo_motion'), 'reduced');
  assert.equal(s1.sandbox.TransitUtils.prefersReducedMotion(), true);

  // Reload with persisted preference.
  const s2 = runUtilsSandbox({ initialStorage: { arribo_motion: 'reduced' } });
  assert.equal(s2.attrs.get('data-motion'), 'reduced');
  assert.equal(s2.btnAttrs.get('aria-pressed'), 'true');
  assert.equal(s2.sandbox.TransitUtils.prefersReducedMotion(), true);

  // Toggle back off.
  s2.toggleBtn.click();
  assert.equal(s2.attrs.get('data-motion'), undefined);
  assert.equal(s2.btnAttrs.get('aria-pressed'), 'false');
  assert.equal(s2.storageMap.has('arribo_motion'), false);

  // OS reduced motion works even when localStorage throws.
  const s3 = runUtilsSandbox({ osReduced: true, throwStorage: true });
  assert.equal(s3.sandbox.TransitUtils.prefersReducedMotion(), true);
  assert.equal(s3.btnAttrs.get('aria-pressed'), 'true');

  ok('utils.js persists data-motion="reduced", syncs aria-pressed, and handles OS preference without localStorage');
}

console.log('🎉 ALL REDUCED MOTION ASSERTIONS PASSED!');
