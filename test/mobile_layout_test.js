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
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);
const css = fl.readAllCss().replace(/\r\n/g, '\n');
const obs = fl.readConcat([...fl.OBSERVATORI_CORE_FILES, fl.OBSERVATORI_BOOT_FILE]).replace(/\r\n/g, '\n');

// Every @media block with this query, concatenated (a query can appear many
// times in public/css/base.css bundles; a rule may sit in any of them).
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
  assert.ok(/width:\s*var\(--target-size-min\)/.test(rule(m, '.btn-header-nav') || ''), 'header links are 40px (--target-size-min) circles under 768px');
  assert.ok(/display:\s*none/.test(rule(m, '.btn-header-nav span:not(.nav-icon)') || ''), 'and their labels are hidden there');
  ok('header links are icon-only circles on phones, labels hidden');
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
  assert.ok(/#gps-gaps-lines\s*\{\s*display:\s*grid;\s*grid-template-columns:\s*repeat\(4, minmax\(0, 1fr\)\)/.test(css), 'GPS line pills: wrapped 4-column grid of 40px buttons on phones');
  assert.ok(/#gps-gaps-lines \.observatori-pill-btn:first-child\s*\{\s*grid-column:\s*1 \/ -1/.test(css), 'GPS "Totes" button spans the first row on phones');
  assert.ok(/\.incident-filter-options\s*\{\s*display:\s*grid;\s*grid-template-columns:\s*repeat\(4, minmax\(0, 1fr\)\)/.test(css), 'incident line pills: an even 4-column grid on phones');
  assert.ok(/\.incident-filter-options--lines \.incident-filter-pill:first-child\s*\{\s*grid-column:\s*1 \/ -1/.test(css), '"Totes les línies" takes the first row');
  assert.ok(obs.includes('incident-filter-options incident-filter-options--lines') && obs.includes('incident-filter-options incident-filter-options--period'), 'the incident filters use the classes');
  assert.ok(!/<span style="width:8px; height:8px; border-radius:50%; background:\$\{color\}/.test(obs), 'line dots use .line-dot-N, not inline colours');
  ok('filter pills fill even rows on phones (GPS lines and incidents 1 + 4 + 4)');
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
    ['.sources-grid', '340px']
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

// 7. Stop modal flex containment and balanced mobile nav buttons.
{
  const stopModal = allRules(css, '.stop-modal');
  assert.ok(/overflow-y:\s*auto/.test(stopModal), '.stop-modal contains vertical overflow with overflow-y: auto');
  assert.ok(/overflow-x:\s*hidden/.test(stopModal), '.stop-modal contains horizontal overflow with overflow-x: hidden');

  const navBar = rule(css, '.stop-modal-nav-bar') || '';
  assert.ok(/flex-shrink:\s*0/.test(navBar), '.stop-modal-nav-bar does not shrink');

  const fixedSections = rule(css, '.modal-hub-connections,\n.modal-actions-footer-bar') || '';
  assert.ok(/flex-shrink:\s*0/.test(fixedSections), '.modal-hub-connections and .modal-actions-footer-bar do not shrink');

  const navRight = rule(css, '.stop-modal-nav-right') || '';
  assert.ok(/min-width:\s*0/.test(navRight), '.stop-modal-nav-right allows flex shrinking with min-width: 0');

  const navSvg = rule(css, '.btn-stop-nav svg') || '';
  assert.ok(/flex-shrink:\s*0/.test(navSvg), '.btn-stop-nav svg protects chevron icons from shrinking');

  const arrivalsWrap = rule(css, '.stop-modal-arrivals-wrap') || '';
  assert.ok(/display:\s*flex/.test(arrivalsWrap) && /flex-direction:\s*column/.test(arrivalsWrap), '.stop-modal-arrivals-wrap is a flex column');
  assert.ok(/flex:\s*1 1 auto/.test(arrivalsWrap) && /min-height:\s*0/.test(arrivalsWrap), '.stop-modal-arrivals-wrap can shrink to keep footer inside card');

  const depList = rule(css, '.stop-modal-departures-list') || '';
  assert.ok(/flex:\s*1 1 auto/.test(depList) && /min-height:\s*120px/.test(depList), '.stop-modal-departures-list shrinks with 120px minimum height');
  assert.ok(/max-height:\s*280px/.test(depList) && /overflow-y:\s*auto/.test(depList), '.stop-modal-departures-list retains max-height: 280px and internal scrolling');

  const mobile = mediaBlock('(max-width: 640px)');
  const mobilePrev = rule(mobile, '#modal-prev-stop-btn') || '';
  const mobileRight = rule(mobile, '.stop-modal-nav-right') || '';
  const mobileNext = rule(mobile, '.stop-modal-nav-right .btn-stop-nav') || '';
  const mobileBtn = rule(mobile, '.btn-stop-nav') || '';
  const mobileLabel = rule(mobile, '.stop-nav-label') || '';
  assert.ok(/flex:\s*1 1 24px/.test(mobilePrev) && /min-width:\s*0/.test(mobilePrev), '#modal-prev-stop-btn gets balanced flex sizing on mobile');
  assert.ok(/flex:\s*1 1 calc\(56px \+ 0\.35rem\)/.test(mobileRight) && /min-width:\s*0/.test(mobileRight), '.stop-modal-nav-right reserves close-button space for equal prev/next widths on mobile');
  assert.ok(/flex:\s*1 1 0/.test(mobileNext) && /min-width:\s*0/.test(mobileNext), '.stop-modal-nav-right .btn-stop-nav gets balanced flex sizing on mobile');
  assert.ok(/min-height:\s*32px/.test(mobileBtn) && /box-sizing:\s*border-box/.test(mobileBtn), '.btn-stop-nav aligns to 32px height with border-box sizing on mobile');
  assert.ok(/min-width:\s*0/.test(mobileLabel) && /text-overflow:\s*ellipsis/.test(mobileLabel), '.stop-nav-label truncates cleanly on mobile');
  ok('stop modal constrains flex overflow and balances mobile prev/next nav buttons');
}

// 7. Responsive chrome: schedule segment stacking, nav pill underlines,
//    methodology toggle nowrap, icon-free modal search placeholders, and
//    removal of orphaned cookie-banner CSS.
{
  const narrow = mediaBlock('(max-width: 480px)');
  const seg = rule(narrow, '.sched-seg-btn') || '';
  assert.ok(/flex-direction:\s*column/.test(seg), '.sched-seg-btn stacks vertically under 480px');
  assert.ok(/white-space:\s*normal/.test(seg), '.sched-seg-btn allows wrapping under 480px');
  assert.ok(/text-align:\s*center/.test(seg), '.sched-seg-btn centers stacked text under 480px');
  assert.ok(/min-height:\s*36px/.test(seg), '.sched-seg-btn keeps at least 36px height under 480px');

  const navBtn = rule(css, '.btn-header-nav') || '';
  assert.ok(/text-decoration:\s*none/.test(navBtn), '.btn-header-nav suppresses link underlines');
  for (const page of ['public/fonts.html', 'public/sobre.html']) {
    const html = fl.read(page);
    const navLinks = [...html.matchAll(/<a\b[^>]*class="[^"]*\bbtn-header-nav\b[^"]*"[^>]*>/g)];
    assert.equal(navLinks.length, 3, `${page} has 3 .btn-header-nav links`);
    for (const m of navLinks) {
      assert.ok(/\bu-link-plain\b/.test(m[0]), `${page} header nav link includes u-link-plain: ${m[0]}`);
    }
  }

  const methSummary = rule(css, '.observatori-methodology-summary') || '';
  assert.ok(/gap:\s*0\.75rem/.test(methSummary), '.observatori-methodology-summary keeps a gap before the toggle');
  const methTitle = rule(css, '.observatori-methodology-summary-title') || '';
  assert.ok(/min-width:\s*0/.test(methTitle), '.observatori-methodology-summary-title can shrink inside flex row');
  const methArrow = rule(css, '.methodology-arrow') || '';
  assert.ok(/white-space:\s*nowrap/.test(methArrow), '.methodology-arrow does not wrap its chevron');
  assert.ok(/flex-shrink:\s*0/.test(methArrow), '.methodology-arrow does not shrink inside flex row');

  const indexHtml = fl.read('public/index.html');
  for (const id of ['line-picker-search-input', 'disruptions-search-input']) {
    const blockRe = new RegExp(`<div class="line-picker-search-bar[^>]*>\\s*(<svg\\b[^>]*>)[\\s\\S]*?(<input\\b[^>]*id="${id}"[^>]*>)`);
    const m = blockRe.exec(indexHtml);
    assert.ok(m, `public/index.html contains search bar for #${id}`);
    assert.ok(/aria-hidden="true"/.test(m[1]), `#${id} decorative search SVG has aria-hidden="true"`);
    const ph = /placeholder="([^"]*)"/.exec(m[2]);
    assert.ok(ph, `#${id} defines a placeholder`);
    assert.ok(!ph[1].includes('🔍'), `#${id} HTML placeholder omits duplicate search emoji`);
    assert.ok(ph[1].length <= 34, `#${id} HTML placeholder fits 360px modal input (${ph[1].length} chars)`);
  }

  for (const [locale, keys] of [
    ['ca', ['picker.headerSearch']],
    ['es', ['picker.search', 'picker.headerSearch', 'disruptions.searchPlaceholder']],
    ['en', ['picker.search', 'picker.headerSearch', 'disruptions.searchPlaceholder']]
  ]) {
    const src = fl.read(`public/js/i18n/main/${locale}.js`);
    for (const key of keys) {
      const m = new RegExp(`'${key.replace('.', '\\.')}':\\s*"([^"]*)"`).exec(src);
      assert.ok(m, `${locale}.js defines ${key}`);
      assert.ok(!m[1].includes('🔍'), `${locale}.js ${key} omits duplicate search emoji`);
      assert.ok(m[1].length <= 34, `${locale}.js ${key} fits 360px modal input (${m[1].length} chars)`);
    }
  }

  assert.ok(!/\.cookie-banner\b/.test(css), 'orphaned .cookie-banner CSS is removed');
  ok('responsive chrome fixes hold (stacked sched-seg-btn, un-underlined nav pills, nowrap methodology arrow, icon-free modal search, no .cookie-banner CSS)');
}

// 7. /plan mobile overlay stack: map-pick banner clear of zoom controls & location badge,
//    floating routes button raised above Leaflet attribution with semantic tokens,
//    and fixed viewport-anchored autocomplete dropdown.
{
  const m = mediaBlock('(max-width: 768px)');
  const pickBanner = rule(m, '.plan-map-view .plan-map-pick-banner') || '';
  assert.ok(/right:\s*10px/.test(pickBanner) && /max-width:\s*calc\(100%\s*-\s*64px\)/.test(pickBanner),
    '.plan-map-view .plan-map-pick-banner clears left zoom controls on mobile');
  assert.ok(/z-index:\s*1050/.test(pickBanner), '.plan-map-view .plan-map-pick-banner stacks above .user-location-badge');

  const pickCancel = rule(css, '.plan-map-pick-cancel') || '';
  assert.ok(/min-height:\s*var\(--target-size-min\)/.test(pickCancel) && /min-width:\s*var\(--target-size-min\)/.test(pickCancel),
    '.plan-map-pick-cancel meets --target-size-min');

  const suspendRule = rule(m, '#plan-map.is-map-picking .user-location-badge') || '';
  assert.ok(/display:\s*none\s*!important/.test(suspendRule), '#plan-map.is-map-picking hides .user-location-badge');

  const floatBtn = rule(m, '.btn-floating-routes') || '';
  assert.ok(/bottom:\s*44px/.test(floatBtn), '.btn-floating-routes sits clear of .leaflet-control-attribution');
  assert.ok(/background:\s*var\(--action\)/.test(floatBtn) && /color:\s*var\(--on-action\)/.test(floatBtn),
    '.btn-floating-routes uses semantic action tokens');

  const mobileDropdown = rule(m, '.planner-dropdown.is-mobile-overlay') || '';
  assert.ok(/position:\s*fixed/.test(mobileDropdown), '.planner-dropdown.is-mobile-overlay escapes scroll clipping with position: fixed');

  const markerWrap = rule(css, '.custom-itinerary-marker') || '';
  assert.ok(/width:\s*0\s*!important/.test(markerWrap) && /height:\s*0\s*!important/.test(markerWrap),
    '.custom-itinerary-marker uses 0x0 wrapper to prevent horizontal map overflow');

  ok('/plan mobile overlay stack rules hold (banner clearance, floating routes tokens, fixed dropdown, 0x0 marker wrapper)');
}

// Active landing search suggestions must lift .landing-hero-card above the z-index: 520 map HUD pills.
{
  const m = /body\.is-landing-view\s+\.landing-hero-card:has\(\.landing-search-results-dropdown\.active\)\s*\{([^}]*)\}/.exec(css);
  assert.ok(m, 'landing hero card must elevate when .landing-search-results-dropdown.active is open');
  const z = /z-index:\s*(\d+)/.exec(m[1]);
  assert.ok(z && Number(z[1]) > 520 && Number(z[1]) < 1000, `expected hero search overlay z-index between 521 and 999, got ${z && z[1]}`);
  ok('active landing search dropdown lifts .landing-hero-card above map HUD pills and below header');
}

// 8. Short-viewport mobile landscape compaction and aligned sheet drag bounds.
{
  const vm = require('node:vm');
  const mobileCss = fl.read('public/css/screens/line-mobile.css').replace(/\r\n/g, '\n');
  assert.ok(mobileCss.includes('@media (max-height: 500px)'), 'line-mobile.css defines short-viewport @media (max-height: 500px) block');
  const shortBlock = mediaBlock('(max-height: 500px)');
  assert.ok(/--mobile-map-window:\s*clamp\(64px,\s*18vh,\s*96px\)/.test(shortBlock),
    'short-viewport landscape lowers --mobile-map-window below the 160px portrait floor');
  assert.ok(/\.line-selector-card\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\)\s+auto\s+auto/.test(shortBlock),
    'short-viewport landscape arranges .line-selector-card into a single compact row');
  assert.ok(/\.direction-bar\s*\{[^}]*flex-direction:\s*row/.test(shortBlock),
    'short-viewport landscape places .direction-toggle-group beside .direction-bar-end');

  // Behavioral VM test of line-mobile.js drag bounds, ArrowDown, Home, End, pointer drag, and resize re-clamping.
  function runMobileLineVm(init) {
    const props = new Map();
    const bodyClasses = new Set(['is-active-line-view', 'is-mobile-line-view']);
    const listeners = { window: {}, handle: {} };
    const attrs = {};
    let state = { ...init };

    const makeEl = (key) => ({
      hidden: Boolean(state[key]?.hidden),
      dataset: {},
      classList: {
        _set: new Set(),
        add(c) { this._set.add(c); },
        remove(c) { this._set.delete(c); },
        contains(c) { return this._set.has(c); }
      },
      getBoundingClientRect: () => ({ ...(state[key] || { bottom: 0, height: 0 }) }),
      querySelector: () => null,
      appendChild(child) { this._child = child; return child; }
    });

    const handleEl = {
      className: '',
      setAttribute(k, v) { attrs[k] = String(v); },
      getAttribute(k) { return attrs[k] ?? null; },
      addEventListener(type, fn) { (listeners.handle[type] ||= []).push(fn); },
      setPointerCapture() {},
      releasePointerCapture() {}
    };
    const els = {
      header: makeEl('header'),
      dirBar: makeEl('dirBar'),
      mapHeader: makeEl('mapHeader'),
      legend: makeEl('legend'),
      card: makeEl('card')
    };

    const sandbox = {
      TransitApp: function TransitApp() {},
      Number,
      Math,
      Object,
      Array,
      String,
      Boolean,
      parseFloat,
      getComputedStyle: () => {
        const inlineVal = props.get('--mobile-map-window');
        return { marginTop: inlineVal || `${state.cssDefault}px` };
      },
      document: {
        body: {
          dataset: {},
          classList: {
            contains: (c) => bodyClasses.has(c),
            toggle: (c, v) => { if (v) bodyClasses.add(c); else bodyClasses.delete(c); }
          },
          style: {
            setProperty: (k, v) => props.set(k, v),
            getPropertyValue: (k) => props.get(k) || '',
            removeProperty: (k) => props.delete(k)
          }
        },
        getElementById: (id) => (id === 'map-direction-legend' ? els.legend : null),
        querySelector: (sel) => ({
          '.app-header': els.header,
          '#view-active-line .direction-bar': els.dirBar,
          '#view-active-line .map-header': els.mapHeader,
          '#view-active-line .target-card': els.card
        })[sel] || null,
        querySelectorAll: () => [],
        createElement: () => handleEl
      }
    };
    sandbox.window = sandbox.globalThis = sandbox.self = sandbox;
    Object.defineProperties(sandbox, {
      innerHeight: { get: () => state.vh, enumerable: true },
      scrollY: { get: () => state.scrollY || 0, enumerable: true }
    });
    sandbox.matchMedia = () => ({ matches: state.vw <= 1080 });
    sandbox.addEventListener = (type, fn) => { (listeners.window[type] ||= []).push(fn); };

    vm.runInNewContext(fl.read('public/js/screens/main/line-mobile.js'), sandbox);
    const app = new sandbox.TransitApp();
    app.mapController = { invalidateSize() {} };
    app.setupMobileSheetDrag();
    return {
      app,
      props,
      attrs,
      setState(next) {
        state = { ...state, ...next };
        els.legend.hidden = Boolean(state.legend?.hidden);
      },
      fireKey(key) {
        for (const fn of listeners.handle.keydown || []) fn({ key, preventDefault() {} });
      },
      dragBy(dy) {
        for (const fn of listeners.handle.pointerdown || []) fn({ pointerType: 'touch', clientY: 200, pointerId: 1, preventDefault() {} });
        for (const fn of listeners.handle.pointermove || []) fn({ clientY: 200 + dy });
        for (const fn of listeners.handle.pointerup || []) fn({ pointerId: 1 });
      },
      dblclick() {
        for (const fn of listeners.handle.dblclick || []) fn();
      }
    };
  }

  // Landscape 667x375 single-direction and Both-directions
  const vm667 = runMobileLineVm({
    vw: 667, vh: 375, cssDefault: 68,
    header: { bottom: 57, height: 57 },
    dirBar: { bottom: 143, height: 38 },
    mapHeader: { bottom: 173, height: 26 },
    legend: { bottom: 0, height: 0, hidden: true }
  });
  assert.equal(Number(vm667.attrs['aria-valuemin']), 16);
  assert.equal(Number(vm667.attrs['aria-valuenow']), 68);
  assert.equal(Number(vm667.attrs['aria-valuemax']), 122);

  // ArrowDown moves downward (68 -> 100), never snaps upward
  vm667.fireKey('ArrowDown');
  assert.equal(vm667.props.get('--mobile-map-window'), '100px');
  assert.ok(Number(vm667.attrs['aria-valuemin']) <= Number(vm667.attrs['aria-valuenow']) &&
    Number(vm667.attrs['aria-valuenow']) <= Number(vm667.attrs['aria-valuemax']));

  // Home expands cleanly to min (16px)
  vm667.fireKey('Home');
  assert.equal(vm667.props.get('--mobile-map-window'), '16px');

  // Double-click resets inline override and restores default ARIA value
  vm667.dblclick();
  assert.equal(vm667.props.get('--mobile-map-window'), undefined);
  assert.equal(Number(vm667.attrs['aria-valuenow']), 68);

  // Enable Both directions legend -> max shrinks from 122 to 94, downward drag stays >= default
  vm667.setState({ legend: { bottom: 201, height: 24, hidden: false } });
  vm667.app.syncMobileLineMetrics();
  assert.equal(Number(vm667.attrs['aria-valuemax']), 94);
  vm667.dragBy(20);
  assert.equal(vm667.props.get('--mobile-map-window'), '88px');

  // Portrait-to-landscape resize re-clamps stale 360px inline override
  vm667.setState({ vw: 390, vh: 844, cssDefault: 219, dirBar: { bottom: 277, height: 73 }, mapHeader: { bottom: 349, height: 64 }, legend: { bottom: 0, height: 0, hidden: true } });
  vm667.app.syncMobileLineMetrics();
  vm667.fireKey('End');
  assert.equal(vm667.props.get('--mobile-map-window'), '385px');
  vm667.setState({ vw: 844, vh: 390, cssDefault: 70, dirBar: { bottom: 138, height: 38 }, mapHeader: { bottom: 168, height: 26 } });
  vm667.app.syncMobileLineMetrics();
  assert.equal(vm667.props.get('--mobile-map-window'), '142px');
  assert.equal(Number(vm667.attrs['aria-valuemax']), 142);
  assert.equal(Number(vm667.attrs['aria-valuenow']), 142);

  ok('short-viewport mobile landscape compaction and dynamic sheet drag bounds hold');
}

console.log('🎉 ALL MOBILE LAYOUT ASSERTIONS PASSED!');
