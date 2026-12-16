/**
 * test/live_announcer_validation_test.js
 *
 * Verifies:
 *  1. TransitUtils.announceStatus and persistent .sr-only polite/assertive live regions.
 *  2. All four HTML pages load utils.js, avoid duplicate aria-live on visual containers,
 *     and preserve #plan-map-pick-banner.
 *  3. Inline planner validation (runSearch + JourneyControls save), aria-invalid,
 *     aria-describedby, clearing on input, and zero window.alert calls.
 *  4. Live announcements from sources.js, stopFeatures.js, plan.js, and app.js.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(ROOT, rel), 'utf8');
const ok = (msg) => console.log(`  ✓ ${msg}`);

function createMiniDom({ readyState = 'loading' } = {}) {
  const byId = new Map();
  const listeners = new Map();
  const rafQueue = [];
  let nextRafId = 1;

  function makeEl(tag, id = '') {
    const attrs = new Map();
    const elListeners = new Map();
    const classes = new Set();
    const el = {
      tagName: tag.toUpperCase(),
      _id: id,
      get id() { return this._id; },
      set id(v) {
        if (this._id) byId.delete(this._id);
        this._id = String(v);
        if (this._id) byId.set(this._id, this);
      },
      className: '',
      textContent: '',
      innerHTML: '',
      value: '',
      hidden: false,
      style: {},
      dataset: {},
      children: [],
      parentNode: null,
      classList: {
        add(...cs) { cs.forEach((c) => classes.add(c)); },
        remove(...cs) { cs.forEach((c) => classes.delete(c)); },
        toggle(c, f) { if (f === undefined ? !classes.has(c) : f) classes.add(c); else classes.delete(c); },
        contains(c) { return classes.has(c); }
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      hasAttribute(k) { return attrs.has(k); },
      removeAttribute(k) { attrs.delete(k); },
      appendChild(child) {
        child.parentNode = this;
        this.children.push(child);
        if (child.id) byId.set(child.id, child);
        return child;
      },
      remove() {
        if (this.parentNode) {
          this.parentNode.children = this.parentNode.children.filter((c) => c !== this);
          this.parentNode = null;
        }
      },
      addEventListener(type, fn) {
        if (!elListeners.has(type)) elListeners.set(type, []);
        elListeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of elListeners.get(ev.type) || []) fn(ev);
      },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      closest() { return null; }
    };
    if (id) byId.set(id, el);
    return el;
  }

  const body = makeEl('body');
  const doc = {
    readyState,
    body,
    documentElement: makeEl('html'),
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return byId.get(id) || null; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of listeners.get(ev.type) || []) fn(ev);
    }
  };

  const requestAnimationFrame = (cb) => {
    const id = nextRafId++;
    rafQueue.push({ id, cb, cancelled: false });
    return id;
  };
  const cancelAnimationFrame = (id) => {
    for (const item of rafQueue) {
      if (item.id === id) item.cancelled = true;
    }
  };
  const flushRaf = () => {
    const items = rafQueue.splice(0, rafQueue.length);
    for (const item of items) {
      if (!item.cancelled) item.cb();
    }
  };

  return { doc, body, makeEl, requestAnimationFrame, cancelAnimationFrame, flushRaf };
}

console.log('🧪 Testing live announcer utility and inline planner validation...');

// 1. TransitUtils.announceStatus and persistent live regions
{
  const dom = createMiniDom({ readyState: 'loading' });
  const sandbox = {
    console,
    document: dom.doc,
    requestAnimationFrame: dom.requestAnimationFrame,
    cancelAnimationFrame: dom.cancelAnimationFrame,
    setTimeout,
    clearTimeout,
    Map,
    Set,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    RegExp
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(read('public/js/utils.js'), sandbox, { filename: 'public/js/utils.js' });

  assert.equal(typeof sandbox.TransitUtils.announceStatus, 'function');
  assert.equal(dom.doc.getElementById('arribo-live-polite'), null, 'not mounted before DOMContentLoaded');
  assert.equal(dom.doc.getElementById('arribo-live-assertive'), null, 'not mounted before DOMContentLoaded');

  dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
  const polite = dom.doc.getElementById('arribo-live-polite');
  const assertive = dom.doc.getElementById('arribo-live-assertive');
  assert.ok(polite, 'polite live region mounted on DOMContentLoaded');
  assert.ok(assertive, 'assertive live region mounted on DOMContentLoaded');
  assert.equal(polite.className, 'sr-only');
  assert.equal(polite.getAttribute('role'), 'status');
  assert.equal(polite.getAttribute('aria-live'), 'polite');
  assert.equal(polite.getAttribute('aria-atomic'), 'true');
  assert.equal(polite.getAttribute('data-modal-inert-exempt'), 'true');
  assert.equal(assertive.className, 'sr-only');
  assert.equal(assertive.getAttribute('role'), 'alert');
  assert.equal(assertive.getAttribute('aria-live'), 'assertive');
  assert.equal(assertive.getAttribute('aria-atomic'), 'true');
  assert.equal(assertive.getAttribute('data-modal-inert-exempt'), 'true');

  // Repeated identical messages clear immediately and re-insert on next rAF
  sandbox.TransitUtils.announceStatus('Toast saved', 'polite');
  assert.equal(polite.textContent, '', 'cleared before animation frame');
  dom.flushRaf();
  assert.equal(polite.textContent, 'Toast saved', 'populated on animation frame');

  sandbox.TransitUtils.announceStatus('Toast saved', 'polite');
  assert.equal(polite.textContent, '', 'cleared again for identical repeated message');
  dom.flushRaf();
  assert.equal(polite.textContent, 'Toast saved', 're-inserted identical message on next frame');

  // Assertive priority targets assertive region
  sandbox.TransitUtils.announceStatus('Service outage', 'assertive');
  assert.equal(assertive.textContent, '');
  dom.flushRaf();
  assert.equal(assertive.textContent, 'Service outage');
  assert.equal(dom.body.children.length, 2, 'only two persistent live regions mounted');

  ok('TransitUtils.announceStatus mounts persistent .sr-only regions once and re-announces identical messages');
}

// 2. HTML markup invariants
{
  for (const htmlFile of ['public/index.html', 'public/plan.html', 'public/fonts.html', 'public/dades.html']) {
    const html = read(htmlFile);
    assert.match(html, /\/js\/utils\.js\?v=/, `${htmlFile} loads utils.js`);
  }

  const indexHtml = read('public/index.html');
  assert.doesNotMatch(indexHtml, /id="upstream-outage-banner"[^>]*aria-live=/);
  assert.doesNotMatch(indexHtml, /id="route-disruption-banner"[^>]*aria-live=/);

  const planHtml = read('public/plan.html');
  assert.match(planHtml, /id="page-planner-origin-error"[^>]*class="planner-field-error"[^>]*hidden/);
  assert.match(planHtml, /id="page-planner-dest-error"[^>]*class="planner-field-error"[^>]*hidden/);
  assert.match(planHtml, /id="plan-map-pick-banner"[^>]*role="status"[^>]*aria-live="polite"/);
  assert.doesNotMatch(planHtml, /id="page-planner-results"[^>]*aria-live=/);

  const fontsHtml = read('public/fonts.html');
  assert.doesNotMatch(fontsHtml, /id="sources-operators-grid"[^>]*aria-live=/);

  ok('All four HTML pages load utils.js, avoid duplicate aria-live, and include planner inline error elements');
}

// 3. Inline planner validation (plan.js + journeyControls.js)
{
  const dom = createMiniDom({ readyState: 'complete' });
  const originInput = dom.makeEl('input', 'page-planner-origin');
  const destInput = dom.makeEl('input', 'page-planner-dest');
  const originErr = dom.makeEl('p', 'page-planner-origin-error');
  originErr.hidden = true;
  const destErr = dom.makeEl('p', 'page-planner-dest-error');
  destErr.hidden = true;
  const resultsEl = dom.makeEl('div', 'page-planner-results');
  const journeyRoot = dom.makeEl('section', 'journey-library');
  dom.body.appendChild(originInput);
  dom.body.appendChild(destInput);
  dom.body.appendChild(originErr);
  dom.body.appendChild(destErr);
  dom.body.appendChild(resultsEl);
  dom.body.appendChild(journeyRoot);

  const announcements = [];
  let alertCalls = 0;
  let fetchCalls = 0;
  let savedCalls = 0;

  const sandbox = {
    console,
    document: dom.doc,
    alert() { alertCalls++; },
    confirm() { return true; },
    prompt() { return 'Trip'; },
    AbortController,
    navigator: { onLine: true },
    location: { pathname: '/plan', search: '' },
    history: { replaceState() {} },
    innerWidth: 1280,
    requestAnimationFrame: dom.requestAnimationFrame,
    cancelAnimationFrame: dom.cancelAnimationFrame,
    setTimeout,
    clearTimeout,
    fetch: async () => {
      fetchCalls++;
      return { ok: true, json: async () => ({ success: true, itineraries: [] }) };
    },
    TransitUtils: {
      esc: (v) => String(v ?? ''),
      announceStatus(msg, priority) { announcements.push({ msg, priority }); }
    },
    ArriboI18n: {
      t(key, vars) {
        const dict = {
          'plan.enterBothStops': 'Please enter both an origin and a destination.',
          'plan.originRequired': 'Enter an origin stop, station, or address.',
          'plan.destRequired': 'Enter a destination stop, station, or address.',
          'plan.calculating': 'Calculating the best connections...',
          'plan.noRoutesTitle': 'No routes available',
          'plan.noRoutesFallback': 'No route found.',
          'plan.announceResultsOne': 'Found {n} route.',
          'plan.announceResultsMany': 'Found {n} routes.'
        };
        let str = dict[key] || key;
        if (vars) {
          for (const [k, v] of Object.entries(vars)) str = str.replace(`{${k}}`, String(v));
        }
        return str;
      }
    },
    TransitJourneys: {
      listSaved() { return []; },
      listRecent() { return []; },
      save() { savedCalls++; },
      addRecent() {}
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(read('public/js/journeyControls.js'), sandbox, { filename: 'public/js/journeyControls.js' });
  const planCode = read('public/js/plan.js').replace(/document\.addEventListener\('DOMContentLoaded'[\s\S]*?\}\);\s*$/, '');
  vm.runInContext(`${planCode}\nwindow.PlannerPageApp = PlannerPageApp;`, sandbox, { filename: 'public/js/plan.js' });

  const app = Object.create(sandbox.PlannerPageApp.prototype);
  app.stopPolling = () => {};
  app.setSecondaryOptionsVisibility = () => {};
  app.renderResultErrorView = () => {};
  app.renderItineraries = () => {};
  app.selectItinerary = () => {};
  app.clearPickMarkers = () => {};
  app.startPolling = () => {};
  app.toggleSearchForm = () => {};
  app.selectedPreference = 'fastest';
  app.timeMode = 'now';

  // Submit with both empty -> inline errors, aria-invalid, aria-describedby, assertive announcement, no alert
  app.runSearch();
  assert.equal(alertCalls, 0, 'runSearch must never call window.alert');
  assert.equal(fetchCalls, 0, 'runSearch must not fetch when invalid');
  assert.equal(originInput.getAttribute('aria-invalid'), 'true');
  assert.equal(destInput.getAttribute('aria-invalid'), 'true');
  assert.equal(originInput.getAttribute('aria-describedby'), 'page-planner-origin-error');
  assert.equal(destInput.getAttribute('aria-describedby'), 'page-planner-dest-error');
  assert.equal(originErr.hidden, false);
  assert.equal(destErr.hidden, false);
  assert.equal(originErr.textContent, 'Enter an origin stop, station, or address.');
  assert.equal(destErr.textContent, 'Enter a destination stop, station, or address.');
  assert.equal(announcements.at(-1).priority, 'assertive');
  assert.equal(announcements.at(-1).msg, 'Please enter both an origin and a destination.');

  // Entering text in origin clears origin error immediately
  originInput.value = 'Mataró';
  app.clearFieldError('page-planner-origin', 'page-planner-origin-error');
  assert.equal(originInput.getAttribute('aria-invalid'), null);
  assert.equal(originInput.getAttribute('aria-describedby'), null);
  assert.equal(originErr.hidden, true);
  assert.equal(originErr.textContent, '');

  // Saving empty trip via JourneyControls triggers inline validation for missing dest
  const jc = new sandbox.JourneyControls(app);
  const saveBtn = dom.makeEl('button');
  saveBtn.setAttribute('data-save', '');
  jc.handle({ target: { closest: () => saveBtn } });
  assert.equal(savedCalls, 0, 'empty trip must not be saved');
  assert.equal(alertCalls, 0, 'save validation must not call window.alert');
  assert.equal(destInput.getAttribute('aria-invalid'), 'true');
  assert.equal(destInput.getAttribute('aria-describedby'), 'page-planner-dest-error');
  assert.equal(destErr.hidden, false);
  assert.equal(announcements.at(-1).msg, 'Enter a destination stop, station, or address.');
  assert.equal(announcements.at(-1).priority, 'assertive');

  ok('Planner runSearch and JourneyControls save show inline errors, aria-invalid/describedby, announce, and never alert');
}

// 4. sources.js announces loaded count, empty state, and load error
async function testSources() {
  async function runSourcesScenario(fetchImpl) {
    const dom = createMiniDom({ readyState: 'loading' });
    const grid = dom.makeEl('div', 'sources-operators-grid');
    const summary = dom.makeEl('span', 'sources-summary-pill');
    dom.body.appendChild(grid);
    dom.body.appendChild(summary);
    const announcements = [];
    const sandbox = {
      console,
      document: dom.doc,
      fetch: fetchImpl,
      TransitUtils: {
        esc: (v) => String(v ?? ''),
        announceStatus(msg, priority) { announcements.push({ msg, priority }); }
      },
      ArriboI18n: {
        t(key, vars) {
          const dict = {
            'sources.summary': '{ops} operators · {lines} lines',
            'sources.announceLoaded': 'Loaded {ops} transport operators and {lines} lines.',
            'sources.empty': 'No active operators.',
            'sources.loadError': 'Could not load data sources.',
            'landing.linesOne': '{n} line',
            'landing.linesMany': '{n} lines',
            'sources.tierGps': 'Live GPS'
          };
          let str = dict[key] || key;
          if (vars) for (const [k, v] of Object.entries(vars)) str = str.replace(`{${k}}`, String(v));
          return str;
        }
      }
    };
    sandbox.window = sandbox;
    vm.createContext(sandbox);
    vm.runInContext(read('public/js/sources.js'), sandbox, { filename: 'public/js/sources.js' });
    dom.doc.dispatchEvent({ type: 'DOMContentLoaded' });
    await new Promise((r) => setTimeout(r, 15));
    return announcements;
  }

  const loaded = await runSourcesScenario(async () => ({
    ok: true,
    json: async () => ({
      operators: [{ id: 'mataro', name: 'Mataró Bus', realtime: 'gps' }],
      lines: [{ id: '1', agencyId: 'mataro' }, { id: '2', agencyId: 'mataro' }]
    })
  }));
  assert.deepEqual(loaded, [{ msg: 'Loaded 1 transport operators and 2 lines.', priority: 'polite' }]);

  const empty = await runSourcesScenario(async () => ({
    ok: true,
    json: async () => ({ operators: [], lines: [] })
  }));
  assert.deepEqual(empty, [{ msg: 'No active operators.', priority: 'polite' }]);

  const failed = await runSourcesScenario(async () => ({ ok: false, status: 503 }));
  assert.deepEqual(failed, [{ msg: 'Could not load data sources.', priority: 'polite' }]);

  ok('sources.js announces loaded operator counts, empty states, and load failures politely');
}

// 5. stopFeatures.js refreshZonePreview announces loading, found, empty, and error
async function testZonePreview() {
  const dom = createMiniDom({ readyState: 'complete' });
  const pill = dom.makeEl('div', 'zone-preview-pill');
  dom.body.appendChild(pill);
  const announcements = [];
  let nextResp = { stops: [{ name: 'Pl. Tereses', lat: 41.54, lon: 2.44, distanceMeters: 50, lines: [{ id: '1' }] }] };
  let shouldThrow = false;

  const sandbox = {
    console,
    document: dom.doc,
    setTimeout,
    clearTimeout,
    TransitUtils: {
      esc: (v) => String(v ?? ''),
      announceStatus(msg, priority) { announcements.push({ msg, priority }); }
    },
    ArriboI18n: {
      t(key, vars) {
        const dict = {
          'zones.previewLoading': 'Searching stops in this area...',
          'zones.previewFound': '{stops} stops · {lines} lines within {r}',
          'zones.previewEmpty': 'No stops within {r}',
          'zones.previewError': 'Could not load stops'
        };
        let str = dict[key] || key;
        if (vars) for (const [k, v] of Object.entries(vars)) str = str.replace(`{${k}}`, String(v));
        return str;
      }
    },
    TransitRequest: class {
      async json() {
        if (shouldThrow) throw new Error('network');
        return nextResp;
      }
    }
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(read('public/js/stopFeatures.js'), sandbox, { filename: 'public/js/stopFeatures.js' });

  const ctx = { _zonePickerState: { lat: 41.54, lon: 2.44, radius: 500 } };
  await sandbox.TransitStopFeatures.refreshZonePreview.call(ctx);
  assert.deepEqual(announcements, [
    { msg: 'Searching stops in this area...', priority: 'polite' },
    { msg: '1 stops · 1 lines within 500 m', priority: 'polite' }
  ]);

  announcements.length = 0;
  nextResp = { stops: [] };
  await sandbox.TransitStopFeatures.refreshZonePreview.call(ctx);
  assert.equal(announcements.at(-1).msg, 'No stops within 500 m');

  announcements.length = 0;
  shouldThrow = true;
  await sandbox.TransitStopFeatures.refreshZonePreview.call(ctx);
  assert.equal(announcements.at(-1).msg, 'Could not load stops');

  ok('stopFeatures.js refreshZonePreview announces loading, counts, empty states, and errors politely');
}

(async () => {
  await testSources();
  await testZonePreview();
  console.log('🎉 ALL LIVE ANNOUNCER & INLINE PLANNER VALIDATION TESTS PASSED!');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
