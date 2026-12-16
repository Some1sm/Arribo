'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');

function loadAnimationSandbox() {
  let simNowMs = 1_700_000_000_000;
  let nextRafId = 1;
  let totalScheduledRafs = 0;
  const rafCallbacks = new Map();
  const cancelledRafIds = [];
  let motionAttr = null;
  let osReducedMotion = false;
  let mockFetch = async () => ({ ok: false, status: 500, json: async () => ({}) });

  const MockDate = class extends Date {
    constructor(...args) {
      if (args.length === 0) super(simNowMs);
      else super(...args);
    }
    static now() {
      return simNowMs;
    }
  };

  const documentMock = {
    hidden: false,
    documentElement: {
      getAttribute(name) {
        if (name === 'data-motion') return motionAttr;
        if (name === 'data-theme') return 'dark';
        return null;
      },
      setAttribute(name, val) {
        if (name === 'data-motion') motionAttr = String(val);
      },
      removeAttribute(name) {
        if (name === 'data-motion') motionAttr = null;
      }
    },
    getElementById: () => null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {}
  };

  const sandbox = {
    console,
    Math,
    Date: MockDate,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Map,
    Set,
    JSON,
    RegExp,
    Error,
    TypeError,
    Promise,
    parseInt,
    parseFloat,
    isNaN,
    isFinite,
    encodeURIComponent,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    performance: { now: () => simNowMs - 1_700_000_000_000 },
    document: documentMock,
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    navigator: { userAgent: 'node-test' },
    location: { hash: '', pathname: '/', search: '', href: 'http://localhost/' },
    history: { replaceState() {}, pushState() {} },
    matchMedia: (query) => ({
      matches: query === '(prefers-reduced-motion: reduce)' ? osReducedMotion : false,
      addEventListener() {},
      removeEventListener() {}
    }),
    requestAnimationFrame: (cb) => {
      const id = nextRafId++;
      totalScheduledRafs++;
      rafCallbacks.set(id, cb);
      return id;
    },
    cancelAnimationFrame: (id) => {
      cancelledRafIds.push(id);
      rafCallbacks.delete(id);
    },
    addEventListener() {},
    removeEventListener() {},
    fetch: (...args) => mockFetch(...args)
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  for (const rel of ['public/js/utils.js', 'public/js/map.js', 'public/js/app.js']) {
    const code = fs.readFileSync(path.join(ROOT, rel), 'utf8');
    vm.runInContext(code, ctx, { filename: rel });
  }
  const { TransitUtils, TransitMap, TransitApp } = vm.runInContext(
    '({ TransitUtils: window.TransitUtils, TransitMap, TransitApp })',
    ctx
  );

  function flushOneRaf(stepMs = 1000 / 60) {
    const iter = rafCallbacks.entries().next();
    if (iter.done) return false;
    const [id, cb] = iter.value;
    rafCallbacks.delete(id);
    simNowMs += stepMs;
    cb(simNowMs);
    return true;
  }

  return {
    TransitUtils,
    TransitMap,
    TransitApp,
    rafCallbacks,
    cancelledRafIds,
    flushOneRaf,
    getNowSec: () => simNowMs / 1000,
    advanceMs: (ms) => { simNowMs += ms; },
    getTotalScheduledRafs: () => totalScheduledRafs,
    resetScheduledRafCount: () => { totalScheduledRafs = 0; },
    setMotionAttr: (val) => { motionAttr = val; },
    setOsReducedMotion: (val) => { osReducedMotion = Boolean(val); },
    setFetch: (fn) => { mockFetch = fn; }
  };
}

function createDomMarker(lat, lon) {
  let pos = { lat, lng: lon };
  let setLatLngCalls = 0;
  const cone = { style: { transform: '' } };
  const icon = { style: { transform: '' } };
  const el = {
    querySelector(sel) {
      if (sel === '.bus-heading-cone') return cone;
      if (sel === '.bus-icon-inner') return icon;
      return null;
    }
  };
  return {
    marker: {
      getLatLng: () => ({ ...pos }),
      setLatLng(next) {
        setLatLngCalls++;
        pos = Array.isArray(next) ? { lat: next[0], lng: next[1] } : { lat: next.lat, lng: next.lng };
      },
      getElement: () => el
    },
    cone,
    icon,
    getSetLatLngCalls: () => setLatLngCalls,
    resetCalls: () => { setLatLngCalls = 0; }
  };
}

function createCanvasCircleMarker(lat, lon) {
  let pos = { lat, lng: lon };
  let setLatLngCalls = 0;
  return {
    marker: {
      getLatLng: () => ({ ...pos }),
      setLatLng(next) {
        setLatLngCalls++;
        pos = Array.isArray(next) ? { lat: next[0], lng: next[1] } : { lat: next.lat, lng: next.lng };
      },
      // Leaflet Canvas L.circleMarker exposes getElement() which returns undefined.
      getElement: () => undefined
    },
    getSetLatLngCalls: () => setLatLngCalls
  };
}

function makeTransitMapInstance(TransitMap) {
  const map = Object.create(TransitMap.prototype);
  map.busMarkersMap = new Map();
  map._lastAnimSec = null;
  return map;
}

async function runTests() {
  console.log('Running bus animation idle sleep & reduced motion regression tests...');

  const env = loadAnimationSandbox();
  const { TransitMap, TransitApp } = env;

  // 1. Empty busMarkersMap returns false, resets _lastAnimSec, and schedules 0 extra rAFs
  {
    const map = makeTransitMapInstance(TransitMap);
    map._lastAnimSec = 123.45;
    assert.equal(map.stepBusAnimation(124.0), false, 'empty busMarkersMap returns false');
    assert.equal(map._lastAnimSec, null, '_lastAnimSec reset to null when empty');

    const app = Object.create(TransitApp.prototype);
    app.isTabVisible = true;
    app.activeLineId = '1';
    app.animFrameId = null;
    app.networkMap = null;
    app.networkMapInView = false;
    app.mapController = map;

    env.resetScheduledRafCount();
    app.startAnimationLoop();
    assert.equal(env.getTotalScheduledRafs(), 1, 'initial rAF scheduled');
    assert.equal(env.flushOneRaf(), true, 'initial rAF executes');
    assert.equal(app.animFrameId, null, 'loop sleeps immediately when map has no markers');
    assert.equal(env.rafCallbacks.size, 0, 'no further rAF queued when empty');
    console.log('  ✓ Empty busMarkersMap sleeps immediately with zero extra rAF frames');
  }

  // 2. LERP convergence sleeps after snapping to target, and 60s idle window incurs 0 rAF callbacks
  {
    const map = makeTransitMapInstance(TransitMap);
    const dom = createDomMarker(41.5400, 2.4400);
    map.busMarkersMap.set('bus-1', {
      marker: dom.marker,
      busData: { vehicleId: '2670', lat: 41.5410, lon: 2.4410, bearing: 90 },
      targetLat: 41.5410,
      targetLon: 2.4410,
      targetBearing: 90,
      currentBearing: 0,
      isFacingWest: false
    });

    const app = Object.create(TransitApp.prototype);
    app.isTabVisible = true;
    app.activeLineId = '1';
    app.animFrameId = null;
    app.networkMap = null;
    app.networkMapInView = false;
    app.mapController = map;

    app.startAnimationLoop();
    let glideFrames = 0;
    while (env.flushOneRaf(1000 / 60) && glideFrames < 300) {
      glideFrames++;
    }

    assert.ok(glideFrames > 20 && glideFrames < 180, `expected smooth glide convergence in ~1.3-2s, got ${glideFrames} frames`);
    assert.equal(app.animFrameId, null, 'animFrameId cleared once converged');
    assert.equal(map._lastAnimSec, null, '_lastAnimSec reset to null on sleep');
    assert.deepEqual(dom.marker.getLatLng(), { lat: 41.5410, lng: 2.4410 }, 'marker snapped exactly to targetLat/targetLon');
    assert.equal(dom.cone.style.transform, 'rotate(90deg)', 'heading cone converged to targetBearing');

    // Simulate a 60-second idle window (3,600 frames at 60Hz)
    env.resetScheduledRafCount();
    let idleFramesRun = 0;
    for (let f = 0; f < 3600; f++) {
      if (env.flushOneRaf(1000 / 60)) idleFramesRun++;
      else env.advanceMs(1000 / 60);
    }
    assert.equal(idleFramesRun, 0, '0 rAF frames executed during 60s idle window');
    assert.equal(env.getTotalScheduledRafs(), 0, '0 rAF callbacks scheduled during 60s idle window (vs ~3,600 baseline)');
    console.log(`  ✓ LERP converged in ${glideFrames} frames and scheduled 0 rAF callbacks over 60s idle (vs ~3,600 baseline)`);
  }

  // 3. Stationary & terminal layover markers incur 0 extra rAF frames
  {
    const map = makeTransitMapInstance(TransitMap);
    const stationary = createDomMarker(41.5420, 2.4420);
    const layover = createDomMarker(41.5430, 2.4430);
    map.busMarkersMap.set('stationary', {
      marker: stationary.marker,
      busData: { vehicleId: '2671', lat: 41.5420, lon: 2.4420, bearing: 45 },
      targetLat: 41.5420,
      targetLon: 2.4420,
      targetBearing: 45,
      currentBearing: 45,
      _lastRenderedAngle: 45,
      isFacingWest: false,
      _lastRenderedWest: false
    });
    map.busMarkersMap.set('layover', {
      marker: layover.marker,
      busData: { vehicleId: '2672', lat: 41.5435, lon: 2.4435, bearing: 180, isTerminalLayover: true },
      targetLat: 41.5435,
      targetLon: 2.4435,
      targetBearing: 180
    });

    assert.equal(map.stepBusAnimation(env.getNowSec()), false, 'stationary + layover returns false');
    assert.equal(stationary.getSetLatLngCalls(), 0, 'stationary marker incurs 0 setLatLng calls');
    assert.deepEqual(layover.marker.getLatLng(), { lat: 41.5435, lng: 2.4435 }, 'layover marker snapped to terminal');
    console.log('  ✓ Stationary and terminal layover markers sleep without extra rAF frames');
  }

  // 4. Canvas L.circleMarker (getElement() === undefined) converges and sleeps cleanly
  {
    const map = makeTransitMapInstance(TransitMap);
    const canvasBus = createCanvasCircleMarker(41.5400, 2.4400);
    map.busMarkersMap.set('L1|2675', {
      marker: canvasBus.marker,
      busData: { vehicleId: '2675', lat: 41.5404, lon: 2.4404, bearing: 270 },
      targetLat: 41.5404,
      targetLon: 2.4404,
      targetBearing: 270,
      currentBearing: 0
    });

    let active = true;
    let frames = 0;
    while (active && frames < 300) {
      env.advanceMs(1000 / 60);
      active = map.stepBusAnimation(env.getNowSec());
      frames++;
    }
    assert.equal(active, false, 'Canvas circleMarker converges and returns false');
    assert.ok(frames < 180, `Canvas circleMarker converged promptly (${frames} frames)`);
    assert.deepEqual(canvasBus.marker.getLatLng(), { lat: 41.5404, lng: 2.4404 }, 'Canvas circleMarker snapped to target');
    assert.equal(map._lastAnimSec, null, '_lastAnimSec reset after Canvas convergence');
    console.log(`  ✓ Canvas L.circleMarker (getElement() === undefined) converged in ${frames} frames and slept`);
  }

  // 5. Polyline snapping oscillation guard snaps to target when remaining distance stops shrinking
  {
    const map = makeTransitMapInstance(TransitMap);
    const dom = createDomMarker(41.54000, 2.44000);
    // Stub snapToPolyline to return a fixed vertex slightly away from target (simulating vertex oscillation)
    map.snapToPolyline = () => ({ lat: 41.54000, lon: 2.44000, distanceMeters: 2, index: 0, bearing: 90 });
    map.busMarkersMap.set('osc', {
      marker: dom.marker,
      busData: { vehicleId: '2676', lat: 41.54005, lon: 2.44005, bearing: 90 },
      targetLat: 41.54005,
      targetLon: 2.44005,
      targetBearing: 90,
      currentBearing: 90,
      _lastRenderedAngle: 90,
      isFacingWest: false,
      _lastRenderedWest: false,
      targetPolyline: [[41.54000, 2.44000], [41.54002, 2.44002], [41.54005, 2.44005]]
    });

    const active = map.stepBusAnimation(env.getNowSec());
    assert.equal(active, false, 'non-shrinking polyline snap must not keep loop awake');
    assert.deepEqual(dom.marker.getLatLng(), { lat: 41.54005, lng: 2.44005 }, 'oscillating marker snapped directly to target');
    console.log('  ✓ Polyline snapping oscillation guard snaps to target and allows sleep');
  }

  // 6. Reduced motion (both [data-motion="reduced"] and OS prefers-reduced-motion) snaps in 1 frame with 0 follow-up rAFs
  {
    for (const mode of ['attr', 'os']) {
      env.setMotionAttr(mode === 'attr' ? 'reduced' : null);
      env.setOsReducedMotion(mode === 'os');

      const map = makeTransitMapInstance(TransitMap);
      const dom = createDomMarker(41.5400, 2.4400);
      map.busMarkersMap.set('rm-bus', {
        marker: dom.marker,
        busData: { vehicleId: '2678', lat: 41.5415, lon: 2.4415, bearing: 270 },
        targetLat: 41.5415,
        targetLon: 2.4415,
        targetBearing: 270,
        currentBearing: 45,
        isFacingWest: false
      });

      const app = Object.create(TransitApp.prototype);
      app.isTabVisible = true;
      app.activeLineId = '1';
      app.animFrameId = null;
      app.networkMap = null;
      app.networkMapInView = false;
      app.mapController = map;

      env.resetScheduledRafCount();
      app.wakeAnimationLoop();
      assert.equal(env.getTotalScheduledRafs(), 1, `reduced motion (${mode}) schedules single snap frame`);
      assert.equal(env.flushOneRaf(1000 / 60), true, 'single snap frame executes');
      assert.equal(app.animFrameId, null, `reduced motion (${mode}) sleeps immediately after snap frame`);
      assert.equal(map._lastAnimSec, null, '_lastAnimSec remains null under reduced motion');
      assert.deepEqual(dom.marker.getLatLng(), { lat: 41.5415, lng: 2.4415 }, 'position snapped in 1 frame');
      assert.equal(dom.cone.style.transform, 'rotate(270deg)', 'heading cone snapped in 1 frame');
      assert.equal(dom.icon.style.transform, 'scaleX(-1)', 'west facing hysteresis applied on snap');

      // 60-second simulated window under reduced motion -> 0 additional rAF callbacks
      env.resetScheduledRafCount();
      let extraFrames = 0;
      for (let f = 0; f < 3600; f++) {
        if (env.flushOneRaf(1000 / 60)) extraFrames++;
        else env.advanceMs(1000 / 60);
      }
      assert.equal(extraFrames, 0, `0 extra frames over 60s under reduced motion (${mode})`);
      assert.equal(env.getTotalScheduledRafs(), 0, `0 rAF callbacks scheduled over 60s under reduced motion (${mode})`);
    }
    env.setMotionAttr(null);
    env.setOsReducedMotion(false);
    console.log('  ✓ Reduced motion ([data-motion="reduced"] & OS media query) snaps in 1 frame and schedules 0 rAFs over 60s');
  }

  // 7. !activeLineId skips mapController.stepBusAnimation on landing page
  {
    let singleLineSteps = 0;
    let networkSteps = 0;
    const app = Object.create(TransitApp.prototype);
    app.isTabVisible = true;
    app.activeLineId = null;
    app.animFrameId = null;
    app.networkMapInView = true;
    app.mapController = { stepBusAnimation() { singleLineSteps++; return true; } };
    app.networkMap = { stepBusAnimation() { networkSteps++; return false; } };

    app.startAnimationLoop();
    assert.equal(env.flushOneRaf(), true, 'landing rAF executes');
    assert.equal(singleLineSteps, 0, 'mapController.stepBusAnimation skipped when activeLineId is null');
    assert.equal(networkSteps, 1, 'networkMap.stepBusAnimation called on landing page');
    assert.equal(app.animFrameId, null, 'landing loop sleeps when networkMap reports no active motion');
    console.log('  ✓ !activeLineId skips mapController.stepBusAnimation on landing page');
  }

  // 8. Immediate wake on SSE (applyFleetSnapshot) and REST (refreshNetworkMap), plus wakeAnimationLoop idempotency
  {
    const lineMap = makeTransitMapInstance(TransitMap);
    const lineBus = createDomMarker(41.5400, 2.4400);
    lineMap.busMarkersMap.set('2680', {
      marker: lineBus.marker,
      busData: { vehicleId: '2680', lat: 41.5400, lon: 2.4400, bearing: 90 },
      targetLat: 41.5400,
      targetLon: 2.4400,
      targetBearing: 90,
      currentBearing: 90,
      _lastRenderedAngle: 90,
      isFacingWest: false,
      _lastRenderedWest: false
    });
    lineMap.updateBusMarkers = (buses) => {
      const entry = lineMap.busMarkersMap.get('2680');
      const next = buses[0];
      if (entry && next) {
        entry.targetLat = next.lat;
        entry.targetLon = next.lon;
      }
    };

    const netMap = makeTransitMapInstance(TransitMap);
    const netBus = createCanvasCircleMarker(41.5400, 2.4400);
    netMap.busMarkersMap.set('L1|2680', {
      marker: netBus.marker,
      busData: { vehicleId: '2680', lat: 41.5400, lon: 2.4400, bearing: 90 },
      targetLat: 41.5400,
      targetLon: 2.4400,
      targetBearing: 90,
      currentBearing: 90
    });
    netMap.applyVehicleSnapshot = (vehicles) => {
      const entry = netMap.busMarkersMap.get('L1|2680');
      const next = vehicles[0];
      if (entry && next) {
        entry.targetLat = next.lat;
        entry.targetLon = next.lon;
      }
    };
    netMap.applyLineVehicles = (_code, buses) => {
      const entry = netMap.busMarkersMap.get('L1|2680');
      const next = buses[0];
      if (entry && next) {
        entry.targetLat = next.lat;
        entry.targetLon = next.lon;
      }
    };
    netMap.applyTrains = () => {};
    netMap.applyMoventis = () => {};
    netMap.fitToNetwork = () => {};

    const app = Object.create(TransitApp.prototype);
    app.isTabVisible = true;
    app.activeLineId = '1';
    app.activeDirection = 'both';
    app.activeLineData = { color: '#009485', activeBuses: [] };
    app.activeBuses = [];
    app.selectedVehicleId = null;
    app.animFrameId = null;
    app.mapController = lineMap;
    app.networkMap = netMap;
    app.networkMapInView = true;
    app.updateActiveBusesCount = () => {};
    app.updateNetworkMapBadge = () => {};
    app.renderNetworkTrainToggle = () => {};
    app.renderUpstreamOutageBanner = () => {};

    // Sleep first
    app.startAnimationLoop();
    env.flushOneRaf();
    assert.equal(app.animFrameId, null, 'single-line loop asleep before SSE update');

    // SSE update on single-line view wakes the sleeping loop
    app.applyFleetSnapshot({
      vehicles: [{ lineId: '1', vehicleId: '2680', direction: 0, lat: 41.5408, lon: 2.4408 }]
    });
    assert.ok(app.animFrameId !== null, 'SSE applyFleetSnapshot wakes sleeping single-line animation loop');

    // Idempotent wakeAnimationLoop must NOT cancel an already-active animFrameId
    const activeId = app.animFrameId;
    const cancelsBefore = env.cancelledRafIds.length;
    app.wakeAnimationLoop();
    assert.equal(app.animFrameId, activeId, 'wakeAnimationLoop preserves active animFrameId');
    assert.equal(env.cancelledRafIds.length, cancelsBefore, 'wakeAnimationLoop does not cancel active rAF');

    // Drain single-line glide to sleep
    let safety = 0;
    while (env.flushOneRaf(1000 / 60) && safety++ < 300) {
      // converge
    }
    assert.equal(app.animFrameId, null, 'single-line loop returned to sleep after SSE glide');

    // Switch to landing page and wake via SSE on networkMap
    app.activeLineId = null;
    app.applyFleetSnapshot({
      vehicles: [{ lineId: '1', vehicleId: '2680', direction: 0, lat: 41.5406, lon: 2.4406 }]
    });
    assert.ok(app.animFrameId !== null, 'SSE applyFleetSnapshot wakes sleeping landing networkMap loop');

    // Drain landing glide to sleep
    safety = 0;
    while (env.flushOneRaf(1000 / 60) && safety++ < 300) {
      // converge
    }
    assert.equal(app.animFrameId, null, 'landing loop returned to sleep after SSE glide');

    // Wake via REST refreshNetworkMap
    app.networkMapSeq = 0;
    app.networkTrainsSeq = 0;
    app._isRefreshingNetwork = false;
    app.availableLines = [{ id: '1', code: 'L1' }];
    app.fetchNetworkTrains = async () => undefined;
    app.fetchNetworkMoventis = async () => undefined;
    env.setFetch(async () => ({
      ok: true,
      json: async () => ({
        lines: [{ id: '1', code: 'L1', activeBuses: [{ vehicleId: '2680', lat: 41.5412, lon: 2.4412 }] }]
      })
    }));
    await app.refreshNetworkMap(false);
    assert.ok(app.animFrameId !== null, 'REST refreshNetworkMap wakes sleeping landing loop');
    assert.equal(env.flushOneRaf(1000 / 60), true, 'woken landing loop steps marker toward REST target');
    assert.ok(app.animFrameId !== null, 'loop continues gliding toward REST target');

    console.log('  ✓ SSE & REST updates wake sleeping loops immediately and wakeAnimationLoop is idempotent');
  }

  console.log('🎉 ALL BUS ANIMATION IDLE SLEEP & REDUCED MOTION TESTS PASSED!');
}

runTests().catch((err) => {
  console.error(err);
  process.exit(1);
});
