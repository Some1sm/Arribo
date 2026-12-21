'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');

function loadSharedUtils(extraWindow = {}) {
  const win = {
    location: { origin: 'https://arribo.example', pathname: '/', protocol: 'https:', host: 'arribo.example' },
    navigator: {},
    document: null,
    URLSearchParams,
    setTimeout,
    clearTimeout,
    ...extraWindow
  };
  const ctx = vm.createContext({
    window: win,
    globalThis: win,
    navigator: win.navigator,
    document: win.document,
    URLSearchParams,
    setTimeout,
    clearTimeout,
    console
  });
  for (const rel of [
    'public/js/shared/formatters.js',
    'public/js/shared/clipboard.js',
    'public/js/shared/utils.js'
  ]) {
    vm.runInContext(fs.readFileSync(path.join(ROOT, rel), 'utf8'), ctx, { filename: rel });
  }
  return { win, utils: win.TransitUtils };
}

function makeFakeEl(tag = 'div', id = '') {
  const attrs = new Map();
  const listeners = new Map();
  const classes = new Set();
  const el = {
    tagName: tag.toUpperCase(),
    id,
    className: '',
    hidden: false,
    href: '',
    title: '',
    value: '',
    textContent: '',
    innerHTML: '',
    dataset: {},
    style: {},
    children: [],
    parentNode: null,
    classList: {
      add(...cs) { cs.forEach(c => classes.add(c)); el.className = [...classes].join(' '); },
      remove(...cs) { cs.forEach(c => classes.delete(c)); el.className = [...classes].join(' '); },
      toggle(c, force) {
        const on = force !== undefined ? Boolean(force) : !classes.has(c);
        if (on) classes.add(c); else classes.delete(c);
        el.className = [...classes].join(' ');
        return on;
      },
      contains(c) { return classes.has(c); }
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    appendChild(child) { child.parentNode = el; el.children.push(child); return child; },
    addEventListener(ev, fn) {
      if (!listeners.has(ev)) listeners.set(ev, []);
      listeners.get(ev).push(fn);
    },
    click() {
      if (typeof el.onclick === 'function') el.onclick({ preventDefault() {} });
      for (const fn of (listeners.get('click') || [])) fn({ preventDefault() {}, target: el });
    },
    querySelector(sel) {
      if (sel === '.btn-departures-toggle') return el._toggleBtn || null;
      if (sel === '.departures-rows-wrap') return el._wrap || null;
      return null;
    },
    querySelectorAll() { return []; }
  };
  return el;
}

async function runTests() {
  console.log('🧪 Testing unified stop board, planner handoff, and sharing...');

  // 1. Walking directions Google Maps URLs
  {
    const { utils } = loadSharedUtils();
    assert.equal(
      utils.buildWalkingMapsUrl({ lat: 41.5381, lon: 2.4447, name: 'Plaça Tereses' }),
      'https://www.google.com/maps/dir/?api=1&destination=41.5381,2.4447&travelmode=walking'
    );
    assert.equal(
      utils.buildWalkingMapsUrl({ lat: 0, lon: 2.4447, name: 'Zero Lat' }),
      'https://www.google.com/maps/dir/?api=1&destination=0,2.4447&travelmode=walking',
      'preserves valid zero latitude'
    );
    assert.equal(
      utils.buildWalkingMapsUrl({ lat: 0, lon: 0, name: 'Plaça Nord' }),
      `https://www.google.com/maps/dir/?api=1&destination=${encodeURIComponent('Plaça Nord Mataró')}&travelmode=walking`,
      'falls back to stop name for 0,0 sentinel'
    );
    console.log('  ✓ 1. Walking directions Google Maps URLs verified');
  }

  // 2. Bidirectional /plan handoff URLs
  {
    const { utils } = loadSharedUtils();
    const fromUrl = utils.buildPlanHandoffUrl('from', { id: 'S10', name: 'Estació', lat: 41.533, lon: 2.445 });
    const toUrl = utils.buildPlanHandoffUrl('to', { id: 'S10', name: 'Estació', lat: 41.533, lon: 2.445 });
    const pFrom = new URLSearchParams(fromUrl.split('?')[1]);
    const pTo = new URLSearchParams(toUrl.split('?')[1]);
    assert.equal(pFrom.get('from'), 'Estació');
    assert.equal(pFrom.get('fromId'), 'S10');
    assert.equal(pFrom.get('fromLat'), '41.533');
    assert.equal(pFrom.get('fromLon'), '2.445');
    assert.equal(pTo.get('to'), 'Estació');
    assert.equal(pTo.get('toId'), 'S10');
    assert.equal(pTo.get('toLat'), '41.533');
    assert.equal(pTo.get('toLon'), '2.445');
    const zeroSentinel = utils.buildPlanHandoffUrl('to', { id: 'S11', name: 'Centre', lat: 0, lon: 0 });
    assert.ok(!zeroSentinel.includes('toLat='), 'omits 0,0 sentinel coords');
    console.log('  ✓ 2. Bidirectional /plan handoff URLs verified');
  }

  // 3. Opposite-side stop matching (ID -> normalized name -> nearest within 250m -> null)
  {
    const { utils } = loadSharedUtils();
    const candidates = [
      { id: '201', name: 'Plaça de les Tereses', lat: 41.5401, lon: 2.4449 },
      { id: '202', name: 'Hospital de Mataró', lat: 41.555, lon: 2.43 }
    ];
    assert.equal(utils.findOppositeStop({ id: '202', name: 'Other' }, candidates).id, '202', 'exact ID match');
    assert.equal(utils.findOppositeStop({ id: '999', name: 'Placa de les Tereses!' }, candidates).id, '201', 'normalized name match');
    assert.equal(utils.findOppositeStop({ id: '999', name: 'Different Name', lat: 41.5405, lon: 2.4451 }, candidates).id, '201', 'nearest within 250m');
    assert.equal(utils.findOppositeStop({ id: '999', name: 'Far Away', lat: 41.60, lon: 2.50 }, candidates), null, 'returns null beyond radius');
    console.log('  ✓ 3. Opposite-side stop matching verified');
  }

  // 4. Multi-line stop board merge/sort + concurrency cap + partial failure + filter pills
  {
    const { utils } = loadSharedUtils();
    const merged = utils.sortAndMergeStopDepartures([
      { lineId: '1', lineCode: 'L1', color: '#e11d48', departures: [{ minutesAway: 8, destination: 'Hospital', tripId: 't1' }] },
      { lineId: '2', lineCode: 'L2', color: '#0284c7', departures: [{ minutesAway: 3, destination: 'Cirera', tripId: 't2' }] }
    ]);
    assert.equal(merged.length, 2);
    assert.equal(merged[0].lineId, 'L2', 'sorted earliest arrival first');
    assert.equal(merged[0].lineColor, '#0284c7', 'preserves line badge color');
    assert.equal(merged[1].lineId, 'L1');

    // Behavioral VM test of stop-modal-board.js concurrency cap (<= 3) and partial failure note
    const domById = new Map([
      ['modal-line-filters', makeFakeEl('div', 'modal-line-filters')],
      ['modal-departures-list', makeFakeEl('div', 'modal-departures-list')],
      ['modal-departures-count-badge', makeFakeEl('span', 'modal-departures-count-badge')],
      ['modal-partial-note', makeFakeEl('div', 'modal-partial-note')]
    ]);
    const doc = {
      getElementById: (id) => domById.get(id) || null,
      createElement: (tag) => makeFakeEl(tag)
    };
    const win = {
      TransitUtils: {
        ...utils,
        t: (k, p) => (p ? `${k}:${JSON.stringify(p)}` : k)
      },
      document: doc,
      location: { origin: 'https://arribo.example', pathname: '/' }
    };
    function TransitApp() {}
    const ctx = vm.createContext({ window: win, document: doc, TransitApp, URLSearchParams, console });
    vm.runInContext(fs.readFileSync(path.join(ROOT, 'public/js/screens/main/stop-modal-board.js'), 'utf8'), ctx);

    let inFlight = 0;
    let maxInFlight = 0;
    const app = new TransitApp();
    app.esc = (s) => String(s ?? '');
    app.buildDepartureRowsHtml = (rows) => rows.map(r => `[${r.lineId}:${r.minutesAway}m]`).join('');
    app.applyBadgeColors = () => {};
    app._hubConnSeq = 1;
    app._createRequest = () => ({
      cancel() {},
      async json(url) {
        inFlight++;
        maxInFlight = Math.max(maxInFlight, inFlight);
        await new Promise(r => setTimeout(r, 10));
        inFlight--;
        if (url.includes('/line/FAIL/')) throw new Error('upstream 502');
        return { success: true, data: { departures: [{ minutesAway: 2, destination: 'Centre', tripId: url }] } };
      }
    });
    const conns = [
      { lineId: '2', code: 'L2', color: '#0284c7', stopId: 'S2' },
      { lineId: '3', code: 'L3', color: '#16a34a', stopId: 'S3' },
      { lineId: 'FAIL', code: 'E11.1', color: '#d97706', stopId: 'S4' },
      { lineId: '5', code: 'L5', color: '#7c3aed', stopId: 'S5' },
      { lineId: '6', code: 'L6', color: '#db2777', stopId: 'S6' }
    ];
    app._modalBoard = {
      reqSeq: 1, stopId: 'S1', currIndex: 0, stopsList: [{ id: 'S1', seq: 1 }], currStop: { id: 'S1' },
      primaryLine: { lineId: '1', code: 'L1', color: '#e11d48', textColor: '' },
      primaryDeps: [{ minutesAway: 5, destination: 'Hospital', tripId: 'p1' }],
      hubLines: conns, hubDepsByLine: new Map(), failedLines: [], filterLineId: 'all'
    };
    app._renderModalLineFilters();
    await app._fetchHubLineDepartures(conns, 1);

    assert.ok(maxInFlight <= 3 && maxInFlight >= 2, `concurrency capped at 3 (observed max ${maxInFlight})`);
    const partialNote = domById.get('modal-partial-note');
    assert.equal(partialNote.hidden, false, 'shows partial failure note');
    assert.ok(partialNote.textContent.includes('E11.1'), 'lists failed connecting line');
    const listEl = domById.get('modal-departures-list');
    assert.ok(listEl.innerHTML.includes('[L2:2m]') && listEl.innerHTML.includes('[L1:5m]'), 'merges primary + hub departures');

    app.setModalLineFilter('2');
    assert.ok(listEl.innerHTML.includes('[L2:2m]') && !listEl.innerHTML.includes('[L1:5m]'), 'filters in-place to L2');
    app.setModalLineFilter('all');
    assert.ok(listEl.innerHTML.includes('[L1:5m]'), 'restores All lines view');
    console.log('  ✓ 4. Multi-line stop modal merge, concurrency cap, partial error, and filter pills verified');
  }

  // 5. Shared Web Share + clipboard fallback without mobile UA regex
  {
    let sharedPayload = null;
    const toasts = [];
    const { utils } = loadSharedUtils({
      navigator: {
        userAgent: 'Mozilla/5.0 (X11; Linux x86_64)',
        share: async (payload) => { sharedPayload = payload; }
      }
    });
    const res = await utils.shareContent({
      title: 'Arribo!', text: 'Test', url: 'https://arribo.example/#l1?dir=0&stop=10',
      onToast: (m) => toasts.push(m), sharedMessage: 'Shared!', copiedMessage: 'Copied!'
    });
    assert.equal(res, 'shared', 'uses navigator.share directly on desktop UA when available');
    assert.equal(sharedPayload.url, 'https://arribo.example/#l1?dir=0&stop=10');
    assert.deepEqual(toasts, ['Shared!']);

    // AbortError must not fall back to clipboard
    let copiedCount = 0;
    const { utils: abortUtils } = loadSharedUtils({
      navigator: { share: async () => { const e = new Error('cancel'); e.name = 'AbortError'; throw e; } }
    });
    const abortRes = await abortUtils.shareContent({
      url: 'https://arribo.example/', copyFn: () => { copiedCount++; }
    });
    assert.equal(abortRes, 'aborted');
    assert.equal(copiedCount, 0);

    // Without navigator.share -> falls back to clipboard
    let copiedText = '';
    const { utils: clipUtils } = loadSharedUtils({ navigator: {} });
    const clipRes = await clipUtils.shareContent({
      url: 'https://arribo.example/plan?from=A&to=B',
      clipboardText: 'Trip https://arribo.example/plan?from=A&to=B',
      copyFn: (txt) => { copiedText = txt; }
    });
    assert.equal(clipRes, 'copied');
    assert.equal(copiedText, 'Trip https://arribo.example/plan?from=A&to=B');
    console.log('  ✓ 5. Capability-based Web Share + clipboard fallback verified');
  }

  // 6. Full /plan URL persistence & hydration
  {
    const { utils } = loadSharedUtils();
    const url = utils.buildPlanUrl('/plan', {
      from: 'Plaça Tereses', to: 'Estació Mataró',
      fromId: 'S1', toId: 'S2',
      fromLat: 41.5381, fromLon: 2.4447, toLat: 41.533, toLon: 2.445,
      preference: 'least_walking', timeMode: 'future',
      departureTime: '08:30', departureDate: '2026-12-22', itin: 2
    });
    const qs = new URLSearchParams(url.split('?')[1]);
    assert.equal(qs.get('from'), 'Plaça Tereses');
    assert.equal(qs.get('to'), 'Estació Mataró');
    assert.equal(qs.get('fromId'), 'S1');
    assert.equal(qs.get('toId'), 'S2');
    assert.equal(qs.get('fromLat'), '41.5381');
    assert.equal(qs.get('toLon'), '2.445');
    assert.equal(qs.get('preference'), 'least_walking');
    assert.equal(qs.get('departureTime'), '08:30');
    assert.equal(qs.get('departureDate'), '2026-12-22');
    assert.equal(qs.get('itin'), '2');

    // Hydrate via PlannerPageApp.prototype.checkUrlParams
    const originEl = makeFakeEl('input', 'page-planner-origin');
    const destEl = makeFakeEl('input', 'page-planner-dest');
    const timeEl = makeFakeEl('input', 'plan-time-val');
    const dateEl = makeFakeEl('input', 'plan-date-val');
    const timeBox = makeFakeEl('div', 'planner-time-inputs');
    const prefPill1 = makeFakeEl('button'); prefPill1.dataset.pref = 'fastest';
    const prefPill2 = makeFakeEl('button'); prefPill2.dataset.pref = 'least_walking';
    const domMap = new Map([
      ['page-planner-origin', originEl], ['page-planner-dest', destEl],
      ['plan-time-val', timeEl], ['plan-date-val', dateEl], ['planner-time-inputs', timeBox]
    ]);
    const doc = {
      getElementById: (id) => domMap.get(id) || null,
      querySelectorAll: (sel) => sel === '.plan-pref-pill' ? [prefPill1, prefPill2] : []
    };
    const win = { location: { search: `?${url.split('?')[1]}`, pathname: '/plan' }, TransitUtils: utils, document: doc };
    const ctx = vm.createContext({ window: win, document: doc, URLSearchParams, console });
    vm.runInContext(fs.readFileSync(path.join(ROOT, 'public/js/screens/planner/planner-core.js'), 'utf8'), ctx);
    let searchedIdx = null;
    const planner = Object.create(win.PlannerPageApp.prototype);
    planner.runSearch = (idx) => { searchedIdx = idx; };
    planner.checkUrlParams();

    assert.equal(originEl.value, 'Plaça Tereses');
    assert.equal(originEl.dataset.stopId, 'S1');
    assert.equal(originEl.dataset.lat, '41.5381');
    assert.equal(destEl.dataset.stopId, 'S2');
    assert.equal(destEl.dataset.lon, '2.445');
    assert.equal(planner.selectedPreference, 'least_walking');
    assert.equal(prefPill2.getAttribute('aria-pressed'), 'true');
    assert.equal(planner.timeMode, 'future');
    assert.equal(timeEl.value, '08:30');
    assert.equal(dateEl.value, '2026-12-22');
    assert.equal(searchedIdx, 2);
    console.log('  ✓ 6. Full /plan URL persistence & hydration verified');
  }

  // 7. Configurable departures limit (5 bus / 12 rail) + Show more/less toggle
  {
    const { utils } = loadSharedUtils();
    const container = makeFakeEl('div', 'target-departures-list');
    const badge = makeFakeEl('span', 'target-dep-count');
    const doc = { getElementById: (id) => (id === 'target-departures-list' ? container : id === 'target-dep-count' ? badge : null) };
    const win = { TransitUtils: { ...utils, t: (k, p) => (p ? `${k}:${JSON.stringify(p)}` : k) }, document: doc };
    function TransitApp() {}
    const ctx = vm.createContext({ window: win, document: doc, TransitApp, console });
    vm.runInContext(fs.readFileSync(path.join(ROOT, 'public/js/screens/main/departures.js'), 'utf8'), ctx);
    const app = new TransitApp();
    app.esc = (s) => String(s ?? '');
    app.activeLineId = '1';
    app.targetStopId = 'S1';
    app.buildDepartureRowsHtml = (rows) => rows.map((_, i) => `<div class="row">${i}</div>`).join('');
    const deps = Array.from({ length: 8 }, (_, i) => ({ minutesAway: i + 1 }));

    const toggleBtn = makeFakeEl('button');
    container._toggleBtn = toggleBtn;
    app.renderDeparturesInto('target-departures-list', 'target-dep-count', deps);
    assert.equal((container.innerHTML.match(/class="row"/g) || []).length, 5, 'defaults to 5 rows for bus');
    assert.ok(container.innerHTML.includes('dep.showMore:{"n":3}'), 'renders Show more (+3) toggle');
    toggleBtn.click();
    assert.equal((container.innerHTML.match(/class="row"/g) || []).length, 8, 'expands to all 8 rows');
    assert.ok(container.innerHTML.includes('dep.showLess'), 'switches toggle to Show less');
    toggleBtn.click();
    assert.equal((container.innerHTML.match(/class="row"/g) || []).length, 5, 'collapses back to 5 rows');

    app.activeLineId = 'rodalies:R1';
    const railDeps = Array.from({ length: 15 }, (_, i) => ({ minutesAway: i + 1 }));
    app.renderDeparturesInto('target-departures-list', 'target-dep-count', railDeps);
    assert.equal((container.innerHTML.match(/class="row"/g) || []).length, 12, 'defaults to 12 rows for rail');
    console.log('  ✓ 7. Configurable departures limit (5 bus / 12 rail) + Show more/less toggle verified');
  }

  console.log('🎉 ALL UNIFIED STOP BOARD, PLANNER HANDOFF & SHARING TESTS PASSED!');
}

runTests().catch((err) => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
