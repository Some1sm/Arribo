/**
 * test/observatori_drilldown_verdicts_test.js
 *
 * Offline Node VM test suite for public/js/screens/observatori/obs-drilldown.js:
 *  1. closeIncidentDrilldown: request abortion, state clearing, panel hiding,
 *     connected trigger focus restoration, disconnected trigger safety.
 *  2. openIncidentDrilldown: loading state, trigger capture, URL params,
 *     found:false empty-sample markup, rejected fetch error rendering,
 *     AbortError suppression, stale-request guard, and success rendering.
 *  3. _renderIncidentDrilldown: deadhead_return (with deadheadNote, unservedGap,
 *     deadhead trip headers), backward_leg, tripRelink, delay_jump, !run rawRows
 *     fallback, all 5 sum.pattern values + fallback, originNote (onTime/since,
 *     between/turn/default events, gradual fallback, .drilldown-jump scroll click),
 *     busCell (chips/gap/no-ID), gpsCell (trail/expired/none with FakeDate),
 *     vehicleAmbiguous warning, all verdict entries, short-turn callout, and
 *     localized table headers.
 *  4. _trajectoryOutcome: all 8 named endReason values + default.
 *  5. _shortTurnNote: all 4 ev.signal values + unknown + missing timestamps.
 *  6. _timesProvenanceLabel: all 4 provenance keys + default.
 *  7. HTML escaping on adversarial stop names, vehicle IDs, and error strings,
 *     plus localization across real dades ca/es/en i18n bundles.
 */
'use strict';

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function makeEventTarget() {
  const listeners = new Map();
  return {
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(ev) {
      const set = listeners.get(ev.type);
      if (set) {
        for (const fn of [...set]) fn(ev);
      }
      return true;
    }
  };
}

function makeEl(id = '', extra = {}) {
  const et = makeEventTarget();
  const attrs = new Map();
  const classes = new Set(extra.classes || []);
  const el = {
    id,
    innerHTML: '',
    textContent: '',
    value: '',
    style: { display: 'none' },
    dataset: {},
    isConnected: true,
    offsetTop: 0,
    offsetHeight: 0,
    scrollTop: 0,
    focused: 0,
    lastFocusOpts: null,
    scrolledIntoView: 0,
    previousElementSibling: null,
    ...et,
    focus(opts) { el.focused++; el.lastFocusOpts = opts || null; },
    scrollIntoView() { el.scrolledIntoView++; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    querySelector: () => null,
    querySelectorAll: () => [],
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      contains(c) { return classes.has(c); }
    },
    ...extra
  };
  return el;
}

function makeFakeDate(initialNow) {
  let nowMs = initialNow;
  const RealDate = Date;
  class FakeDate extends RealDate {
    constructor(...args) {
      if (args.length === 0) super(nowMs);
      else super(...args);
    }
    static now() { return nowMs; }
    static setNow(ms) { nowMs = ms; }
  }
  return FakeDate;
}

function createDrilldownEnv({
  fetchImpl = async () => ({ ok: true, status: 200, json: async () => ({ found: false }) }),
  initialNow = Date.UTC(2026, 9, 15, 14, 0, 0)
} = {}) {
  const elements = new Map();
  const register = (id, extra) => {
    const el = makeEl(id, extra);
    elements.set(id, el);
    return el;
  };

  const panel = register('incident-drilldown-panel', { style: { display: 'none' } });
  const titleEl = register('incident-drilldown-title');
  const content = register('drilldown-content');
  const summary = register('drilldown-summary');
  const docEl = makeEl('html', { lang: 'ca' });
  const docBody = makeEl('body');
  const docTarget = makeEventTarget();

  const FakeDate = makeFakeDate(initialNow);

  class FakeCustomEvent {
    constructor(type, init = {}) {
      this.type = type;
      this.detail = init.detail;
    }
  }

  const documentObj = {
    ...docTarget,
    readyState: 'complete',
    activeElement: null,
    documentElement: docEl,
    body: docBody,
    head: makeEl('head'),
    getElementById: id => elements.get(id) || null,
    querySelector: () => null,
    querySelectorAll: () => []
  };

  const windowObj = {
    ...makeEventTarget(),
    document: documentObj,
    localStorage: { getItem: () => null, setItem() {} },
    navigator: { language: 'ca', languages: ['ca'] },
    location: { pathname: '/dades', search: '', href: 'http://localhost/dades' },
    history: { replaceState() {} },
    CustomEvent: FakeCustomEvent
  };

  const sandbox = {
    window: windowObj,
    document: documentObj,
    localStorage: windowObj.localStorage,
    navigator: windowObj.navigator,
    fetch: fetchImpl,
    AbortController,
    URLSearchParams,
    CustomEvent: FakeCustomEvent,
    console,
    setTimeout,
    clearTimeout,
    Date: FakeDate,
    Intl,
    Math,
    JSON,
    Object,
    Array,
    String,
    Number,
    Boolean,
    Promise,
    RegExp,
    Map,
    Set,
    Error,
    isNaN,
    parseInt,
    parseFloat
  };
  sandbox.globalThis = sandbox;
  windowObj.globalThis = sandbox;

  // Load real i18n engine + dades bundles (ca, es, en), shared utils, and Observatori core.
  fl.runFilesInContext([
    fl.I18N_ENGINE_FILE,
    fl.I18N_NAMESPACE_FILE('dades', 'ca'),
    fl.I18N_NAMESPACE_FILE('dades', 'es'),
    fl.I18N_NAMESPACE_FILE('dades', 'en')
  ], sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadObservatori(sandbox);

  const app = Object.create(sandbox.ObservatoriApp.prototype);
  app.lastIncidentData = null;
  app.initObservatoriTableScrolls = () => {};

  return {
    sandbox,
    windowObj,
    documentObj,
    register,
    app,
    panel,
    titleEl,
    content,
    summary,
    FakeDate
  };
}

function makeBaseRun(over = {}) {
  return {
    summary: {
      pattern: 'sustained',
      minDelay: 12,
      maxDelay: 18,
      firstDelay: 12,
      lastDelay: 18,
      stopCount: 3,
      fromTime: '10:05:00',
      toTime: '10:22:00',
      ...(over.summary || {})
    },
    trips: over.trips || [
      {
        isClickedTrip: true,
        startIndex: 0,
        direction: 0,
        towards: 'Estació Nord',
        fromTime: '10:05:00',
        toTime: '10:22:00',
        firstDelay: 12,
        lastDelay: 18
      }
    ],
    stops: over.stops || [
      {
        stopName: 'Plaça Sud',
        time: '10:05:00',
        lastTime: '10:07:00',
        delayMins: 12,
        delayGrowth: 4,
        isRealTime: true,
        scheduledTime: '09:55:00',
        actualTime: '10:07:00',
        timesProvenance: 'observed',
        isClicked: false,
        originStart: true
      },
      {
        stopName: 'Avinguda Central',
        time: '10:15:00',
        lastTime: '10:15:00',
        delayMins: 18,
        isRealTime: false,
        scheduledTime: '09:57:00',
        actualTime: '10:15:00',
        timesProvenance: 'derived_timetable_backfill',
        isClicked: true
      }
    ],
    origin: over.origin
  };
}

async function runTests() {
  console.log('=== Observatori Drill-Down Verdicts & Escaping VM Suite ===');

  // ── 1. closeIncidentDrilldown ─────────────────────────────────────────
  {
    const { app, panel } = createDrilldownEnv();
    let aborted = 0;
    const connectedTrigger = makeEl('btn-inv-1', { isConnected: true });
    app._inspectReq = { cancel() { aborted++; } };
    app._lastIncidentInspect = { data: {}, lineCode: 'L1', stopName: 'Plaça Sud' };
    app._inspectTriggerEl = connectedTrigger;
    panel.style.display = 'block';

    const seqBeforeClose = app._inspectSeq || 0;
    app.closeIncidentDrilldown();

    assert.equal(aborted, 1, 'aborts in-flight inspect request');
    assert.equal(app._inspectSeq, seqBeforeClose + 1, 'advances _inspectSeq on close');
    assert.equal(app._lastIncidentInspect, null, 'clears _lastIncidentInspect');
    assert.equal(panel.style.display, 'none', 'hides drilldown panel');
    assert.equal(app._inspectTriggerEl, null, 'clears _inspectTriggerEl');
    assert.equal(connectedTrigger.focused, 1, 'restores focus to connected trigger');

    // Disconnected trigger must NOT be focused; null _inspectReq remains safe
    const disconnectedTrigger = makeEl('btn-inv-2', { isConnected: false });
    app._inspectTriggerEl = disconnectedTrigger;
    app._inspectReq = null;
    app.closeIncidentDrilldown();
    assert.equal(disconnectedTrigger.focused, 0, 'skips focus for disconnected trigger');
    assert.equal(app._inspectTriggerEl, null, 'clears disconnected trigger reference');

    // Trigger without focus function must not throw
    app._inspectTriggerEl = { isConnected: true, focus: null };
    app.closeIncidentDrilldown();
    assert.equal(app._inspectTriggerEl, null, 'handles trigger without focus()');

    ok('closeIncidentDrilldown aborts request, clears state, hides panel, and safely restores focus');
  }

  // ── 2. openIncidentDrilldown ──────────────────────────────────────────
  {
    const requests = [];
    let nextHandler = async () => ({ json: async () => ({ found: false, error: 'Sense registres' }) });
    const env = createDrilldownEnv({
      fetchImpl: (url, opts) => {
        requests.push({ url, signal: opts?.signal });
        return nextHandler(url, opts);
      }
    });
    const { app, panel, titleEl, content, summary, documentObj } = env;

    // 2a. found: false renders error and empty-sample markup, captures trigger
    const triggerEl = makeEl('trigger-open');
    documentObj.activeElement = triggerEl;
    panel.style.display = 'none';

    await app.openIncidentDrilldown('L2', 'Plaça Sud', 1760530000000, 'BUS-101');
    assert.equal(app._inspectTriggerEl, triggerEl, 'captures activeElement when opening from hidden');
    assert.equal(panel.style.display, 'block', 'shows panel');
    assert.equal(panel.scrolledIntoView, 1, 'scrolls panel into view');
    assert.equal(titleEl.focused, 1, 'focuses drilldown title');
    assert.equal(titleEl.lastFocusOpts?.preventScroll, true, 'focuses title with preventScroll');
    assert.match(requests[0].url, /line=L2/, 'includes line param');
    assert.match(requests[0].url, /stop=Pla/, 'includes stop param');
    assert.match(requests[0].url, /at=1760530000000/, 'includes at param');
    assert.match(requests[0].url, /vehicle=BUS-101/, 'includes vehicle param');
    assert.match(content.innerHTML, /u-text-danger/, 'renders danger span on found:false');
    assert.match(content.innerHTML, /Sense registres/, 'renders server error message on found:false');
    assert.match(summary.innerHTML, /drilldown-no-samples/, 'renders empty-sample markup');
    assert.match(summary.innerHTML, /L2/, 'empty-sample summary mentions line');
    assert.match(summary.innerHTML, /Plaça Sud/, 'empty-sample summary mentions stop');

    // 2b. Rejected fetch renders escaped error via dades.invError
    nextHandler = async () => {
      throw new Error('Falla <script>"x"</script>');
    };
    await app.openIncidentDrilldown('L3', 'Estació Nord', 0, '');
    assert.match(content.innerHTML, /u-text-danger/, 'renders danger span on rejected fetch');
    assert.match(content.innerHTML, /&lt;script&gt;&quot;x&quot;&lt;\/script&gt;/, 'escapes error message');
    assert.ok(!content.innerHTML.includes('<script>'), 'no raw script tag in rejected fetch error');

    // 2c. AbortError is suppressed cleanly without overwriting content
    content.innerHTML = 'KEEP-ME';
    nextHandler = async () => {
      const err = new Error('aborted');
      err.name = 'AbortError';
      throw err;
    };
    await app.openIncidentDrilldown('L4', 'Ronda Central', 0, '');
    assert.ok(!content.innerHTML.includes('u-text-danger'), 'AbortError does not render error span');

    // 2d. Stale response guard (newer call supersedes older pending call)
    let resolveFirst;
    const firstPromise = new Promise(r => { resolveFirst = r; });
    let callCount = 0;
    nextHandler = () => {
      callCount++;
      if (callCount === 1) return firstPromise;
      return Promise.resolve({
        json: async () => ({
          found: true,
          stopName: 'Parada Nova',
          episode: {
            verdict: 'corroborated',
            distinctVehicles: ['BUS-202'],
            peakDelayMins: 14,
            run: makeBaseRun()
          }
        })
      });
    };
    const p1 = app.openIncidentDrilldown('L5', 'Parada Vella', 0, 'BUS-101');
    const p2 = app.openIncidentDrilldown('L5', 'Parada Nova', 0, 'BUS-202');
    await p2;
    assert.equal(app._lastIncidentInspect?.stopName, 'Parada Nova', 'newer request populates _lastIncidentInspect');
    resolveFirst({ json: async () => ({ found: false, error: 'STALE' }) });
    await p1;
    assert.equal(app._lastIncidentInspect?.stopName, 'Parada Nova', 'stale response does not overwrite newer state');
    assert.ok(!content.innerHTML.includes('STALE'), 'stale response does not overwrite DOM');

    // 2e. closeIncidentDrilldown cancels pending inspect request and blocks stale response
    let resolveAfterClose;
    const afterClosePromise = new Promise(r => { resolveAfterClose = r; });
    nextHandler = () => afterClosePromise;
    const closePending = app.openIncidentDrilldown('L1', 'Plaça Sud', 0, 'BUS-101');
    const closeSignal = requests.at(-1).signal;
    const seqBeforeClosePending = app._inspectSeq;
    app.closeIncidentDrilldown();
    assert.equal(closeSignal.aborted, true, 'closeIncidentDrilldown aborts pending fetch signal');
    assert.equal(app._inspectSeq, seqBeforeClosePending + 1, 'closeIncidentDrilldown increments _inspectSeq');
    assert.equal(panel.style.display, 'none', 'panel stays hidden after close');
    resolveAfterClose({
      ok: true,
      status: 200,
      json: async () => ({
        found: true,
        stopName: 'Plaça Sud',
        episode: { verdict: 'corroborated', distinctVehicles: ['BUS-101'], peakDelayMins: 14, run: makeBaseRun() }
      })
    });
    await closePending;
    assert.equal(panel.style.display, 'none', 'stale response after close does not un-hide panel');
    assert.equal(app._lastIncidentInspect, null, 'stale response after close leaves _lastIncidentInspect null');

    // 2f. switchIncidentSubTab cancels pending inspect request and keeps new sub-tab panel hidden
    const tabPanel = env.register('incident-tab-panel');
    let tabPanelHtml = '';
    Object.defineProperty(tabPanel, 'innerHTML', {
      get: () => tabPanelHtml,
      set: v => {
        tabPanelHtml = String(v);
        // Simulate re-rendering a fresh hidden #incident-drilldown-panel in the new sub-tab
        panel.style.display = 'none';
        content.innerHTML = '';
        summary.innerHTML = '';
      }
    });
    app.getLineColor = () => '#2563eb';
    app.chipInk = () => '#ffffff';
    app.lastIncidentData = {
      summary: { maxDelayMins: 28, maxCommercialDelayMins: 14, minDelayThreshold: 5 },
      topIncidents: [{ lineCode: 'L1', stopName: 'Plaça Sud', delayMins: 14, timestamp: Date.parse('2026-10-02T16:23:00Z'), vehicleId: 'BUS-101', isRealTime: true }],
      investigationIncidents: [{ lineCode: 'L2', stopName: 'Estació Nord', delayMins: 28, timestamp: Date.parse('2026-10-02T16:23:00Z'), vehicleId: 'BUS-202', isRealTime: true }],
      telemetryAnomalies: [],
      incidentTrips: [],
      edgeCases: []
    };
    let resolveStaleSubTab;
    const staleSubTabPromise = new Promise(r => { resolveStaleSubTab = r; });
    nextHandler = () => staleSubTabPromise;
    const subTabPending = app.openIncidentDrilldown('L1', 'Plaça Sud', 0, 'BUS-101');
    const subTabSignal = requests.at(-1).signal;
    const seqBeforeSubTab = app._inspectSeq;
    app.switchIncidentSubTab('investigation');
    assert.equal(subTabSignal.aborted, true, 'switchIncidentSubTab aborts in-flight inspect signal');
    assert.equal(app._inspectSeq, seqBeforeSubTab + 1, 'switchIncidentSubTab increments _inspectSeq');
    assert.equal(panel.style.display, 'none', 'new sub-tab drilldown panel starts hidden');
    resolveStaleSubTab({
      ok: true,
      status: 200,
      json: async () => ({
        found: true,
        stopName: 'Plaça Sud',
        episode: { verdict: 'corroborated', distinctVehicles: ['BUS-101'], peakDelayMins: 14, run: makeBaseRun() }
      })
    });
    await subTabPending;
    assert.equal(panel.style.display, 'none', 'stale inspect response does not un-hide panel in new sub-tab');
    assert.equal(app._lastIncidentInspect, null, 'stale inspect response leaves _lastIncidentInspect null after sub-tab switch');
    assert.equal(content.innerHTML, '', 'stale inspect response does not write content or error into new sub-tab');

    ok('openIncidentDrilldown handles found:false, rejected fetch, AbortError suppression, and stale guards');
  }

  // ── 3. _renderIncidentDrilldown: all verdicts, patterns, origin, cells ─
  {
    const env = createDrilldownEnv({ initialNow: Date.UTC(2026, 9, 15, 16, 0, 0) });
    const { app, content, summary } = env;

    // 3a. deadhead_return with deadheadNote, unservedGap (with headway), and deadhead trip header
    app._renderIncidentDrilldown({
      stopName: 'Avinguda Oest',
      episode: {
        verdict: 'deadhead_return',
        peakDelayMins: 32,
        distinctVehicles: ['BUS-301'],
        vehicleAmbiguous: true,
        timesProvenance: 'observed',
        evidence: { snapshotTrailPoints: 5, snapshotRetentionHours: 6 },
        deadheadReturn: {
          lastServedStop: 'Estació Nord',
          lastServedTime: '14:46',
          lastServedDelay: 26,
          vehicleId: 'BUS-301',
          resumeStop: 'Plaça Sud',
          resumeTime: '14:57',
          skippedDeparture: '14:24',
          skippedFrom: 'Estació Nord',
          skippedTo: 'Plaça Sud',
          oppositeTripMinutes: 21,
          returnMinutes: 11,
          phantoms: [{ stopName: 'Biblioteca Nova', delayMins: 49 }],
          unservedGap: {
            stopName: 'Carrer Est',
            fromTime: '14:15',
            toTime: '14:51',
            minutes: 36,
            plannedHeadwayMinutes: 15
          }
        },
        run: makeBaseRun({
          trips: [
            {
              isDeadhead: true,
              isClickedTrip: true,
              phantomKind: 'deadhead',
              startIndex: 0,
              fromTime: '14:46:00',
              toTime: '14:55:00'
            },
            {
              isClickedTrip: false,
              startIndex: 1,
              towards: 'Estació Nord',
              fromTime: '14:57:00',
              toTime: '15:10:00',
              firstDelay: 3,
              lastDelay: 3
            }
          ],
          stops: [
            {
              stopName: 'Biblioteca Nova',
              time: '14:50:00',
              lastTime: '14:50:00',
              delayMins: 49,
              phantom: true,
              isRealTime: true,
              isClicked: true
            },
            {
              stopName: 'Plaça Sud',
              time: '14:57:00',
              lastTime: '14:57:00',
              delayMins: 3,
              isRealTime: true,
              isClicked: false
            }
          ]
        })
      }
    }, 'L8', 'Avinguda Oest', true);

    assert.match(content.innerHTML, /Tornada sense servei/, 'deadhead_return headline title');
    assert.match(content.innerHTML, /d'Estació Nord/, 'Catalan elision before vowel stop name');
    assert.match(content.innerHTML, /Biblioteca Nova \+49 min/, 'deadheadNote lists phantom stop');
    assert.match(content.innerHTML, /36 min/, 'deadheadNote renders unservedGap minutes');
    assert.match(content.innerHTML, /15 min/, 'deadheadNote renders plannedHeadwayMinutes');
    assert.match(content.innerHTML, /drilldown-trip-row is-deadhead is-clicked-trip/, 'renders deadhead trip header');
    assert.match(content.innerHTML, /no és un pas real/, 'deadhead context detail');
    assert.match(summary.innerHTML, /drilldown-bus-chip">BUS-301/, 'renders bus chip');
    assert.match(summary.innerHTML, /podrien ser de més d&#39;un autobús/, 'renders vehicleAmbiguous warning');
    assert.match(summary.innerHTML, /5 posicions/, 'renders gpsCell trail points badge');
    assert.match(summary.innerHTML, /Enviada per l&#39;operador/, 'renders observed provenance');

    // 3b. backward_leg verdict + backward trip header + busCell vehicleIdGapExplained + gpsCell expired
    app._renderIncidentDrilldown({
      stopName: 'Ronda Central',
      episode: {
        verdict: 'backward_leg',
        peakDelayMins: 26,
        distinctVehicles: [],
        tripKey: { endTs: Date.UTC(2026, 9, 15, 8, 0, 0) }, // 8h older than FakeDate (16:00) > 6h retention
        evidence: {
          vehicleIdGapExplained: true,
          snapshotTrailPoints: 0,
          snapshotRetentionHours: 6,
          timesProvenance: 'derived_timetable'
        },
        backwardLeg: {
          lastServedStop: 'Parc Nord',
          lastServedTime: '10:07:00',
          lastServedDelay: 26,
          vehicleId: 'BUS-302',
          lowestStop: 'Plaça Sud',
          stepsBack: 6,
          visitCount: 8,
          fromTime: '10:13:00',
          toTime: '10:30:00'
        },
        run: makeBaseRun({
          trips: [{
            isDeadhead: true,
            isClickedTrip: true,
            phantomKind: 'backward',
            startIndex: 0,
            fromTime: '10:13:00',
            toTime: '10:30:00'
          }],
          stops: [{
            stopName: 'Plaça Sud',
            time: '10:20:00',
            delayMins: 26,
            phantom: true,
            isClicked: true
          }]
        })
      }
    }, 'L8', 'Ronda Central', false);

    assert.match(content.innerHTML, /Recorregut en sentit invers/, 'backward_leg headline title');
    assert.match(content.innerHTML, /de Parc Nord/, 'Catalan "de" before consonant stop name');
    assert.match(content.innerHTML, /anava enrere pel recorregut/, 'backward_leg trip header & context');
    assert.match(summary.innerHTML, /anteriors al 19\/09\/2026/, 'busCell vehicleIdGapExplained note');
    assert.match(summary.innerHTML, /Ja no disponibles/, 'gpsCell expired label');
    assert.match(summary.innerHTML, /Només es guarden 6 h/, 'gpsCell retention hours note');

    // 3c. tripRelink verdict + busCell no-ID + gpsCell none (recent timestamp)
    app._renderIncidentDrilldown({
      stopName: 'Carrer Est',
      episode: {
        verdict: 'trip_relink',
        peakDelayMins: 50,
        distinctVehicles: [],
        tripKey: { endTs: Date.UTC(2026, 9, 15, 15, 30, 0) }, // 30m ago < 2h default retention
        evidence: { snapshotTrailPoints: 0 },
        tripRelink: { stopName: 'Carrer Est', delayBefore: 50, delayAfter: 0 },
        run: makeBaseRun()
      }
    }, 'L8', 'Carrer Est', false);

    assert.match(content.innerHTML, /Viatge reassignat pel SAE/, 'tripRelink headline title');
    assert.match(content.innerHTML, /Carrer Est/, 'tripRelink headline stop name');
    assert.match(summary.innerHTML, /no va enviar l&#39;identificador del bus/, 'busCell no-ID danger label');
    assert.match(summary.innerHTML, /Cap posició guardada/, 'gpsCell none warning label');

    // 3d. delay_jump verdict
    app._renderIncidentDrilldown({
      stopName: 'Parc Sud',
      episode: {
        verdict: 'delay_jump',
        peakDelayMins: 30,
        distinctVehicles: ['BUS-303'],
        delayJump: {
          vehicleId: 'BUS-303',
          delayBefore: 1,
          beforeStop: 'Plaça Sud',
          beforeTime: '14:12',
          delayAfter: 30,
          jumpStop: 'Parc Sud',
          jumpTime: '14:15',
          elapsedMins: 3
        },
        run: makeBaseRun()
      }
    }, 'L7', 'Parc Sud', false);

    assert.match(content.innerHTML, /Salt de retard impossible/, 'delay_jump headline title');
    assert.match(content.innerHTML, /expedició que el bus no feia/, 'delay_jump context detail');

    // 3e. !run fallback with ep.rawRows and empty rawRows
    app._renderIncidentDrilldown({
      stopName: 'Parada Raw',
      episode: {
        verdict: 'derived_only',
        peakDelayMins: 11,
        distinctVehicles: ['BUS-304'],
        rawRows: [
          {
            stopName: 'Parada Raw',
            direction: 0,
            formattedDate: '2026-10-15 11:22:33',
            delayMins: 11,
            isRealTime: true,
            scheduledTime: '11:11:00',
            actualTime: '11:22:00',
            timesProvenance: 'derived_timetable'
          }
        ]
      }
    }, 'L1', 'Parada Raw', false);

    assert.match(content.innerHTML, /Recorregut no disponible/, '!run fallback headline');
    assert.match(content.innerHTML, /11:22/, '!run maps rawRows formattedDate time');
    assert.match(content.innerHTML, /Parada Raw/, '!run renders rawRows stopName');

    app._renderIncidentDrilldown({
      stopName: 'Parada Buida',
      episode: { verdict: 'unknown_verdict', peakDelayMins: 0, rawRows: [] }
    }, 'L1', 'Parada Buida', false);
    assert.match(content.innerHTML, /Cap mostra/, 'empty rawRows renders invNoRows');
    assert.match(summary.innerHTML, /Sense veredicte/, 'unknown verdict falls back to verdictNone');

    // 3f. All 5 sum.pattern values + unknown fallback, single/plural stops, single/no bus
    const patterns = [
      ['sustained', /Retard sostingut/],
      ['building', /Retard creixent/],
      ['recovering', /Retard que es recupera/],
      ['variable', /Retard variable/],
      ['isolated', /Registre aïllat/],
      ['unexpected_pat', /Retard variable/]
    ];
    for (const [pat, expectedRe] of patterns) {
      app._renderIncidentDrilldown({
        stopName: 'Avinguda Central',
        episode: {
          verdict: 'corroborated',
          peakDelayMins: 15,
          distinctVehicles: pat === 'isolated' ? [] : ['BUS-400'],
          run: makeBaseRun({
            summary: {
              pattern: pat,
              minDelay: 8,
              maxDelay: 15,
              firstDelay: 15,
              lastDelay: 8,
              stopCount: pat === 'sustained' ? 1 : 4,
              fromTime: pat === 'isolated' ? '' : '10:00:00',
              toTime: pat === 'isolated' ? '' : '10:20:00'
            }
          })
        }
      }, 'L1', 'Avinguda Central', false);
      assert.match(content.innerHTML, expectedRe, `pattern=${pat} renders expected headline`);
    }

    // 3g. All remaining verdict evidence entries
    for (const [verdict, expectedRe] of [
      ['poll_inflated', /Mostres repetides/],
      ['unverifiable', /No verificable/],
      ['telemetry_anomaly', /Fora de servei/]
    ]) {
      app._renderIncidentDrilldown({
        stopName: 'Plaça Sud',
        episode: { verdict, peakDelayMins: 10, distinctVehicles: ['BUS-401'], run: makeBaseRun() }
      }, 'L1', 'Plaça Sud', false);
      assert.match(summary.innerHTML, expectedRe, `verdict=${verdict} renders localized summary`);
    }

    // 3h. originNote (onTime + between/turn/default events + tripsBefore=1 & 3 + gradual + since)
    //     plus .drilldown-jump click handler scrolling scroller to originRow / trip header
    const scrollerStub = makeEl('scroller', { scrollTop: 999 });
    const headRowStub = makeEl('head-row', { offsetHeight: 32 });
    const anchorRowStub = makeEl('anchor-row', { offsetTop: 200 });
    const tripHeaderStub = makeEl('trip-hdr', { offsetTop: 80, classes: ['drilldown-trip-row'] });
    const originRowStub = makeEl('origin-row', { offsetTop: 120, previousElementSibling: tripHeaderStub });
    const jumpBtnStub = makeEl('jump-btn');
    const thStubs = [makeEl('th0'), makeEl('th1'), makeEl('th2'), makeEl('th3'), makeEl('th4')];

    content.querySelector = (sel) => ({
      '.drilldown-table-scroll': scrollerStub,
      'tr.is-clicked-trip': anchorRowStub,
      '.drilldown-samples-table thead tr': headRowStub,
      'tr.is-origin-start': originRowStub,
      '.drilldown-jump': jumpBtnStub
    }[sel] || null);
    content.querySelectorAll = (sel) => (sel === '.drilldown-samples-table thead th[scope="col"]' ? thStubs : []);

    app._renderIncidentDrilldown({
      stopName: 'Avinguda Central',
      episode: {
        verdict: 'corroborated',
        peakDelayMins: 18,
        distinctVehicles: ['BUS-500'],
        run: makeBaseRun({
          trips: [
            {
              isClickedTrip: true,
              startIndex: 0,
              towards: 'Estació Nord',
              fromTime: '10:05:00',
              toTime: '10:22:00',
              firstDelay: 12,
              lastDelay: 18
            },
            {
              isClickedTrip: false,
              startIndex: 1,
              towards: 'Plaça Sud',
              fromTime: '10:30:00',
              toTime: '10:45:00',
              firstDelay: 0,
              lastDelay: 2,
              joinedMidRoute: {
                skippedCount: 4,
                firstSkipped: 'Estació Nord',
                lastSkipped: 'Carrer Est',
                evidence: { signal: 'kept', snapshots: 6, fromTs: Date.UTC(2026, 9, 15, 8, 22), toTs: Date.UTC(2026, 9, 15, 8, 30) }
              }
            }
          ],
          origin: {
            tripsBefore: 3,
            onTime: { time: '09:10:00', stopName: 'Plaça Sud', delayMins: 2 },
            events: [
              { kind: 'between', previousStop: 'Plaça Sud', stopName: 'Carrer Est', fromTime: '09:15:00', toTime: '09:22:00', fromDelay: 2, toDelay: 9 },
              { kind: 'turn', previousStop: 'Carrer Est', stopName: 'Estació Nord', fromTime: '09:30:00', toTime: '09:42:00', fromDelay: 9, toDelay: 14 },
              { kind: 'at', stopName: 'Avinguda Central', fromTime: '09:50:00', toTime: '10:05:00', fromDelay: 14, toDelay: 18 }
            ]
          }
        })
      }
    }, 'L1', 'Avinguda Central', false);

    assert.match(content.innerHTML, /drilldown-origin/, 'renders originNote callout');
    assert.match(content.innerHTML, /entre <strong>Plaça Sud<\/strong> i <strong>Carrer Est<\/strong>|Plaça Sud.*Carrer Est/, 'renders between origin event');
    assert.match(content.innerHTML, /Estació Nord/, 'renders turn origin event');
    assert.match(content.innerHTML, /Avinguda Central/, 'renders default at origin event');
    assert.match(content.innerHTML, /Per què el retard desapareix després\?/, 'renders shortTurnNote when nextTrip joinedMidRoute');
    assert.equal(thStubs[0].textContent, 'Pas', 'localizes table header 0');
    assert.equal(thStubs[4].textContent, 'Senyal', 'localizes table header 4');
    assert.equal(scrollerStub.scrollTop, 200 - 32, 'initializes scrollTop to clicked trip minus sticky header');

    jumpBtnStub.dispatchEvent({ type: 'click', target: jumpBtnStub, preventDefault() {} });
    assert.equal(scrollerStub.scrollTop, 80 - 32, '.drilldown-jump click scrolls to preceding trip header row');

    // originNote with !origin.onTime (origin.since), tripsBefore=1, and empty events (gradual)
    app._renderIncidentDrilldown({
      stopName: 'Avinguda Central',
      episode: {
        verdict: 'corroborated',
        peakDelayMins: 16,
        distinctVehicles: ['BUS-501'],
        run: makeBaseRun({
          origin: {
            tripsBefore: 1,
            onTime: null,
            since: { time: '08:40:00', delayMins: 6 },
            events: []
          }
        })
      }
    }, 'L1', 'Avinguda Central', false);
    assert.match(content.innerHTML, /08:40/, 'originNote renders origin.since fallback');
    assert.match(content.innerHTML, /gradual|a poc a poc/i, 'originNote renders gradual fallback when events is empty');

    ok('_renderIncidentDrilldown covers all verdicts, patterns, origin events, jump scroll, cells, and fallbacks');
  }

  // ── 4. _trajectoryOutcome (all 8 named endReasons + default) ──────────
  {
    const { app } = createDrilldownEnv();
    const t0 = Date.UTC(2026, 9, 15, 10, 15, 0); // 12:15 Europe/Madrid (CEST)
    const tNext = t0 + 9 * 60 * 1000;            // 12:24 Europe/Madrid

    assert.match(
      app._trajectoryOutcome({ endReason: 'recovered', endStop: 'Plaça Sud', endMomentTs: t0, endDelayMins: 2 }),
      /Recuperat a Plaça Sud.*\+2 min/
    );
    assert.match(
      app._trajectoryOutcome({
        endReason: 'trip_change',
        endStop: 'Estació Nord',
        endMomentTs: t0,
        endDelayMins: 22,
        nextTrip: { stopName: 'Parc Sud', ts: tNext, delayMins: 0 }
      }),
      /d'Estació Nord.*9 min sense registres.*Parc Sud.*0 min/
    );
    assert.match(
      app._trajectoryOutcome({ endReason: 'trip_change', lastStop: 'Parc Sud', endDelayMins: 15 }),
      /de Parc Sud/,
      'trip_change works without endMomentTs or nextTrip'
    );
    assert.match(
      app._trajectoryOutcome({
        endReason: 'end_of_line',
        endStop: 'Terminal Est',
        endMomentTs: t0,
        endDelayMins: 14,
        nextTrip: { stopName: 'Terminal Est', ts: tNext, delayMins: 1 }
      }),
      /Terminal Est \(final de línia\).*\+14 min.*Torna a sortir/
    );
    assert.match(
      app._trajectoryOutcome({ endReason: 'end_of_line', endStop: 'Terminal Est', endDelayMins: 9 }),
      /Terminal Est \(final de línia\)/
    );
    assert.match(
      app._trajectoryOutcome({ endReason: 'signal_lost', endStop: 'Ronda Oest', endMomentTs: t0, endDelayMins: 17 }),
      /Sense registres des de les 12:15.*Ronda Oest.*\+17 min/
    );
    assert.match(
      app._trajectoryOutcome({ endReason: 'signal_lost', endStop: 'Ronda Oest', endDelayMins: 17 }),
      /Sense registres des de les --:--/,
      'signal_lost falls back to --:-- when endMomentTs missing'
    );
    assert.match(app._trajectoryOutcome({ endReason: 'ongoing' }), /Encara en curs/);
    assert.match(app._trajectoryOutcome({ endReason: 'relinked' }), /reassignar el bus/);
    assert.match(app._trajectoryOutcome({ endReason: 'deadhead_return' }), /deixar de servir el viatge/);
    assert.match(
      app._trajectoryOutcome({ endReason: 'backward_leg', endStop: 'Carrer Est', endMomentTs: t0 }),
      /tornar enrere.*Carrer Est/
    );
    assert.equal(app._trajectoryOutcome({ endReason: 'unknown_reason' }), '', 'default returns empty string');

    ok('_trajectoryOutcome covers all 8 named endReason cases plus default');
  }

  // ── 5. _shortTurnNote (all 4 signals + unknown + missing timestamps) ──
  {
    const { app } = createDrilldownEnv();
    const fromTs = Date.UTC(2026, 9, 15, 10, 0, 0);
    const toTs = Date.UTC(2026, 9, 15, 10, 12, 0);

    const makeTrip = (evidence, extra = {}) => ({
      towards: 'Estació Nord',
      joinedMidRoute: {
        skippedCount: 5,
        firstSkipped: 'Parada A',
        lastSkipped: 'Parada E',
        evidence
      },
      ...extra
    });

    // lost: prefers non-feedWide & non-atTerminal gap with stopName
    const lostHtml = app._shortTurnNote(makeTrip({
      signal: 'lost',
      fromTs,
      toTs,
      gaps: [
        { feedWide: true, atTerminal: false, gapSec: 300, stopName: 'Ignored' },
        { feedWide: false, atTerminal: false, gapSec: 185, stopName: 'Pont Central' }
      ]
    }), 'Plaça Sud');
    assert.match(lostHtml, /va perdre el senyal GPS/);
    assert.match(lostHtml, /185 s, a prop de Pont Central/);
    assert.match(lostHtml, /Parada A → Parada E/);

    // lost: fallback to first gap without stopName and missing timestamps
    const lostFallback = app._shortTurnNote({
      joinedMidRoute: {
        skippedCount: 3,
        evidence: { signal: 'lost', gaps: [{ feedWide: true, gapSec: 120 }] }
      }
    }, 'Plaça Sud');
    assert.match(lostFallback, /en aquest tram/);
    assert.match(lostFallback, /\(120 s\)/);

    // feed_stalled
    const stalledHtml = app._shortTurnNote(makeTrip({ signal: 'feed_stalled', fromTs, toTs }), 'Plaça Sud');
    assert.match(stalledHtml, /cap bus va enviar posicions/);
    assert.match(stalledHtml, /Entre les 12:00 i les 12:12/);

    // terminal
    const terminalHtml = app._shortTurnNote(makeTrip({ signal: 'terminal', fromTs, toTs }), 'Plaça Sud');
    assert.match(terminalHtml, /aturat a la capçalera/);

    // kept
    const keptHtml = app._shortTurnNote(makeTrip({ signal: 'kept', fromTs, toTs, snapshots: 9 }), 'Plaça Sud');
    assert.match(keptHtml, /va continuar enviant posicions GPS.*9 guardades/);

    // unknown / default
    const unknownHtml = app._shortTurnNote(makeTrip({ signal: 'mystery' }), 'Plaça Sud');
    assert.match(unknownHtml, /No hi ha dades de senyal d&#39;aquest tram/);

    // missing evidence object defaults to unknown
    const noEvHtml = app._shortTurnNote({ joinedMidRoute: { skippedCount: 2 } }, 'Plaça Sud');
    assert.match(noEvHtml, /No hi ha dades de senyal/);

    ok('_shortTurnNote covers all 4 signals, unknown/default, and missing timestamp fallback');
  }

  // ── 6. _timesProvenanceLabel (all 4 keys + default) ───────────────────
  {
    const { app } = createDrilldownEnv();
    assert.match(app._timesProvenanceLabel('observed'), /u-text-live.*Enviada per l&#39;operador/);
    assert.match(app._timesProvenanceLabel('derived_timetable'), /u-text-secondary.*Calculada per Arribo!/);
    assert.match(app._timesProvenanceLabel('derived_timetable_backfill'), /u-text-warning.*Aproximada a posteriori/);
    assert.match(app._timesProvenanceLabel('mixed'), /u-text-secondary.*Diverses fonts/);
    assert.match(app._timesProvenanceLabel(undefined), /u-text-muted.*No disponible/);
    assert.match(app._timesProvenanceLabel('other'), /u-text-muted.*No disponible/);

    ok('_timesProvenanceLabel covers all 4 provenance keys plus default');
  }

  // ── 7. HTML escaping & real i18n localization (ca / es / en) ──────────
  {
    const env = createDrilldownEnv();
    const { app, content, summary, windowObj } = env;
    const xssStop = '<script>alert("stop")</script> \'Parada\'';
    const xssBus = 'BUS"<script>1</script>\'';

    app._renderIncidentDrilldown({
      stopName: xssStop,
      episode: {
        verdict: 'deadhead_return',
        peakDelayMins: 25,
        distinctVehicles: [xssBus],
        deadheadReturn: {
          lastServedStop: xssStop,
          lastServedTime: '11:00',
          lastServedDelay: 25,
          vehicleId: xssBus,
          resumeStop: xssStop,
          resumeTime: '11:15',
          skippedFrom: xssStop,
          skippedTo: xssStop,
          oppositeTripMinutes: 20,
          returnMinutes: 15,
          phantoms: [{ stopName: xssStop, delayMins: 40 }]
        },
        run: makeBaseRun({
          stops: [{
            stopName: xssStop,
            time: '11:05:00',
            delayMins: 25,
            isRealTime: true,
            isClicked: true
          }]
        })
      }
    }, 'L1', xssStop, false);

    assert.ok(!content.innerHTML.includes('<script>'), 'no unescaped <script> in drilldown content');
    assert.ok(!summary.innerHTML.includes('<script>'), 'no unescaped <script> in drilldown summary');
    assert.match(content.innerHTML, /&lt;script&gt;alert\(&quot;stop&quot;\)&lt;\/script&gt;/, 'stop name escaped in content');
    assert.match(summary.innerHTML, /BUS&quot;&lt;script&gt;1&lt;\/script&gt;&#39;/, 'vehicle ID escaped in summary');

    // Escaping in _trajectoryOutcome and _shortTurnNote
    const outXss = app._trajectoryOutcome({
      endReason: 'recovered',
      endStop: xssStop,
      endDelayMins: 1
    });
    assert.ok(!outXss.includes('<script>'), 'no raw <script> in _trajectoryOutcome');
    assert.match(outXss, /&lt;script&gt;/, 'stop escaped in _trajectoryOutcome');

    const stXss = app._shortTurnNote({
      towards: xssStop,
      joinedMidRoute: {
        skippedCount: 2,
        firstSkipped: xssStop,
        lastSkipped: xssStop,
        evidence: { signal: 'lost', gaps: [{ gapSec: 95, stopName: xssStop }] }
      }
    }, xssStop);
    assert.ok(!stXss.includes('<script>'), 'no raw <script> in _shortTurnNote');
    assert.match(stXss, /&lt;script&gt;/, 'stop escaped in _shortTurnNote');

    // Real i18n switching: ES and EN
    windowObj.ArriboI18n.setLang('es');
    assert.equal(app.lang(), 'es', 'switches to Spanish');
    assert.match(app._timesProvenanceLabel('observed'), /Enviada por el operador/);
    assert.equal(app._afterStop('Estación Norte'), 'de Estación Norte');

    windowObj.ArriboI18n.setLang('en');
    assert.equal(app.lang(), 'en', 'switches to English');
    assert.match(app._timesProvenanceLabel('observed'), /Sent by operator/);
    assert.equal(app._afterStop('North Station'), 'North Station');

    ok('HTML escaping neutralizes <script> and quotes, and real dades ca/es/en i18n bundles localize output');
  }

  console.log('\n🎉 ALL OBSERVATORI DRILL-DOWN VERDICTS TESTS PASSED');
}

runTests().catch(err => {
  console.error('\n❌ OBSERVATORI DRILL-DOWN VERDICTS TESTS FAILED:', err);
  process.exit(1);
});
