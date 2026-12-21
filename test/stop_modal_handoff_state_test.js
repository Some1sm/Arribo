'use strict';

/**
 * test/stop_modal_handoff_state_test.js
 *
 * Verifies stop modal transfer handoffs, footer action synchronization
 * (proximity alarm, Google Maps fallback, plan-from link), and deferred
 * hub connection loading with stale-response protection.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add: (...cls) => cls.forEach(c => set.add(c)),
    remove: (...cls) => cls.forEach(c => set.delete(c)),
    contains: c => set.has(c),
    toggle(c, force) {
      if (force === undefined) {
        if (set.has(c)) { set.delete(c); return false; }
        set.add(c);
        return true;
      }
      if (force) { set.add(c); return true; }
      set.delete(c);
      return false;
    }
  };
}

function makeEl(tag, id = '') {
  const attrs = new Map();
  const listeners = new Map();
  const el = {
    tagName: tag.toUpperCase(),
    id,
    className: '',
    href: '',
    title: '',
    textContent: '',
    hidden: false,
    disabled: false,
    onclick: null,
    style: {},
    children: [],
    classList: makeClassList(),
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    appendChild(child) { this.children.push(child); return child; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    click() {
      let prevented = false;
      const evt = { target: el, preventDefault() { prevented = true; } };
      if (typeof el.onclick === 'function') el.onclick(evt);
      for (const fn of listeners.get('click') || []) fn(evt);
      return prevented;
    },
    querySelector() { return null; }
  };
  Object.defineProperty(el, 'innerHTML', {
    get() { return el._html || ''; },
    set(val) {
      el._html = String(val);
      el.children = [];
    }
  });
  return el;
}

function findAllByClass(root, cls, out = []) {
  if ((root.className || '').split(/\s+/).includes(cls)) out.push(root);
  for (const ch of root.children || []) findAllByClass(ch, cls, out);
  return out;
}

function createHarness() {
  const elements = new Map();
  const register = (id, tag = 'div') => {
    const el = makeEl(tag, id);
    elements.set(id, el);
    return el;
  };

  register('stop-modal-backdrop');
  register('modal-stop-title', 'h3');
  register('modal-stop-subtitle', 'p');
  register('modal-departures-list');
  register('modal-departures-count-badge', 'span');
  register('modal-set-target-btn', 'button');
  register('modal-prev-stop-btn', 'button');
  register('modal-prev-stop-name', 'span');
  register('modal-next-stop-btn', 'button');
  register('modal-next-stop-name', 'span');
  register('modal-stop-seq-badge', 'span');
  register('modal-toggle-fav-btn', 'button');
  register('modal-footer-fav-btn', 'button');
  register('modal-proximity-alarm-btn', 'button');
  register('modal-alarm-btn-text', 'span');
  register('modal-plan-from-link', 'a');
  register('modal-maps-link', 'a');
  register('modal-hub-connections', 'div');

  const doc = {
    getElementById: id => elements.get(id) || null,
    createElement: tag => makeEl(tag)
  };

  const t = (key, params = {}) => {
    const table = {
      'stop.fallbackName': 'Parada',
      'stop.loadDepartures': 'Carregant...',
      'stop.planTitle': "Planificar ruta des d'aquesta parada",
      'stop.planFrom': 'Planificar ruta des de {name}',
      'modal.none': 'Cap sortida prevista',
      'modal.alarmOn': 'Alarma Activada',
      'modal.alarmOff': "Avisa'm en arribar",
      'modal.hubConnections': 'Connexions',
      'modal.hubToggleExpand': 'Veure {count} més',
      'modal.hubToggleCollapse': 'Amagar',
      'dep.countOne': '{n} sortida',
      'dep.count': '{n} sortides',
      'inspect.codeId': 'Codi #{code}',
      'inspect.seq': '{n}/{total}',
      'inspect.start': 'Inici',
      'inspect.end': 'Final',
      'inspect.fetchError': 'Error',
      'fav.label': 'Preferida',
      'modal.favAddTitle': 'Afegir',
      'modal.favRemoveTitle': 'Treure',
      'modal.favAddText': 'Afegir'
    };
    let str = table[key] || key;
    for (const [k, v] of Object.entries(params)) {
      str = str.replace(`{${k}}`, String(v));
    }
    return str;
  };

  const win = {
    document: doc,
    TransitApp: { prototype: {} },
    TransitUtils: {
      t,
      contrastInk: () => '#ffffff',
      parseCoordPair: (lat, lon) => {
        const a = Number(lat);
        const b = Number(lon);
        return Number.isFinite(a) && Number.isFinite(b) ? { lat: a, lon: b } : null;
      }
    }
  };

  const sandbox = {
    window: win,
    document: doc,
    TransitApp: win.TransitApp,
    console,
    Math, Number, String, Boolean, Array, Object, Map, Set, Promise, Error,
    encodeURIComponent, setTimeout, clearTimeout
  };
  sandbox.globalThis = win;

  vm.runInNewContext(fl.read('public/js/screens/main/stop-modal.js'), sandbox, {
    filename: 'public/js/screens/main/stop-modal.js'
  });

  const app = Object.create(win.TransitApp.prototype);
  app.activeLineId = '1';
  app.activeDirection = '0';
  app.allStops = [];
  app.availableLines = [];
  app.stopDeparturesCache = new Map();
  app.activeProximityAlarm = null;
  app.pendingFocusStopId = null;
  app.esc = s => String(s ?? '');
  app.isFavoriteStop = () => false;
  app.toggleFavoriteStop = () => {};
  app.setTargetStop = () => {};
  app.buildDepartureRowsHtml = deps => `<div class="rows">${deps.length}</div>`;
  app.mapController = { focusTargetStop() {} };

  const switchLineCalls = [];
  const alarmCalls = [];
  const hubRequests = [];
  const depRequests = [];

  app.switchLine = (lineId, direction) => {
    switchLineCalls.push({ lineId, direction, pendingFocusStopId: app.pendingFocusStopId });
  };
  app.toggleProximityAlarm = stop => {
    alarmCalls.push(stop);
  };
  app._openModalBackdrop = modal => {
    modal.classList.add('active');
  };
  app._closeModalBackdrop = modal => {
    modal.classList.remove('active');
  };

  let hubHandler = async () => ({ connections: [] });
  let depHandler = async () => ({ success: true, data: { departures: [], stop: {} } });

  app._createRequest = () => ({
    cancel() {},
    json: async url => {
      if (url.startsWith('/api/hub/connections')) {
        hubRequests.push(url);
        return hubHandler(url);
      }
      depRequests.push(url);
      return depHandler(url);
    }
  });

  return {
    app,
    elements,
    switchLineCalls,
    alarmCalls,
    hubRequests,
    depRequests,
    setHubHandler: fn => { hubHandler = fn; },
    setDepHandler: fn => { depHandler = fn; }
  };
}

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

(async () => {
  console.log('🧪 Testing stop modal handoffs, footer sync, and deferred hub loading...');

  // 1. HTML structure: #modal-plan-from-link inside .modal-actions-footer-group
  {
    const html = fl.read('public/index.html');
    const footerGroupStart = html.indexOf('class="modal-actions-footer-group"');
    const footerGroupEnd = html.indexOf('</div>', footerGroupStart);
    assert.ok(footerGroupStart > 0 && footerGroupEnd > footerGroupStart, 'modal-actions-footer-group must exist');
    const groupHtml = html.slice(footerGroupStart, footerGroupEnd);
    assert.match(groupHtml, /id="modal-plan-from-link"/, 'stop modal footer must contain #modal-plan-from-link');
    assert.match(groupHtml, /href="\/plan"/, '#modal-plan-from-link must default to /plan');
    assert.match(groupHtml, /data-i18n="stop\.plan"/, '#modal-plan-from-link must use stop.plan i18n key');
    assert.match(groupHtml, /data-i18n-title="stop\.planTitle"/, '#modal-plan-from-link must use stop.planTitle i18n key');
    ok('public/index.html includes #modal-plan-from-link in .modal-actions-footer-group with trilingual keys');
  }

  // 2. Hub pill click handoff sets pendingFocusStopId and calls switchLine(lineId, null)
  {
    const h = createHarness();
    h.setHubHandler(async () => ({
      connections: [
        { lineId: 'L2', code: 'L2', agency: 'Mataró', stopId: '204', stopName: 'Pl. Tereses', distanceMeters: 42 },
        { lineId: 'R1', code: 'R1', agency: 'Rodalies', stopId: '', stopName: 'Mataró Estació', distanceMeters: 85 },
        { lineId: 'C10', code: 'C10', agency: 'Moventis', distanceMeters: 110 }
      ]
    }));

    const modal = h.elements.get('stop-modal-backdrop');
    modal.classList.add('active');
    await h.app.loadModalHubConnections({ lat: 41.5401, lon: 2.4445 }, '101');

    const box = h.elements.get('modal-hub-connections');
    assert.equal(box.hidden, false, 'hub box should be visible');
    const pills = findAllByClass(box, 'modal-hub-pill');
    assert.equal(pills.length, 3, 'three hub pills rendered');

    pills[0].click();
    assert.equal(modal.classList.contains('active'), false, 'clicking hub pill closes modal');
    assert.deepEqual(h.switchLineCalls[0], { lineId: 'L2', direction: null, pendingFocusStopId: '204' });

    pills[1].click();
    assert.deepEqual(h.switchLineCalls[1], { lineId: 'R1', direction: null, pendingFocusStopId: 'Mataró Estació' });

    pills[2].click();
    assert.deepEqual(h.switchLineCalls[2], { lineId: 'C10', direction: null, pendingFocusStopId: null });
    ok('hub pill clicks store c.stopId || c.stopName || null in pendingFocusStopId and call switchLine(lineId, null)');
  }

  // 3. Empty-departure footer reset after inspecting another stop with departures + alarm + coords
  {
    const h = createHarness();
    h.app.allStops = [
      { id: 'A1', name: 'Plaça Santa Anna', lat: 41.5381, lon: 2.4447 },
      { id: 'B2', name: 'Camí de la Geganta' }
    ];
    h.app.activeProximityAlarm = { stopId: 'A1' };

    h.setDepHandler(async url => {
      if (url.includes('/stop/A1/')) {
        return {
          success: true,
          data: {
            stop: { id: 'A1', name: 'Plaça Santa Anna', lat: 41.5381, lon: 2.4447 },
            departures: [{ minutes: 4, destination: 'Hospital' }]
          }
        };
      }
      return {
        success: true,
        data: {
          stop: { id: 'B2', name: 'Camí de la Geganta' },
          departures: []
        }
      };
    });

    await h.app.inspectStop('A1', 'Plaça Santa Anna');

    const alarmBtn = h.elements.get('modal-proximity-alarm-btn');
    const alarmText = h.elements.get('modal-alarm-btn-text');
    const mapsLink = h.elements.get('modal-maps-link');
    const planLink = h.elements.get('modal-plan-from-link');

    assert.equal(alarmBtn.classList.contains('active'), true, 'Stop A alarm button active');
    assert.equal(alarmText.textContent, 'Alarma Activada');
    assert.equal(mapsLink.href, 'https://www.google.com/maps/search/?api=1&query=41.5381,2.4447');
    assert.equal(planLink.href, `/plan?from=${encodeURIComponent('Plaça Santa Anna')}`);
    assert.equal(planLink.title, 'Planificar ruta des de Plaça Santa Anna');

    alarmBtn.click();
    assert.equal(h.alarmCalls.length, 1);
    assert.equal(h.alarmCalls[0].id, 'A1');

    // Now open Stop B with zero departures and no coordinates
    await h.app.inspectStop('B2', 'Camí de la Geganta');

    assert.equal(alarmBtn.classList.contains('active'), false, 'Stop B resets alarm active state');
    assert.equal(alarmText.textContent, "Avisa'm en arribar", 'Stop B resets alarm button text');
    assert.equal(
      mapsLink.href,
      `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent('Camí de la Geganta Mataró')}`,
      'Stop B falls back to Google Maps name query'
    );
    assert.equal(planLink.href, `/plan?from=${encodeURIComponent('Camí de la Geganta')}`);
    assert.equal(planLink.title, 'Planificar ruta des de Camí de la Geganta');

    alarmBtn.click();
    assert.equal(h.alarmCalls.length, 2);
    assert.deepEqual({ ...h.alarmCalls[1] }, {
      id: 'B2',
      name: 'Camí de la Geganta',
      lat: undefined,
      lon: undefined
    });
    ok('opening Stop B with zero departures and no coords resets alarm, Maps link, and plan-from link');
  }

  // 4. Initial open syncs footer actions immediately before async departures resolve
  {
    const h = createHarness();
    const pendingDep = deferred();
    h.setDepHandler(() => pendingDep.promise);

    h.elements.get('modal-maps-link').href = 'https://www.google.com/maps/search/?api=1&query=stale';
    h.elements.get('modal-plan-from-link').href = '/plan?from=Stale';

    const inspectPromise = h.app.inspectStop('C3', 'Parc Central');

    assert.equal(
      h.elements.get('modal-maps-link').href,
      `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent('Parc Central Mataró')}`
    );
    assert.equal(h.elements.get('modal-plan-from-link').href, `/plan?from=${encodeURIComponent('Parc Central')}`);
    h.elements.get('modal-proximity-alarm-btn').click();
    assert.equal(h.alarmCalls[0].id, 'C3');

    // Zero coordinate edge case: lon === 0 with finite lat is valid; (0, 0) falls back to name
    pendingDep.resolve({
      success: true,
      data: {
        stop: { id: 'C3', name: 'Parc Central', lat: 41.54, lon: 0 },
        departures: []
      }
    });
    await inspectPromise;
    assert.equal(h.elements.get('modal-maps-link').href, 'https://www.google.com/maps/search/?api=1&query=41.54,0');

    h.app.syncModalFooterActions('D4', { name: '', lat: 0, lon: 0 }, null);
    assert.equal(
      h.elements.get('modal-maps-link').href,
      `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent('Mataró Mataró')}`
    );
    assert.equal(h.elements.get('modal-plan-from-link').href, '/plan?from=');
    assert.equal(h.elements.get('modal-plan-from-link').title, "Planificar ruta des d'aquesta parada");
    ok('initial open syncs footer immediately and coordinate fallbacks handle zero-lon and (0,0) properly');
  }

  // 5. Deferred hub connection loading retries once when coordinates arrive in res.data.stop
  {
    const h = createHarness();
    h.app.allStops = [{ id: 'NO_COORDS', name: 'Estació Nord' }];

    h.setHubHandler(async () => ({
      connections: [{ lineId: 'L5', code: 'L5', agency: 'Mataró', stopId: '501', stopName: 'Estació Nord', distanceMeters: 12 }]
    }));
    h.setDepHandler(async () => ({
      success: true,
      data: {
        stop: { id: 'NO_COORDS', name: 'Estació Nord', lat: 41.535, lon: 2.448 },
        departures: []
      }
    }));

    await h.app.inspectStop('NO_COORDS', 'Estació Nord');
    // Allow microtasks from deferred loadModalHubConnections to settle
    await new Promise(r => setTimeout(r, 0));

    assert.equal(h.hubRequests.length, 1, 'deferred hub lookup must fire once after coordinates arrive');
    assert.match(h.hubRequests[0], /lat=41\.535000&lon=2\.448000/);
    assert.equal(h.elements.get('modal-hub-connections').hidden, false, 'deferred hub connections rendered');

    // Re-rendering departures for the same inspection must not trigger a second hub fetch
    h.app.renderModalDepartures(
      { stop: { id: 'NO_COORDS', name: 'Estació Nord', lat: 41.535, lon: 2.448 }, departures: [] },
      'NO_COORDS',
      0,
      h.app.allStops
    );
    await new Promise(r => setTimeout(r, 0));
    assert.equal(h.hubRequests.length, 1, 'subsequent render must not re-fetch hub connections');
    ok('deferred hub connection lookup triggers once when finite coordinates arrive in data.stop');
  }

  // 6. Stale deferred hub responses are ignored if the user closes the modal or switches stops
  {
    const h = createHarness();
    const slowHub = deferred();
    h.app.allStops = [{ id: 'SLOW_STOP', name: 'Stop Lent' }];

    h.setHubHandler(() => slowHub.promise);
    h.setDepHandler(async () => ({
      success: true,
      data: {
        stop: { id: 'SLOW_STOP', name: 'Stop Lent', lat: 41.541, lon: 2.442 },
        departures: [{ minutes: 2 }]
      }
    }));

    await h.app.inspectStop('SLOW_STOP', 'Stop Lent');
    assert.equal(h.hubRequests.length, 1, 'deferred hub lookup started');

    // User closes modal before hub response resolves
    h.app.closeStopModal();
    slowHub.resolve({
      connections: [{ lineId: 'L8', code: 'L8', agency: 'Mataró', stopId: '801', stopName: 'Stale', distanceMeters: 20 }]
    });
    await new Promise(r => setTimeout(r, 0));

    const box = h.elements.get('modal-hub-connections');
    assert.equal(box.hidden, true, 'stale hub response after closeStopModal must not reveal box');
    assert.equal(findAllByClass(box, 'modal-hub-pill').length, 0, 'stale hub response must not render pills');
    ok('stale deferred hub responses are ignored after closing the modal');
  }

  console.log('🎉 ALL STOP MODAL HANDOFF & STATE TESTS PASSED!');
})();
