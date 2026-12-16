/**
 * test/mobile_layout_test.js
 *
 * Phone-width layout rules that broke without anyone noticing (reported from a
 * phone on 2 Oct 2026). Each was checked in a browser at 412 px; these
 * assertions keep the rules that fix them from being deleted again.
 *  1. Header links shrink to 29px icon circles under 768px; their text label
 *     must be hidden there, or it covers the icons. The rule was removed as
 *     "unused" in faf972c (28 Sep).
 *  2. The hero glow fades to transparent at its own box edges (closest-side),
 *     so no hard green rectangle shows behind the bus.
 *  3. The hero badge wraps on phones instead of running out of the card.
 *  4. Filter pills fill their rows: the GPS map's nine line pills in one row,
 *     the incident filters in an even grid ("Totes les línies", then 4 + 4).
 *  5. The delay investigation's grid column can shrink below its content
 *     (minmax(0, 1fr)) and the trip meta line may break, so the panel stays
 *     inside the screen.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '..');
const read = f => fs.readFileSync(path.join(root, f), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);
const css = ['public/css/base.css', 'public/css/plan.css', 'public/css/dades.css'].map(read).join('\n');
const obs = read('public/js/observatori.js');

// Every @media block with this query, concatenated (a query can appear many
// times in style.css; a rule may sit in any of them).
const mediaBlock = (query) => {
  const blocks = [];
  let at = css.indexOf(`@media ${query} {`);
  while (at >= 0) {
    let depth = 0;
    for (let i = css.indexOf('{', at); i < css.length; i++) {
      if (css[i] === '{') depth++;
      else if (css[i] === '}' && --depth === 0) { blocks.push(css.slice(at, i + 1)); break; }
    }
    at = css.indexOf(`@media ${query} {`, at + 1);
  }
  assert.ok(blocks.length, `missing @media ${query}`);
  return blocks.join('\n');
};
const rule = (scope, selector) => {
  const re = new RegExp(`(^|\\n)\\s*${selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*\\{([^}]*)\\}`);
  const m = re.exec(scope);
  return m ? m[2] : null;
};
const allRules = (scope, selector) => {
  const re = new RegExp(`(^|\\n)\\s*${selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*\\{([^}]*)\\}`, 'g');
  return [...scope.matchAll(re)].map(m => m[2]).join('\n');
};

console.log('🧪 Testing phone-width layout rules...');

// 1. Header labels hidden where the links are icon circles.
{
  const m = mediaBlock('(max-width: 768px)');
  const navRule = rule(m, '.btn-header-nav') || '';
  assert.ok(/width:\s*40px/.test(navRule), 'header links are 40px circles under 768px');
  assert.ok(/height:\s*40px/.test(navRule), 'header links are 40px tall under 768px');
  assert.ok(/display:\s*none/.test(rule(m, '.btn-header-nav span:not(.nav-icon)') || ''), 'and their labels are hidden there');
  ok('header links are 40px icon-only circles on phones, labels hidden');
}

// 2. Hero glow.
{
  const r = rule(css, '.landing-hero-card::before');
  assert.ok(/radial-gradient\(closest-side,/.test(r), 'the glow fades out at its own edges');
  ok('hero glow fades to its edges (no visible rectangle)');
}

// 3. Hero badge wraps on phones.
{
  const r = rule(mediaBlock('(max-width: 640px)'), '.landing-hero-badge');
  assert.ok(/white-space:\s*normal/.test(r) && !/white-space:\s*nowrap/.test(r), 'the badge wraps');
  ok('hero badge wraps inside the card on phones');
}

// 4. Filter pills.
{
  assert.ok(/#gps-gaps-lines\s*\{\s*display:\s*grid;\s*grid-template-columns:\s*auto repeat\(8, minmax\(0, 1fr\)\)/.test(css), 'GPS line pills: one row of nine on phones');
  assert.ok(/\.incident-filter-options\s*\{\s*display:\s*grid;\s*grid-template-columns:\s*repeat\(4, minmax\(0, 1fr\)\)/.test(css), 'incident line pills: an even 4-column grid on phones');
  assert.ok(/\.incident-filter-options--lines \.incident-filter-pill:first-child\s*\{\s*grid-column:\s*1 \/ -1/.test(css), '"Totes les línies" takes the first row');
  assert.ok(obs.includes('incident-filter-options incident-filter-options--lines') && obs.includes('incident-filter-options incident-filter-options--period'), 'the incident filters use the classes');
  assert.ok(!/<span style="width:8px; height:8px; border-radius:50%; background:\$\{color\}/.test(obs), 'line dots use .line-dot-N, not inline colours');
  ok('filter pills fill even rows on phones (GPS lines in one row; incidents 1 + 4 + 4)');
}

// 5. Investigation panel stays inside the screen.
{
  assert.ok(/grid-template-columns:\s*minmax\(0, 1fr\)/.test(rule(css, '.drilldown-layout') || ''), 'the investigation column can shrink');
  assert.ok(!/white-space:\s*nowrap/.test(rule(css, '.drilldown-trip-meta') || ''), 'the trip meta line can break');
  ok('delay investigation fits the screen (shrinkable column, breakable meta)');
}

// 6. 320px reflow: root overflow uses clip, card grids clamp with min(100%, ...),
//    peak-hour header wraps, and map-bus-counter-tag wraps cleanly.
{
  for (const sel of ['html', 'body']) {
    const r = rule(css, sel) || '';
    assert.ok(/overflow-x:\s*clip/.test(r), `${sel} uses overflow-x: clip`);
    assert.ok(!/overflow-x:\s*hidden/.test(r), `${sel} does not use overflow-x: hidden`);
  }

  for (const [sel, minPx] of [
    ['.peak-hours-grid', '310px'],
    ['.landing-lines-grid', '280px'],
    ['.landing-favorites-grid,\n.landing-nearby-grid', '280px'],
    ['.sources-grid', '290px']
  ]) {
    const r = allRules(css, sel);
    assert.ok(r.includes(`minmax(min(100%, ${minPx}), 1fr)`), `${sel} clamps minimum track width with min(100%, ${minPx})`);
  }

  const peakHeader = rule(css, '.peak-hour-header') || '';
  assert.ok(/flex-wrap:\s*wrap/.test(peakHeader) && !/flex-wrap:\s*nowrap/.test(peakHeader), '.peak-hour-header wraps on narrow viewports');

  const tag = rule(css, '.map-bus-counter-tag') || '';
  assert.ok(/min-height:\s*32px/.test(tag) && /height:\s*auto/.test(tag), '.map-bus-counter-tag uses min-height: 32px and height: auto');
  assert.ok(!/max-height:\s*32px/.test(tag), '.map-bus-counter-tag does not cap height at 32px');
  assert.ok(/max-width:\s*100%/.test(tag), '.map-bus-counter-tag clamps max-width to 100%');
  assert.ok(/white-space:\s*normal/.test(tag) && !/white-space:\s*nowrap/.test(tag), '.map-bus-counter-tag allows wrapping');
  ok('320px reflow rules hold (overflow-x: clip, min(100%, ...) grids, wrapping peak-hour header & bus counter tag)');
}

// 7. Unified bottom notice stack & dynamic offset for toasts / floating routes.
{
  const stackRule = rule(css, '.bottom-notice-stack') || '';
  assert.ok(/position:\s*fixed/.test(stackRule), '.bottom-notice-stack is fixed to viewport bottom');
  assert.ok(/display:\s*flex/.test(stackRule) && /flex-direction:\s*column/.test(stackRule), '.bottom-notice-stack stacks children in a flex column');
  assert.ok(/pointer-events:\s*none/.test(stackRule), '.bottom-notice-stack passes pointer events through');
  assert.ok(/env\(safe-area-inset-bottom\)/.test(stackRule), '.bottom-notice-stack respects safe-area-inset-bottom');

  const bannerRule = rule(css, '.connection-banner,\n.update-banner') || '';
  assert.ok(/position:\s*static/.test(bannerRule), '.connection-banner and .update-banner are flow children inside the stack');
  assert.ok(/pointer-events:\s*auto/.test(bannerRule), 'banners accept pointer events');

  const cookieRule = rule(css, '.cookie-banner') || '';
  assert.ok(/position:\s*static/.test(cookieRule), '.cookie-banner is a flow child inside the stack');

  const toastRule = rule(css, '.app-toast-container') || '';
  assert.ok(/var\(--bottom-stack-offset/.test(toastRule), '.app-toast-container offsets above --bottom-stack-offset');

  const floatRule = rule(mediaBlock('(max-width: 768px)'), '.btn-floating-routes') || '';
  assert.ok(/var\(--bottom-stack-offset/.test(floatRule), '.btn-floating-routes offsets above --bottom-stack-offset');

  const pwaJs = read('public/js/pwa.js');
  assert.ok(pwaJs.includes('bottom-notice-stack') && pwaJs.includes('ResizeObserver') && pwaJs.includes('--bottom-stack-offset'),
    'pwa.js mounts banners in .bottom-notice-stack and publishes --bottom-stack-offset via ResizeObserver');

  const sourcesJs = read('public/js/sources.js');
  assert.ok(/TransitPwa\?\.init/.test(sourcesJs), 'sources.js initializes TransitPwa on /fonts');
  ok('bottom notice stack uses flex layout with --bottom-stack-offset and /fonts initializes TransitPwa');
}

console.log('🎉 ALL MOBILE LAYOUT ASSERTIONS PASSED!');
