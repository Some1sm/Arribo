'use strict';

const assert = require('node:assert/strict');
const { performance } = require('node:perf_hooks');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...cs) { cs.forEach(c => set.add(c)); },
    remove(...cs) { cs.forEach(c => set.delete(c)); },
    toggle(c, force) {
      if (force === undefined) {
        if (set.has(c)) set.delete(c);
        else set.add(c);
        return set.has(c);
      }
      if (force) set.add(c);
      else set.delete(c);
      return set.has(c);
    },
    contains(c) { return set.has(c); },
    toArray() { return [...set]; }
  };
}

function decodeHtmlEntities(str) {
  return String(str ?? '')
    .replace(/&amp;/g, '&')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&apos;/g, "'");
}

function createAppHarness(opts = {}) {
  const elements = new Map();
  const docListeners = new Map();
  const winListeners = new Map();
  const selectorLists = new Map();
  const pendingFetches = [];
  const announcements = [];
  const consoleWarns = [];
  const consoleErrors = [];
  const bodyChildren = [];
  const execCommands = [];
  const prompts = [];
  const vibrations = [];
  const notifications = [];
  const permissionRequests = [];
  const audioContexts = [];
  const geoWatches = [];
  const clearedWatches = [];

  let now = opts.startNow ?? new Date(2026, 8, 5, 14, 0, 0).getTime();
  let nextTimerId = 1;
  let nextWatchId = 1;
  const timers = new Map();
  const intervals = new Map();

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + Math.max(0, Number(delay) || 0) });
    return id;
  }
  function fakeClearTimeout(id) {
    timers.delete(id);
  }
  function fakeSetInterval(fn, period) {
    const id = nextTimerId++;
    const p = Math.max(1, Number(period) || 1);
    intervals.set(id, { fn, period: p, nextAt: now + p });
    return id;
  }
  function fakeClearInterval(id) {
    intervals.delete(id);
  }

  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(now);
      else super(...args);
    }
    static now() {
      return now;
    }
  }

  async function flushMicrotasks(rounds = 8) {
    for (let i = 0; i < rounds; i++) {
      await new Promise(resolve => setImmediate(resolve));
    }
  }

  async function advance(ms) {
    const target = now + ms;
    while (true) {
      let earliest = null;
      for (const [id, t] of timers) {
        if (t.at <= target && (!earliest || t.at < earliest.at)) {
          earliest = { kind: 'timeout', id, at: t.at, fn: t.fn };
        }
      }
      for (const [id, it] of intervals) {
        if (it.nextAt <= target && (!earliest || it.nextAt < earliest.at)) {
          earliest = { kind: 'interval', id, at: it.nextAt, fn: it.fn, it };
        }
      }
      if (!earliest) break;
      now = earliest.at;
      if (earliest.kind === 'timeout') {
        timers.delete(earliest.id);
      } else {
        earliest.it.nextAt += earliest.it.period;
      }
      earliest.fn();
      await flushMicrotasks();
    }
    now = target;
    await flushMicrotasks();
  }

  function makeEl(id = '', extra = {}) {
    const listeners = new Map();
    const attrs = new Map(Object.entries(extra.attrs || {}));
    const subElements = new Map();
    const subElementLists = new Map();
    const children = [];
    let html = '';
    let value = extra.value ?? '';
    let idVal = id;
    const el = {
      tagName: extra.tagName || 'DIV',
      textContent: extra.textContent ?? '',
      hidden: Boolean(extra.hidden),
      disabled: false,
      focused: false,
      scrolledIntoView: [],
      removed: false,
      title: extra.title ?? '',
      placeholder: extra.placeholder ?? '',
      parentNode: null,
      children,
      style: { cssText: '', display: '', width: '' },
      dataset: { ...(extra.dataset || {}) },
      classList: makeClassList(extra.classes || []),
      get id() { return idVal; },
      set id(v) {
        idVal = String(v);
        if (idVal) elements.set(idVal, el);
      },
      get className() { return el.classList.toArray().join(' '); },
      set className(v) {
        el.classList = makeClassList(String(v || '').split(/\s+/).filter(Boolean));
      },
      get value() { return value; },
      set value(v) { value = String(v ?? ''); },
      get innerHTML() { return html; },
      set innerHTML(v) {
        html = String(v ?? '');
        if (el.tagName === 'TEXTAREA') {
          value = decodeHtmlEntities(html);
        }
        if (html.includes('id="rail-alerts-list"') && !subElements.has('#rail-alerts-list')) {
          const listEl = makeEl('rail-alerts-list', { tagName: 'UL' });
          subElements.set('#rail-alerts-list', listEl);
          elements.set('rail-alerts-list', listEl);
        }
      },
      appendChild(child) {
        children.push(child);
        child.parentNode = el;
        if (child.id) elements.set(child.id, child);
        return child;
      },
      removeChild(child) {
        const idx = children.indexOf(child);
        if (idx >= 0) children.splice(idx, 1);
        child.parentNode = null;
        return child;
      },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      removeEventListener(type, fn) {
        const list = listeners.get(type);
        if (!list) return;
        const idx = list.indexOf(fn);
        if (idx >= 0) list.splice(idx, 1);
      },
      dispatchEvent(ev) {
        const event = {
          defaultPrevented: false,
          preventDefault() { this.defaultPrevented = true; },
          stopPropagation() {},
          target: el,
          ...ev
        };
        for (const fn of [...(listeners.get(event.type) || [])]) fn(event);
        return event;
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      setSubElement(sel, child) { subElements.set(sel, child); return child; },
      setSubElementList(sel, list) { subElementLists.set(sel, list); return list; },
      querySelector(sel) {
        if (subElements.has(sel)) return subElements.get(sel);
        if (sel.startsWith('#')) {
          const found = elements.get(sel.slice(1));
          if (found) return found;
        }
        return null;
      },
      querySelectorAll(sel) {
        return subElementLists.get(sel) || [];
      },
      focus() { el.focused = true; },
      select() {},
      scrollIntoView(arg) { el.scrolledIntoView.push(arg); },
      remove() {
        el.removed = true;
        if (el.id && elements.get(el.id) === el) elements.delete(el.id);
        if (el.parentNode && typeof el.parentNode.removeChild === 'function') {
          el.parentNode.removeChild(el);
        }
        const idx = bodyChildren.indexOf(el);
        if (idx >= 0) bodyChildren.splice(idx, 1);
      }
    };
    if (idVal) elements.set(idVal, el);
    return el;
  }

  function ensureEl(id, extra = {}) {
    if (!elements.has(id)) makeEl(id, extra);
    return elements.get(id);
  }

  const documentObj = {
    title: '',
    hidden: false,
    documentElement: { setAttribute() {}, getAttribute() { return null; } },
    head: { appendChild() {} },
    body: {
      children: bodyChildren,
      appendChild(el) {
        bodyChildren.push(el);
        el.parentNode = documentObj.body;
        if (el.id) elements.set(el.id, el);
        return el;
      },
      removeChild(el) {
        const idx = bodyChildren.indexOf(el);
        if (idx >= 0) bodyChildren.splice(idx, 1);
        el.parentNode = null;
        return el;
      }
    },
    getElementById(id) {
      return elements.has(id) ? elements.get(id) : null;
    },
    querySelector(sel) {
      const list = selectorLists.get(sel);
      return list && list.length ? list[0] : null;
    },
    querySelectorAll(sel) {
      return selectorLists.get(sel) || [];
    },
    execCommand(cmd) {
      execCommands.push(cmd);
      return true;
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = docListeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(ev) {
      const event = typeof ev === 'string' ? { type: ev } : ev;
      for (const fn of [...(docListeners.get(event.type) || [])]) fn(event);
    },
    createElement(tag) {
      return makeEl('', { tagName: tag.toUpperCase() });
    }
  };

  function fakeFetch(url, init = {}) {
    const d = deferred();
    const signal = init?.signal || null;
    const record = {
      url: String(url),
      init,
      signal,
      settled: false,
      resolveJson(body, { ok = true, status = 200 } = {}) {
        if (record.settled) return;
        record.settled = true;
        d.resolve({ ok, status, json: async () => body });
      },
      rejectWith(err) {
        if (record.settled) return;
        record.settled = true;
        d.reject(err);
      }
    };
    if (signal) {
      const onAbort = () => {
        const err = new Error('The operation was aborted.');
        err.name = 'AbortError';
        record.rejectWith(err);
      };
      if (signal.aborted) onAbort();
      else signal.addEventListener('abort', onAbort, { once: true });
    }
    pendingFetches.push(record);
    return d.promise;
  }

  let audioThrow = false;
  class FakeAudioContext {
    constructor() {
      if (audioThrow) throw new Error('AudioContext blocked');
      this.currentTime = 1.5;
      this.destination = { kind: 'destination' };
      this.oscillators = [];
      this.gains = [];
      audioContexts.push(this);
    }
    createOscillator() {
      const osc = {
        type: '',
        freqCalls: [],
        connectedTo: [],
        started: false,
        stoppedAt: null,
        frequency: {
          setValueAtTime(v, t) { osc.freqCalls.push(['set', v, t]); },
          exponentialRampToValueAtTime(v, t) { osc.freqCalls.push(['ramp', v, t]); }
        },
        connect(dest) { osc.connectedTo.push(dest); },
        start() { osc.started = true; },
        stop(t) { osc.stoppedAt = t; }
      };
      this.oscillators.push(osc);
      return osc;
    }
    createGain() {
      const g = {
        gainCalls: [],
        connectedTo: [],
        gain: {
          setValueAtTime(v, t) { g.gainCalls.push(['set', v, t]); },
          exponentialRampToValueAtTime(v, t) { g.gainCalls.push(['ramp', v, t]); }
        },
        connect(dest) { g.connectedTo.push(dest); }
      };
      this.gains.push(g);
      return g;
    }
  }

  class FakeNotification {
    constructor(title, options) {
      this.title = title;
      this.options = options;
      notifications.push({ title, options });
    }
    static requestPermission() {
      permissionRequests.push(FakeNotification.permission);
      return Promise.resolve(FakeNotification.permission);
    }
  }
  FakeNotification.permission = 'default';

  const i18nStub = {
    lang: opts.lang || 'ca',
    t(key, vars) {
      if (!vars) return key;
      const parts = Object.keys(vars).sort().map(k => `${k}=${vars[k]}`);
      return `${key}(${parts.join(',')})`;
    }
  };

  const storageMap = new Map();
  const navigatorObj = {
    language: 'ca',
    userAgent: opts.userAgent || 'Mozilla/5.0 (X11; Linux x86_64)',
    onLine: true,
    vibrate(pattern) {
      vibrations.push(pattern);
      return true;
    },
    geolocation: {
      watchPosition(success, error, options) {
        const id = nextWatchId++;
        geoWatches.push({ id, success, error, options });
        return id;
      },
      clearWatch(id) {
        clearedWatches.push(id);
      }
    },
    share: undefined,
    clipboard: undefined
  };

  const sandbox = {
    console: {
      log() {},
      warn(...args) { consoleWarns.push(args.map(String).join(' ')); },
      error(...args) { consoleErrors.push(args.map(String).join(' ')); }
    },
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    setInterval: fakeSetInterval,
    clearInterval: fakeClearInterval,
    requestAnimationFrame(fn) { fn(); return 1; },
    cancelAnimationFrame() {},
    AbortController,
    DOMException,
    URLSearchParams,
    Map,
    Set,
    Date: FakeDate,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    Boolean,
    RegExp,
    Promise,
    Error,
    TypeError,
    isNaN,
    parseInt,
    encodeURIComponent,
    fetch: fakeFetch,
    prompt(msg, text) { prompts.push({ msg, text }); },
    localStorage: {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); }
    },
    navigator: navigatorObj,
    Notification: FakeNotification,
    AudioContext: FakeAudioContext,
    isSecureContext: true,
    location: {
      origin: 'https://arribo.example',
      protocol: 'https:',
      host: 'arribo.example',
      pathname: '/',
      hash: '',
      search: ''
    },
    document: documentObj,
    ArriboI18n: i18nStub,
    window: null
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = (type, fn) => {
    if (!winListeners.has(type)) winListeners.set(type, []);
    winListeners.get(type).push(fn);
  };
  sandbox.removeEventListener = (type, fn) => {
    const list = winListeners.get(type);
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx >= 0) list.splice(idx, 1);
  };
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  const realUtils = sandbox.TransitUtils;
  sandbox.TransitUtils = {
    ...realUtils,
    announceStatus(msg, politeness) {
      announcements.push({ msg, politeness });
    }
  };
  fl.runFilesInContext([fl.REQUESTS_FILE, fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  function createApp(overrides = {}) {
    const app = Object.create(sandbox.__TransitApp.prototype);
    Object.assign(app, {
      activeLineId: '1',
      activeDirection: '0',
      activeLineData: { id: '1', code: 'L1', color: '#ff00ff', activeBuses: [] },
      activeBuses: [],
      availableLines: [
        { id: '1', code: 'L1', name: 'Circular Mataró', agencyId: 'mataro', agency: 'Mataró Bus', directions: [{ dirId: '0' }, { dirId: '1' }] },
        { id: '2', code: 'L2', name: 'Cerdanyola', agencyId: 'mataro', agency: 'Mataró Bus', directions: [{ dirId: '0' }] }
      ],
      availableOperators: [
        { id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró Bus' },
        { id: 'amb', name: 'AMB Bus', shortName: 'AMB', positions: 'none' },
        { id: 'fgc', name: 'FGC', shortName: 'FGC', mode: 'rail' }
      ],
      catalogAllLines: [
        { id: 'L6', lineRef: 'fgc:L6', code: 'L6', name: 'Sarrià — Pl. Catalunya', agencyId: 'fgc', agency: 'FGC', mode: 'rail', openable: true }
      ],
      pollInterval: 20,
      fleetPollTimer: null,
      isTabVisible: true,
      soundEnabled: false,
      audioContext: null,
      activeProximityAlarm: null,
      alarmWatchId: null,
      linePickerSearch: '',
      linePickerFilter: 'all',
      ...overrides
    });
    return app;
  }

  return {
    sandbox,
    documentObj,
    navigatorObj,
    i18nStub,
    FakeNotification,
    elements,
    selectorLists,
    pendingFetches,
    announcements,
    consoleWarns,
    consoleErrors,
    storageMap,
    execCommands,
    prompts,
    vibrations,
    notifications,
    permissionRequests,
    audioContexts,
    geoWatches,
    clearedWatches,
    makeEl,
    ensureEl,
    createApp,
    flushMicrotasks,
    advance,
    setNow(ts) { now = ts; },
    setAudioThrow(flag) { audioThrow = flag; }
  };
}

// ============================================================================
// 1. Disruption time-window parsing & modal flows
// ============================================================================

function testIsDisruptionActiveTimeWindows() {
  const h = createAppHarness({ startNow: new Date(2026, 8, 5, 14, 0, 0).getTime() }); // 5 Sep 2026 14:00
  const app = h.createApp();

  assert.equal(app.isDisruptionActive(null), false);
  assert.equal(app.isDisruptionActive({ title: 'Notice', active: false }), false);

  // expiresAt past vs future vs invalid
  assert.equal(app.isDisruptionActive({ title: 'Past', expiresAt: new Date(2026, 8, 5, 13, 59, 0).toISOString() }), false);
  assert.equal(app.isDisruptionActive({ title: 'Future', expiresAt: new Date(2026, 8, 5, 14, 1, 0).toISOString() }), true);
  assert.equal(app.isDisruptionActive({ title: 'Invalid exp', expiresAt: 'not-a-date' }), true);

  // Catalan & Spanish open-ended phrases stay active even when an earlier date appears in text
  assert.equal(app.isDisruptionActive({ title: 'Des del 01/09/2026 fins nou avís', description: '' }), true);
  assert.equal(app.isDisruptionActive({ title: 'Obres', description: 'Tall 01/09/2026 fins a nou avis' }), true);
  assert.equal(app.isDisruptionActive({ title: 'Desvío 01/09/2026', description: 'Hasta nuevo aviso' }), true);

  // Date ranges: active on end day before 23:59:59, expired after end day
  assert.equal(app.isDisruptionActive({ title: 'Del 01/09 al 05/09', description: '' }), true);
  assert.equal(app.isDisruptionActive({ title: 'Del 01/09 al 04/09', description: '' }), false);
  assert.equal(app.isDisruptionActive({ title: 'Des del 01.09.26 fins al 05.09.26', description: '' }), true);
  assert.equal(app.isDisruptionActive({ title: 'Del 01/09 hasta el 04/09', description: '' }), false);

  // Standalone dates: latest date wins
  assert.equal(app.isDisruptionActive({ title: 'Tall 01/09/2026', description: 'Prorrogat 06/09/2026' }), true);
  assert.equal(app.isDisruptionActive({ title: 'Tall 03/09/2026', description: '' }), false);

  // Time bounds on the date: 14:00 now vs 14:30 (active) and 13:30 (expired)
  assert.equal(app.isDisruptionActive({ title: 'Tall 05/09/2026 fins a les 14.30 hores' }), true);
  assert.equal(app.isDisruptionActive({ title: 'Tall 05/09/2026 fins a les 13:30 h' }), false);
  assert.equal(app.isDisruptionActive({ title: 'Del 01/09 al 05/09 a 14.01 hores' }), true);
  assert.equal(app.isDisruptionActive({ title: 'Del 01/09 al 05/09 a 13.59 hores' }), false);
}

async function testOpenDisruptionsModalAndRenderList() {
  const h = createAppHarness({ startNow: new Date(2026, 8, 5, 14, 0, 0).getTime() });
  const backdrop = h.ensureEl('disruptions-modal-backdrop');
  const container = h.ensureEl('disruptions-list-container');
  const searchInput = h.ensureEl('disruptions-search-input', { tagName: 'INPUT' });

  const app = h.createApp({
    activeLineId: 'rodalies:R1',
    activeLineData: {
      code: 'R1',
      agency: 'Rodalies',
      railAlerts: [
        { header: 'Incidència senyalització', description: 'Retards de 15 min', lines: ['R1'] }
      ]
    }
  });

  // First open starts fetch #1
  const p1 = app.openDisruptionsModal('R1');
  assert.equal(backdrop.classList.contains('active'), true);
  assert.equal(searchInput.value, 'R1');
  assert.equal(h.pendingFetches.length, 1);
  const firstFetch = h.pendingFetches[0];
  assert.equal(firstFetch.signal.aborted, false);

  // Second open aborts fetch #1 and supersedes reqId
  const p2 = app.openDisruptionsModal('');
  assert.equal(firstFetch.signal.aborted, true, 'Second openDisruptionsModal must abort first request');
  assert.equal(h.pendingFetches.length, 2);

  // Settle fetch #2 with one active and one expired disruption
  h.pendingFetches[1].resolveJson({
    disruptions: [
      { title: 'Tall <b>Riera</b> &amp; Rambla', affectedLines: 'L1, L2', affectedCities: 'Mataró', description: 'Fins nou avís', active: true },
      { title: 'Tall antic 01/09/2026', affectedLines: 'L3', description: 'Expirat', active: true }
    ]
  });
  await Promise.all([p1, p2]);

  // Note: searchInput.value remained 'R1' because filterQuery was '' on second call,
  // so only the R1 railAlert matches 'R1'; clearing query via oninput shows both active items.
  assert.ok(container.innerHTML.includes('Incidència senyalització'));
  assert.ok(!container.innerHTML.includes('Tall Riera'));

  searchInput.oninput({ target: { value: '' } });
  assert.ok(container.innerHTML.includes('Incidència senyalització'));
  assert.ok(container.innerHTML.includes('Tall Riera &amp; Rambla'), 'HTML tags stripped and entities decoded then safely escaped');
  assert.ok(!container.innerHTML.includes('Tall antic'), 'Expired disruption must be filtered out');

  // Query filtering across cities, lines, and empty state
  app.renderDisruptionsList(app._lastDisruptions, 'mataró');
  assert.ok(container.innerHTML.includes('Tall Riera'));
  assert.ok(!container.innerHTML.includes('Incidència senyalització'));

  app.renderDisruptionsList(app._lastDisruptions, 'no-such-match');
  assert.ok(container.innerHTML.includes('app.disruptionsEmpty'));

  // Non-abort error renders error message
  const pErr = app.openDisruptionsModal();
  h.pendingFetches[2].rejectWith(new Error('502 Bad Gateway'));
  await pErr;
  assert.ok(container.innerHTML.includes('app.disruptionsError(err=502 Bad Gateway)'));

  // Cross-source & within-feed seenKeys deduplication (title|description) and empty field edge cases
  const dedupApp = h.createApp({
    activeLineId: 'rodalies:R1',
    activeLineData: {
      code: 'R1',
      agency: 'Rodalies',
      railAlerts: [
        { header: 'Tall R1', description: 'Obres entre Mataró i Arenys', lines: ['R1'] },
        { header: '', description: 'Només descripció', lines: ['R1'] },
        { header: 'Només títol', description: '', lines: ['R1'] },
        { header: '', description: '', lines: ['R1'] }
      ]
    }
  });
  searchInput.value = '';
  const pDedup = dedupApp.openDisruptionsModal();
  h.pendingFetches[3].resolveJson({
    disruptions: [
      // Exact duplicate of railAlert -> suppressed
      { title: 'Tall R1', description: 'Obres entre Mataró i Arenys', affectedLines: 'R1', affectedCities: 'Mataró', active: true },
      // Same title, different description -> kept
      { title: 'Tall R1', description: 'Servei alternatiu per carretera', affectedLines: 'R1', affectedCities: 'Mataró', active: true },
      // Duplicate pair within /api/disruptions feed -> only first kept
      { title: 'Afectació L2', description: 'Desviament per obres', affectedLines: 'L2', affectedCities: 'Mataró', active: true },
      { title: 'Afectació L2', description: 'Desviament per obres', affectedLines: 'L2', affectedCities: 'Mataró', active: true },
      // Empty title / empty description duplicates of railAlerts -> suppressed
      { title: '', description: 'Només descripció', affectedLines: 'L1', active: true },
      { title: 'Només títol', description: '', affectedLines: 'L1', active: true },
      { title: '', description: '', affectedLines: 'L1', active: true },
      // Distinct empty-title with different description -> kept
      { title: '', description: 'Altra descripció sense títol', affectedLines: 'L4', active: true }
    ]
  });
  await pDedup;

  const mergedKeys = Array.from(dedupApp._lastDisruptions, d => `${d.title || ''}|${d.description || ''}`);
  assert.deepEqual(mergedKeys, [
    'Tall R1|Obres entre Mataró i Arenys',
    '|Només descripció',
    'Només títol|',
    '|',
    'Tall R1|Servei alternatiu per carretera',
    'Afectació L2|Desviament per obres',
    '|Altra descripció sense títol'
  ], 'seenKeys suppresses exact cross-source, within-feed, and empty-field duplicates while keeping distinct descriptions');
  assert.equal(dedupApp._lastDisruptions[0].affectedCities, 'Rodalies', 'railAlert entry wins over duplicate /api/disruptions item');
  assert.equal((container.innerHTML.match(/Obres entre Mataró i Arenys/g) || []).length, 1);
  assert.equal((container.innerHTML.match(/Desviament per obres/g) || []).length, 1);
  assert.ok(container.innerHTML.includes('Servei alternatiu per carretera'));
  assert.ok(container.innerHTML.includes('Altra descripció sense títol'));
}

async function testDisruptionsModalSearchOptimizationAndDebounce() {
  const h = createAppHarness({ startNow: new Date(2026, 8, 5, 14, 0, 0).getTime() });
  const backdrop = h.ensureEl('disruptions-modal-backdrop');
  const container = h.ensureEl('disruptions-list-container');
  const searchInput = h.ensureEl('disruptions-search-input', { tagName: 'INPUT' });

  let textareaCreates = 0;
  const origCreateElement = h.documentObj.createElement.bind(h.documentObj);
  h.documentObj.createElement = (tag) => {
    if (String(tag).toLowerCase() === 'textarea') textareaCreates++;
    return origCreateElement(tag);
  };

  let innerHtmlWrites = 0;
  const origInnerHtmlDesc = Object.getOwnPropertyDescriptor(container, 'innerHTML');
  Object.defineProperty(container, 'innerHTML', {
    get() { return origInnerHtmlDesc.get.call(this); },
    set(v) {
      innerHtmlWrites++;
      origInnerHtmlDesc.set.call(this, v);
    },
    configurable: true
  });

  const app = h.createApp({ activeLineId: null, activeLineData: null });

  // Plain strings without '&' or '<' skip textarea creation while normalizing whitespace
  assert.equal(app.decodeHtml('  Servei   normal \n\t actiu  '), 'Servei normal actiu');
  assert.equal(textareaCreates, 0, 'decodeHtml must not create a textarea when input has no & or <');

  // Repeated HTML decodes reuse a single detached textarea
  assert.equal(app.decodeHtml('<b>Tall</b> &amp; Rambla'), 'Tall & Rambla');
  assert.equal(app.decodeHtml('<i>Obres</i>&nbsp;a&middot;Pl.&#39;s'), "Obres a·Pl.'s");
  assert.equal(textareaCreates, 1, 'decodeHtml must create at most one detached textarea');

  let activeChecks = 0;
  const origIsActive = app.isDisruptionActive.bind(app);
  app.isDisruptionActive = (d) => {
    activeChecks++;
    return origIsActive(d);
  };

  const pOpen = app.openDisruptionsModal('');
  h.pendingFetches[0].resolveJson({
    disruptions: [
      { title: 'Tall <b>Riera</b> &amp; Rambla', affectedLines: 'L1, L2', affectedCities: 'Mataró', affectedStops: 'Pl. Tereses', description: 'Fins nou avís', active: true },
      { title: 'Desviament <i>Centre</i>', affectedLines: 'L3', affectedCities: 'Argentona', description: 'Del 01/09 al 10/09', active: true },
      { title: 'Tall antic 01/09/2026', affectedLines: 'L4', affectedCities: 'Mataró', description: 'Expirat', active: true }
    ]
  });
  await pOpen;

  assert.equal(activeChecks, 3, 'isDisruptionActive runs once per unique fetched disruption');
  assert.equal(textareaCreates, 1, 'textarea is still created at most once after modal load');
  assert.ok(container.innerHTML.includes('Tall Riera &amp; Rambla'));
  assert.ok(container.innerHTML.includes('Desviament Centre'));
  assert.ok(!container.innerHTML.includes('Tall antic'));

  // Rapid typing coalesces into a single debounced render after 120ms
  const writesBeforeTyping = innerHtmlWrites;
  searchInput.value = 'a';
  searchInput.oninput({ target: { value: 'a' } });
  await h.advance(50);
  searchInput.value = 'arg';
  searchInput.oninput({ target: { value: 'arg' } });
  await h.advance(50);
  searchInput.value = 'argentona';
  searchInput.oninput({ target: { value: 'argentona' } });
  await h.advance(119);
  assert.equal(innerHtmlWrites, writesBeforeTyping, 'debounced search must not render before 120ms');
  assert.equal(activeChecks, 3, 'isDisruptionActive must not rerun on search keystrokes');

  await h.advance(1);
  assert.equal(innerHtmlWrites, writesBeforeTyping + 1, 'rapid typing coalesces into one DOM write');
  assert.ok(container.innerHTML.includes('Desviament Centre'));
  assert.ok(!container.innerHTML.includes('Tall Riera'));
  assert.equal(activeChecks, 3, 'isDisruptionActive must not rerun after debounced search');
  assert.equal(textareaCreates, 1, 'textarea is never re-allocated on keystrokes');

  // Re-rendering the same non-empty card set (e.g. on arribo:lang) skips container.innerHTML rewrite
  const writesBeforeLang = innerHtmlWrites;
  app.renderDisruptionsList(app._lastDisruptions, 'argentona');
  assert.equal(innerHtmlWrites, writesBeforeLang, 'unchanged non-empty results must skip innerHTML rewrite');
  assert.equal(activeChecks, 3, 'isDisruptionActive must not rerun on arribo:lang re-render');

  // Empty state DOES re-render on language switches so translated empty message updates
  app.renderDisruptionsList(app._lastDisruptions, 'no-such-match');
  const writesAfterEmpty = innerHtmlWrites;
  const origT = h.sandbox.TransitUtils.t;
  h.sandbox.TransitUtils.t = (key, vars) => (key === 'app.disruptionsEmpty' ? 'No results (EN)' : origT(key, vars));
  app.renderDisruptionsList(app._lastDisruptions, 'no-such-match');
  assert.equal(innerHtmlWrites, writesAfterEmpty + 1, 'empty state must re-render on language change');
  assert.ok(container.innerHTML.includes('No results (EN)'));
  h.sandbox.TransitUtils.t = origT;

  // Clearing search to empty string updates immediately without waiting 120ms
  const writesBeforeClear = innerHtmlWrites;
  searchInput.value = '';
  searchInput.oninput({ target: { value: '' } });
  assert.equal(innerHtmlWrites, writesBeforeClear + 1, 'clearing search must render immediately');
  assert.ok(container.innerHTML.includes('Tall Riera &amp; Rambla'));
  assert.ok(container.innerHTML.includes('Desviament Centre'));

  // Closing the modal cancels any pending debounced search timer
  const writesBeforeClose = innerHtmlWrites;
  searchInput.value = 'argentona';
  searchInput.oninput({ target: { value: 'argentona' } });
  app._closeModalBackdrop(backdrop);
  assert.equal(backdrop.classList.contains('active'), false);
  await h.advance(200);
  assert.equal(innerHtmlWrites, writesBeforeClose, 'closing modal must cancel pending search timer');

  // Reopening the modal cancels any pending debounced search timer from the previous session
  searchInput.value = '';
  const pReopen1 = app.openDisruptionsModal('');
  h.pendingFetches[1].resolveJson({
    disruptions: [
      { title: 'Sessió 1', affectedLines: 'L1', description: 'Fins nou avís', active: true }
    ]
  });
  await pReopen1;
  searchInput.oninput({ target: { value: 'no-match' } });
  const pReopen2 = app.openDisruptionsModal('');
  const writesAtLoading = innerHtmlWrites;
  await h.advance(200);
  assert.equal(innerHtmlWrites, writesAtLoading, 'reopening modal must cancel stale debounce timer');
  assert.ok(container.innerHTML.includes('app.disruptionsLoading'));
  h.pendingFetches[2].resolveJson({
    disruptions: [
      { title: 'Sessió 2', affectedLines: 'L2', description: 'Fins nou avís', active: true }
    ]
  });
  await pReopen2;
  assert.ok(container.innerHTML.includes('Sessió 2'));

  // Direct external caller passing raw unprepared items still filters inactive items and decodes HTML
  const activeBeforeRaw = activeChecks;
  app.renderDisruptionsList([
    { title: 'Directe <b>L5</b> &amp; Nord', description: 'Fins nou avís', active: true },
    { title: 'Caducat 01/09/2026', description: 'Antic', active: true }
  ], 'l5');
  assert.equal(activeChecks, activeBeforeRaw + 2, 'raw external items are still validated with isDisruptionActive');
  assert.ok(container.innerHTML.includes('Directe L5 &amp; Nord'));
  assert.ok(!container.innerHTML.includes('Caducat'));
  assert.equal(textareaCreates, 1, 'textarea count remains 1 across all operations');
}

function testDisruptionsSearchBenchmark100Items() {
  const h = createAppHarness({ startNow: new Date(2026, 8, 5, 14, 0, 0).getTime() });
  h.ensureEl('disruptions-list-container');

  let textareaCreates = 0;
  const origCreateElement = h.documentObj.createElement.bind(h.documentObj);
  h.documentObj.createElement = (tag) => {
    if (String(tag).toLowerCase() === 'textarea') textareaCreates++;
    return origCreateElement(tag);
  };

  const app = h.createApp({ activeLineId: null, activeLineData: null });
  const rawDisruptions = Array.from({ length: 100 }, (_, i) => ({
    title: `Tall <b>Carrer ${i}</b> &amp; Rambla del 01/09/2026 al 31/12/2099`,
    affectedLines: `L${(i % 8) + 1}, L${((i + 1) % 8) + 1}`,
    affectedCities: i % 2 === 0 ? 'Mataró &amp; Argentona' : 'Barcelona',
    affectedStops: `Parada &middot; ${i}`,
    description: `Desviament fins a les 22.30 hores per obres a <i>zona ${i}</i>&nbsp;fins nou avís`,
    active: true
  }));

  const queries = ['m', 'ma', 'mat', 'mata', 'matar', 'mataró', 'l1', 'carrer 1', 'barcelona', ''];
  const iterations = 20;

  // Measure unprepared raw rendering (re-filtering & re-decoding every call)
  const rawStart = performance.now();
  for (let r = 0; r < iterations; r++) {
    for (const q of queries) {
      app.renderDisruptionsList(rawDisruptions.map(d => ({ ...d })), q);
    }
  }
  const rawMs = performance.now() - rawStart;

  // Measure prepared rendering (as used by openDisruptionsModal)
  const prepared = app._prepareDisruptions(rawDisruptions);
  let activeChecksDuringPrepared = 0;
  const origIsActive = app.isDisruptionActive.bind(app);
  app.isDisruptionActive = (d) => {
    activeChecksDuringPrepared++;
    return origIsActive(d);
  };

  const prepStart = performance.now();
  for (let r = 0; r < iterations; r++) {
    for (const q of queries) {
      app.renderDisruptionsList(prepared, q);
    }
  }
  const preparedMs = performance.now() - prepStart;

  assert.equal(textareaCreates, 1, '100-item benchmark must reuse a single textarea');
  assert.equal(activeChecksDuringPrepared, 0, 'prepared search must not rerun isDisruptionActive');
  assert.ok(
    preparedMs < rawMs,
    `expected prepared search (${preparedMs.toFixed(2)}ms) to be faster than raw (${rawMs.toFixed(2)}ms)`
  );
}

// ============================================================================
// 2. Rail alerts banner, delay stats, decodeHtml, safeUrl
// ============================================================================

async function testRenderLineDelayStats() {
  const h = createAppHarness();
  const pill = h.ensureEl('line-stat-pill');
  const delayVal = h.ensureEl('line-stat-delay-val');
  const avgVal = h.ensureEl('line-stat-avg-val');
  h.ensureEl('line-selector-stats');

  const app = h.createApp({ activeLineId: '1' });

  // Below 20 visits threshold -> "--" and "-- min", no moderate/severe class
  await app.renderLineDelayStats({
    id: '1',
    delayStats: { totalVisits: 19, latePct: 40, avgDelayMins: 6 }
  });
  assert.equal(delayVal.textContent, '--');
  assert.equal(avgVal.textContent, '-- min');
  assert.equal(pill.classList.contains('moderate'), false);
  assert.equal(pill.classList.contains('severe'), false);
  assert.equal(pill.title, 'banner.lowData(n=19)');

  // >= 20 visits: moderate (>10, <=25)
  await app.renderLineDelayStats({
    id: '1',
    delayStats: { totalVisits: 20, latePct: 18, avgDelayMins: 3 }
  });
  assert.equal(delayVal.textContent, '18%');
  assert.equal(avgVal.textContent, '3 min');
  assert.equal(pill.classList.contains('moderate'), true);
  assert.equal(pill.classList.contains('severe'), false);
  assert.equal(pill.title, '');

  // >= 20 visits: severe (>25)
  await app.renderLineDelayStats({
    id: '1',
    delayStats: { totalVisits: 50, latePct: 32, avgDelayMins: 7 }
  });
  assert.equal(delayVal.textContent, '32%');
  assert.equal(pill.classList.contains('severe'), true);
  assert.equal(pill.classList.contains('moderate'), false);

  // Async fetch + stale line discard when activeLineId changes before resolution
  app.activeLineId = '2';
  const pStale = app.renderLineDelayStats({ id: '2' });
  assert.equal(h.pendingFetches.length, 1);
  assert.equal(h.pendingFetches[0].url, '/api/line/2/stats');
  app.activeLineId = 'fgc:L6'; // user switched lines mid-flight
  h.pendingFetches[0].resolveJson({ success: true, stats: { totalVisits: 100, latePct: 5, avgDelayMins: 1 } });
  await pStale;
  assert.equal(delayVal.textContent, '32%', 'Stale line stats response must be discarded');

  // Rail line uses lineRef and caches for 5 minutes
  const pRail = app.renderLineDelayStats({ id: 'L6', lineRef: 'fgc:L6' });
  assert.equal(h.pendingFetches.length, 2);
  assert.equal(h.pendingFetches[1].url, '/api/line/fgc%3AL6/stats');
  h.pendingFetches[1].resolveJson({ success: true, stats: { totalVisits: 40, latePct: 8, avgDelayMins: 1 } });
  await pRail;
  assert.equal(delayVal.textContent, '8%');
  assert.equal(pill.classList.contains('moderate'), false);
  assert.equal(pill.classList.contains('severe'), false);

  // Second call within 5 min uses cache (no third fetch)
  await app.renderLineDelayStats({ id: 'L6', lineRef: 'fgc:L6' });
  assert.equal(h.pendingFetches.length, 2);
}

function testDecodeHtmlAndSafeUrl() {
  const h = createAppHarness();
  const app = h.createApp();

  assert.equal(app.decodeHtml(''), '');
  assert.equal(app.decodeHtml(null), '');
  assert.equal(
    app.decodeHtml('  <b>Tall</b>&nbsp;a&middot;Pl.&#39;s &amp; <i>Riera</i>  '),
    "Tall a·Pl.'s & Riera"
  );

  assert.equal(app.safeUrl('https://mataro.cat/avis'), 'https://mataro.cat/avis');
  assert.equal(app.safeUrl('http://example.org/x'), 'http://example.org/x');
  assert.equal(app.safeUrl('/plan?from=A'), '/plan?from=A');
  assert.equal(app.safeUrl('javascript:alert(1)'), '#');
  assert.equal(app.safeUrl('data:text/html,hi'), '#');
  assert.equal(app.safeUrl('//evil.example/a'), '#');
}

function testRenderDisruptionsBannerAndRailAlertsBanner() {
  const h = createAppHarness({ startNow: new Date(2026, 8, 5, 14, 0, 0).getTime() });
  const banner = h.ensureEl('route-disruption-banner');
  const contentEl = h.makeEl('', { classes: ['disruption-banner-content'] });
  banner.setSubElement('.disruption-banner-content', contentEl);
  const titleEl = h.ensureEl('disruption-banner-title');
  const descEl = h.ensureEl('disruption-banner-desc');
  const chipCount = h.ensureEl('incidents-count-text');
  chipCount.textContent = 'Avisos';
  const btn = h.ensureEl('btn-view-disruption-details', { tagName: 'BUTTON' });

  const app = h.createApp({ activeLineId: '1' });

  // Bus line: filters active warning matching line 1 or global (empty linesAffected)
  app.renderDisruptionsBanner({
    id: '1',
    disruptions: [
      { title: 'Info only', severity: 'info', linesAffected: ['1'] },
      { title: 'Other line', severity: 'warning', linesAffected: ['2'] },
      { title: 'Expired 01/09/2026', severity: 'warning', linesAffected: ['1'] },
      { title: 'Tall <b>Riera</b>', description: 'Fins nou avís', severity: 'warning', linesAffected: ['1'] },
      { title: 'Global alert', description: 'Fins nou avís', severity: 'warning', linesAffected: [] }
    ]
  });
  assert.equal(banner.style.display, 'flex');
  assert.equal(chipCount.textContent, 'Avisos', 'header incidents button stays network-level without per-line count');
  assert.equal(titleEl.textContent, 'banner.alert(title=Tall Riera)');
  assert.equal(descEl.textContent, 'Fins nou avís');
  assert.equal(h.announcements.length, 1);
  assert.equal(h.announcements[0].politeness, 'assertive');

  // Re-rendering identical banner does not duplicate announcement
  app.renderDisruptionsBanner({
    id: '1',
    disruptions: [
      { title: 'Tall <b>Riera</b>', description: 'Fins nou avís', severity: 'warning', linesAffected: ['1'] },
      { title: 'Global alert', description: 'Fins nou avís', severity: 'warning', linesAffected: [] }
    ]
  });
  assert.equal(h.announcements.length, 1);

  // Empty bus disruptions hides banner
  app.renderDisruptionsBanner({ id: '1', disruptions: [] });
  assert.equal(banner.style.display, 'none');
  assert.equal(chipCount.textContent, 'Avisos');

  // Rail line routes renderDisruptionsBanner -> renderRailAlertsBanner
  app.activeLineId = 'rodalies:R1';
  h.i18nStub.lang = 'ca';
  app.renderDisruptionsBanner({
    id: 'R1',
    railAlerts: [
      {
        header: 'Circulació interrompuda',
        description: 'Servei alternatiu per carretera',
        lang: 'es',
        stops: [{ name: 'Mataró' }, { name: 'Arenys' }],
        url: 'https://rodalies.gencat.cat/avis'
      },
      {
        header: 'Avís local',
        description: 'Avís local', // redundant with header -> omitted as extra
        lang: 'ca',
        url: 'javascript:alert(1)' // non-HTTP link -> rejected
      }
    ]
  });

  assert.equal(banner.style.display, 'flex');
  assert.equal(chipCount.textContent, 'Avisos', 'rail alerts must not overwrite header incidents button with per-line count');
  assert.equal(titleEl.textContent, 'banner.alert(title=Circulació interrompuda) [ES]', 'Foreign alert language must get [ES] tag');
  assert.equal(
    descEl.textContent,
    'Servei alternatiu per carretera · railAlert.stations(names=Mataró, Arenys)'
  );

  const drawer = h.documentObj.getElementById('rail-alerts-drawer');
  const list = h.documentObj.getElementById('rail-alerts-list');
  assert.ok(drawer && list);
  assert.ok(list.innerHTML.includes('href="https://rodalies.gencat.cat/avis"'), 'Valid https link rendered');
  assert.ok(!list.innerHTML.includes('javascript:'), 'Non-HTTP link must be rejected');
  assert.ok(!list.innerHTML.includes('[CA]'), 'Matching language must not show language tag');

  // Drawer toggle via button onclick
  assert.equal(drawer.classList.contains('is-open'), false);
  assert.equal(drawer.getAttribute('aria-hidden'), 'true');
  assert.equal(btn.getAttribute('aria-expanded'), 'false');

  btn.onclick({ preventDefault() {} });
  assert.equal(drawer.classList.contains('is-open'), true);
  assert.equal(drawer.getAttribute('aria-hidden'), 'false');
  assert.equal(banner.classList.contains('is-expanded'), true);
  assert.equal(btn.getAttribute('aria-expanded'), 'true');

  // Empty rail alerts hides banner, removes is-expanded and drawer
  app.renderDisruptionsBanner({ id: 'R1', railAlerts: [] });
  assert.equal(banner.style.display, 'none');
  assert.equal(banner.classList.contains('is-expanded'), false);
  assert.equal(drawer.removed, true);
  assert.equal(h.documentObj.getElementById('rail-alerts-drawer'), null);
}

// ============================================================================
// 3. Live ETA and vehicle telemetry rendering
// ============================================================================

function testRenderEtaDisplay() {
  const now = new Date(2026, 8, 5, 14, 0, 0).getTime();
  const h = createAppHarness({ startNow: now });
  const app = h.createApp();
  const etaBig = h.makeEl('eta-big');
  const etaClock = h.makeEl('eta-clock');
  const etaPill = h.makeEl('eta-pill');
  const etaStatus = h.makeEl('eta-status');

  // 1. Empty state
  app.renderEtaDisplay(null, etaBig, etaClock, etaPill, etaStatus);
  assert.equal(etaBig.classList.contains('is-empty-state'), true);
  assert.equal(etaBig.textContent, 'stop.noBus');
  assert.equal(etaClock.textContent, 'stop.noService90');
  assert.equal(etaPill.className, 'eta-status-pill scheduled');
  assert.equal(etaStatus.textContent, 'stop.noRuns');

  // 2. Tomorrow morning resumption
  app.renderEtaDisplay(
    { departureTime: '06:15:00', isToday: false, isFirstOfDay: true, isRealTime: false, isEstimated: false },
    etaBig, etaClock, etaPill, etaStatus
  );
  assert.equal(etaBig.classList.contains('is-empty-state'), false);
  assert.equal(etaBig.textContent, '🌅 06:15');
  assert.equal(etaClock.textContent, 'stop.firstTomorrow(time=06:15)');
  assert.equal(etaPill.className, 'eta-status-pill scheduled');
  assert.equal(etaStatus.textContent, 'stop.resumesMorning');

  // 3. First service today (>180 min away)
  app.renderEtaDisplay(
    { departureTime: '07:00', isToday: true, isFirstOfDay: true, minutesAway: 240, isRealTime: false, isEstimated: false },
    etaBig, etaClock, etaPill, etaStatus
  );
  assert.equal(etaBig.textContent, '🌅 07:00');
  assert.equal(etaStatus.textContent, 'stop.firstService');

  // 4. Imminent & delayed pill (strips "retard")
  const expIso = new Date(2026, 8, 5, 14, 5, 0).toISOString();
  const aimedIso = new Date(2026, 8, 5, 14, 0, 0).toISOString();
  app.renderEtaDisplay(
    {
      minutesAway: 0,
      expectedIso: expIso,
      aimedIso,
      isRealTime: true,
      delayStatus: 'delayed',
      delayBadgeText: '+5 min retard',
      freshness: { source: 'live', fetchedAt: now - 5000 }
    },
    etaBig, etaClock, etaPill, etaStatus
  );
  assert.equal(etaBig.textContent, 'stop.imminent');
  assert.ok(etaClock.innerHTML.includes('eta-sched-tag'), 'Different expected vs aimed time renders official tag');
  assert.equal(etaPill.classList.contains('delayed'), true);
  assert.equal(etaStatus.textContent, 'stop.delayedTag(delay=+5 min)');

  // 5. Fresh live vs stale live fallback
  app.renderEtaDisplay(
    {
      minutesAway: 4,
      departureTime: '14:04',
      isRealTime: true,
      freshness: { source: 'live', fetchedAt: now - 10000 }
    },
    etaBig, etaClock, etaPill, etaStatus
  );
  assert.equal(etaBig.textContent, '4 min');
  assert.equal(etaPill.classList.contains('live'), true);
  assert.equal(etaStatus.textContent, 'stop.liveActive');

  app.renderEtaDisplay(
    {
      minutesAway: 4,
      departureTime: '14:04',
      isRealTime: true,
      freshness: { source: 'live', fetchedAt: now - 120000 } // > 60s -> stale
    },
    etaBig, etaClock, etaPill, etaStatus
  );
  assert.equal(etaPill.classList.contains('estimated'), true, 'Stale live prediction downgrades pill to estimated');
  assert.equal(etaPill.classList.contains('live'), false);
  assert.ok(etaStatus.textContent.includes('util.fresh.lastKnown'));

  // 6. Regulating pill with arrivalTime < departureTime
  app.renderEtaDisplay(
    {
      minutesAway: 1,
      isRegulating: true,
      arrivalTime: '14:00:00',
      departureTime: '14:05:00'
    },
    etaBig, etaClock, etaPill, etaStatus
  );
  assert.equal(etaBig.textContent, '1 min');
  assert.equal(etaPill.classList.contains('regulating'), true);
  assert.ok(etaClock.innerHTML.includes('14:05') && etaClock.innerHTML.includes('14:00'));

  // 7. Early pill and theoretical fallback
  app.renderEtaDisplay(
    { minutesAway: 3, departureTime: '14:03', delayStatus: 'early', delayBadgeText: '-2 min avançat' },
    etaBig, etaClock, etaPill, etaStatus
  );
  assert.equal(etaPill.classList.contains('early'), true);
  assert.equal(etaStatus.textContent, 'stop.earlyTag(delay=-2 min)');

  app.renderEtaDisplay(
    { minutesAway: 8, departureTime: '14:08' },
    etaBig, etaClock, etaPill, etaStatus
  );
  assert.equal(etaPill.classList.contains('scheduled'), true);
  assert.equal(etaStatus.textContent, 'stop.theoretical');
}

function testRenderTelemetryFields() {
  const h = createAppHarness();
  const app = h.createApp();

  const coordsEl = h.ensureEl('telemetry-coords');
  const bearingEl = h.ensureEl('telemetry-bearing');
  const speedEl = h.ensureEl('telemetry-speed');
  const segmentEl = h.ensureEl('telemetry-segment');
  const etaNextEl = h.ensureEl('telemetry-eta-next');
  const tripStartEl = h.ensureEl('telemetry-trip-start');
  const progressFill = h.ensureEl('telemetry-progress-bar');
  const progressText = h.ensureEl('telemetry-progress-text');
  const statusBadge = h.ensureEl('telemetry-status-badge');
  const radarDot = h.ensureEl('telemetry-radar-dot');
  const ghostNoticeEl = h.ensureEl('telemetry-ghost-notice');

  // 1. Empty / out-of-hours state
  app.renderTelemetryFields(null, { serviceStatus: { firstServiceTomorrow: '06:20' } }, { targetStop: { name: 'Plaça Nord' } });
  assert.equal(ghostNoticeEl.style.display, 'none');
  assert.equal(coordsEl.textContent, 'veh.noBuses');
  assert.equal(speedEl.textContent, 'veh.stopped');
  assert.equal(segmentEl.textContent, 'veh.outOfHours');
  assert.equal(etaNextEl.textContent, 'veh.passAt(name=Plaça Nord,time=06:20)');
  assert.equal(progressFill.style.width, '0%');
  assert.equal(statusBadge.className, 'telemetry-status-badge night');
  assert.equal(radarDot.className, 'telemetry-live-radar night');

  // 2. Live GPS bus with speed honesty (missing speed -> veh.noData, never fabricated) & progress clamped > 100
  app.renderTelemetryFields({
    vehicleId: '2675',
    lat: 10.12345,
    lon: 20.54321,
    bearing: 90,
    compass: { label: 'E' },
    speedKmh: null,
    fromStop: 'Stop A',
    toStop: 'Stop B',
    secondsToNextStop: 120,
    tripStartTime: '13:40',
    tripStartStop: 'Origin A',
    totalProgress: 145
  }, {});
  assert.equal(ghostNoticeEl.style.display, 'none');
  assert.equal(speedEl.textContent, 'veh.noData', 'Missing live speed must report noData, never fabricate km/h');
  assert.equal(bearingEl.textContent, 'E (90°)');
  assert.equal(etaNextEl.textContent, '~2 min (Stop B)');
  assert.equal(tripStartEl.textContent, 'veh.tripStartSched(time=13:40)');
  assert.equal(tripStartEl.title, 'veh.tripStartTitleFrom(stop=Origin A,time=13:40)');
  assert.equal(progressFill.style.width, '100%', 'Progress > 100 must clamp to 100%');
  assert.equal(progressText.textContent, '100%');
  assert.equal(statusBadge.textContent, 'veh.gpsLive');

  // 3. Live GPS bus with finite speed & negative progress clamped to 0%
  app.renderTelemetryFields({
    vehicleId: '2676',
    lat: 10.1,
    lon: 20.2,
    speedKmh: 27.6,
    totalProgress: -12,
    isTerminalLayover: true
  }, {});
  assert.equal(speedEl.textContent, '28 km/h');
  assert.equal(tripStartEl.textContent, 'veh.atTerminus');
  assert.equal(progressFill.style.width, '0%', 'Negative progress must clamp to 0%');
  assert.equal(progressText.textContent, '0%');

  // 4. Ghost vehicle (EST_ prefix) shows ghost notice, theoretical coords, speedEst even if speedKmh provided
  app.renderTelemetryFields({
    vehicleId: 'EST_1_0',
    lat: 10.5,
    lon: 20.5,
    speedKmh: 35,
    departureTime: '14:10',
    totalProgress: 42
  }, {});
  assert.equal(ghostNoticeEl.style.display, 'flex');
  assert.equal(speedEl.textContent, 'veh.speedEst', 'Ghost bus must never show a fabricated km/h speed');
  assert.equal(coordsEl.textContent, 'veh.theoPos(lat=10.50000°,lon=20.50000°)');
  assert.equal(statusBadge.className, 'telemetry-status-badge ghost');
  assert.equal(radarDot.className, 'telemetry-live-radar ghost');
}

// ============================================================================
// 4. Stop filters, shareLiveBus, line picker, fleet polling, active bus count
// ============================================================================

function testStopFilters() {
  const h = createAppHarness();
  const app = h.createApp();
  const clearBtn = h.ensureEl('btn-clear-stop-search');

  function makeSchematicBlock(name, meta, stopId) {
    const block = h.makeEl('', { classes: ['schematic-stop-block'] });
    block.setSubElement('.schematic-stop-name', h.makeEl('', { textContent: name }));
    block.setSubElement('.schematic-stop-meta', h.makeEl('', { textContent: meta }));
    block.setSubElement('.schematic-station-item', h.makeEl('', { attrs: { 'data-stop-id': stopId } }));
    return block;
  }

  const b1 = makeSchematicBlock('Plaça Nord', 'Zone A', '101');
  const b2 = makeSchematicBlock('Estació Sud', 'Zone B', '202');
  h.selectorLists.set('#stops-schematic-scroll .schematic-stop-block', [b1, b2]);

  app.filterSchematicStops('202');
  assert.equal(clearBtn.style.display, 'flex');
  assert.equal(b1.classList.contains('schematic-dimmed'), true);
  assert.equal(b2.classList.contains('schematic-match'), true);
  assert.equal(b2.scrolledIntoView.length, 1);

  app.filterSchematicStops('');
  assert.equal(clearBtn.style.display, 'none');
  assert.equal(b1.classList.contains('schematic-dimmed'), false);
  assert.equal(b2.classList.contains('schematic-match'), false);

  // filterListStops with direction sections
  const r1 = h.makeEl('', { textContent: 'Plaça Nord 101' });
  const r2 = h.makeEl('', { textContent: 'Estació Sud 202' });
  const sec1 = h.makeEl('', { classes: ['stops-dir-section'] });
  sec1.setSubElementList('.stop-row-item', [r1]);
  const sec2 = h.makeEl('', { classes: ['stops-dir-section'] });
  sec2.setSubElementList('.stop-row-item', [r2]);
  h.selectorLists.set('#stops-list-scroll .stops-dir-section', [sec1, sec2]);

  app.filterListStops('sud');
  assert.equal(r1.style.display, 'none');
  assert.equal(sec1.style.display, 'none');
  assert.equal(r2.style.display, 'flex');
  assert.equal(sec2.style.display, 'flex');

  app.filterListStops('');
  assert.equal(sec1.style.display, 'flex');
  assert.equal(r1.style.display, 'flex');

  // filterListStops flat fallback (no sections)
  h.selectorLists.set('#stops-list-scroll .stops-dir-section', []);
  h.selectorLists.set('#stops-list-scroll .stop-row-item', [r1, r2]);
  app.filterListStops('nord');
  assert.equal(r1.style.display, 'flex');
  assert.equal(r2.style.display, 'none');
}

async function testShareLiveBusFallback() {
  const h = createAppHarness();
  const app = h.createApp({ activeLineId: '1', activeLineData: { id: '1', code: 'L1' } });
  const copied = [];
  const toasts = [];
  app.copyToClipboard = (text, msg) => copied.push({ text, msg });
  app.showToast = (msg) => toasts.push(msg);

  // Empty vehicleId is a no-op
  app.shareLiveBus('');
  assert.equal(copied.length, 0);

  // Desktop UA copies URL directly
  app.shareLiveBus('2675');
  assert.equal(copied.length, 1);
  assert.equal(copied[0].text, 'https://arribo.example/#l1?bus=2675');
  assert.equal(copied[0].msg, 'app.shareCopied');

  // Mobile UA with navigator.share resolving -> showToast
  h.navigatorObj.userAgent = 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0)';
  h.navigatorObj.share = async () => {};
  app.shareLiveBus('2675');
  await h.flushMicrotasks();
  assert.deepEqual(toasts, ['app.shareDone']);

  // Mobile UA with navigator.share failing (non-AbortError) -> falls back to copyToClipboard
  h.navigatorObj.share = async () => { throw new Error('Share sheet failed'); };
  app.shareLiveBus('2680');
  await h.flushMicrotasks();
  assert.equal(copied.length, 2);
  assert.equal(copied[1].text, 'https://arribo.example/#l1?bus=2680');
  assert.equal(copied[1].msg, 'app.shareCopiedBus(id=2680)');

  // Mobile UA with navigator.share AbortError -> suppressed (no fallback copy)
  h.navigatorObj.share = async () => {
    const err = new Error('cancelled');
    err.name = 'AbortError';
    throw err;
  };
  app.shareLiveBus('2681');
  await h.flushMicrotasks();
  assert.equal(copied.length, 2, 'AbortError on navigator.share must not fall back to clipboard');

  // Landing network map (activeLineId is null): lineHint resolves #l<id> instead of #lnull
  const landingApp = h.createApp({ activeLineId: null, activeLineData: null });
  h.navigatorObj.userAgent = 'Mozilla/5.0 (X11; Linux x86_64)';
  const landingCopied = [];
  landingApp.copyToClipboard = (text, msg) => landingCopied.push({ text, msg });
  landingApp.shareLiveBus('2662', 'L1');
  assert.equal(landingCopied.length, 1);
  assert.equal(landingCopied[0].text, 'https://arribo.example/#l1?bus=2662');

  // Defensive fallback when neither activeLineId nor lineHint is available: never emit #lnull
  landingApp.shareLiveBus('2662');
  assert.equal(landingCopied.length, 2);
  assert.equal(landingCopied[1].text, 'https://arribo.example/');
  assert.ok(!landingCopied[1].text.includes('lnull'));
}

function testLinePicker() {
  const h = createAppHarness();
  const backdrop = h.ensureEl('line-picker-modal-backdrop');
  const input = h.ensureEl('line-picker-search-input', { tagName: 'INPUT' });
  const container = h.ensureEl('line-picker-container');
  const badge = h.ensureEl('line-picker-badge');
  const title = h.ensureEl('line-picker-title');
  const subtitle = h.ensureEl('line-picker-subtitle');

  const app = h.createApp({ activeLineId: '1' });

  // openLinePicker resets search, renders multi-operator header, and opens modal
  input.value = 'stale';
  app.openLinePicker();
  assert.equal(backdrop.classList.contains('active'), true);
  assert.equal(input.value, '');
  assert.equal(badge.textContent, 'picker.allNetworks');
  assert.equal(title.textContent, 'picker.headerTitle');
  assert.ok(subtitle.textContent.includes('n=3'), 'Subtitle counts all 3 picker lines');
  assert.ok(container.innerHTML.includes('aria-current="true"'), 'Active line L1 marked aria-current');
  assert.ok(container.innerHTML.includes('data-line-id="fgc:L6"'));

  // Operator filter (op:fgc)
  app.linePickerFilter = 'op:fgc';
  app.renderLinePicker();
  assert.ok(container.innerHTML.includes('fgc:L6'));
  assert.ok(!container.innerHTML.includes('Circular Mataró'));

  // Accent-folded search: 'sarria' matches 'Sarrià — Pl. Catalunya', 'mataro' matches 'Mataró'
  app.linePickerFilter = 'all';
  app.linePickerSearch = 'sarria';
  app.renderLinePicker();
  assert.ok(container.innerHTML.includes('fgc:L6'));
  assert.ok(!container.innerHTML.includes('Circular Mataró'));

  app.linePickerSearch = 'l 1'; // compact code match
  app.renderLinePicker();
  assert.ok(container.innerHTML.includes('Circular Mataró'));
  assert.ok(!container.innerHTML.includes('Cerdanyola'));

  // Empty search result
  app.linePickerSearch = 'zzzz-none';
  app.renderLinePicker();
  assert.ok(container.innerHTML.includes('picker.noLines'));

  app.closeLinePicker();
  assert.equal(backdrop.classList.contains('active'), false);
}

async function testFleetPollingAndActiveBusesCount() {
  const h = createAppHarness();
  const refreshCalls = [];
  const app = h.createApp({
    activeLineId: null,
    pollInterval: 10,
    isTabVisible: true,
    refreshAllData(force, opts) {
      refreshCalls.push({ force, opts });
    }
  });

  // No-op when activeLineId is null
  app.startFleetPolling();
  assert.equal(app.fleetPollTimer, null);

  // Starts polling when activeLineId is set; second call is idempotent
  app.activeLineId = '1';
  app.startFleetPolling();
  const timerId = app.fleetPollTimer;
  assert.ok(timerId);
  app.startFleetPolling();
  assert.equal(app.fleetPollTimer, timerId);

  // Fires every 10s when visible
  await h.advance(10000);
  assert.equal(refreshCalls.length, 1);
  assert.equal(refreshCalls[0].force, false);
  assert.equal(refreshCalls[0].opts?.background, true);

  // Pauses when tab is hidden
  app.isTabVisible = false;
  await h.advance(30000);
  assert.equal(refreshCalls.length, 1, 'Hidden tab must pause fleet polling');

  // Resumes when tab becomes visible again
  app.isTabVisible = true;
  await h.advance(10000);
  assert.equal(refreshCalls.length, 2);

  // stopFleetPolling clears interval
  app.stopFleetPolling();
  assert.equal(app.fleetPollTimer, null);
  await h.advance(20000);
  assert.equal(refreshCalls.length, 2);

  // updateActiveBusesCount branches
  const headerEl = h.ensureEl('header-active-buses-text');
  const mapEl = h.ensureEl('map-bus-counter-tag');

  // Mixed live + estimated/ghost
  app.updateActiveBusesCount(3, {
    activeBuses: [
      { vehicleId: '2675' },
      { vehicleId: 'EST_1_0' },
      { vehicleId: '2676', isEstimated: true }
    ]
  });
  assert.equal(headerEl.innerHTML, 'map.hdrMixed(est=<strong>2</strong>,live=<strong>1</strong>,total=3)');
  assert.equal(mapEl.innerHTML, 'map.mixedMany(est=2,live=1,total=3)');

  // Live only (1 vs many)
  app.updateActiveBusesCount(1, { activeBuses: [{ vehicleId: '2675' }] });
  assert.equal(headerEl.innerHTML, 'map.hdrLive(n=<strong>1</strong>)');
  assert.equal(mapEl.innerHTML, 'map.liveOne(n=1)');

  // Estimated only: Moventis prediction-based vs timetable
  app.updateActiveBusesCount(2, {
    agencyId: 'moventis',
    activeBuses: [
      { vehicleId: 'EST_1', isEstimated: true, positionSource: 'stop_predictions' },
      { vehicleId: 'EST_2', isEstimated: true, positionSource: 'stop_predictions' }
    ]
  });
  assert.equal(mapEl.innerHTML, 'map.estPredMany(n=2)');

  // Zero buses on operator with positions: 'none' (AMB)
  app.updateActiveBusesCount(0, { agencyId: 'amb', activeBuses: [] });
  assert.equal(headerEl.textContent, 'map.noPositions(op=AMB)');
  assert.equal(mapEl.textContent, 'map.noPositions(op=AMB)');

  // Zero buses on normal operator
  app.updateActiveBusesCount(0, { agencyId: 'mataro', activeBuses: [] });
  assert.equal(headerEl.innerHTML, 'map.hdrNone(n=<strong>0</strong>)');
  assert.equal(mapEl.innerHTML, 'map.none');
}

// ============================================================================
// 5. Proximity alarm and audio lifecycle (synthetic coordinates only)
// ============================================================================

function testProximityAlarmAndAudioLifecycle() {
  const h = createAppHarness();
  const app = h.createApp();

  // 1. calculateDistMeters with synthetic coordinates
  assert.equal(app.calculateDistMeters(0, 0, 0, 0), 0);
  const d1 = app.calculateDistMeters(0, 0, 0, 0.001);
  assert.ok(Math.abs(d1 - 111.195) < 1, `Expected ~111.2m, got ${d1}`);
  const d2 = app.calculateDistMeters(10, 20, 10.01, 20);
  const d2Rev = app.calculateDistMeters(10.01, 20, 10, 20);
  assert.ok(Math.abs(d2 - 1111.95) < 5, `Expected ~1112m, got ${d2}`);
  assert.ok(Math.abs(d2 - d2Rev) < 1e-6, 'Distance must be symmetric');

  // 2. toggleProximityAlarm setup, replacement, <350m trigger, dismiss, clear
  const alarmBtn = h.ensureEl('modal-proximity-alarm-btn', { tagName: 'BUTTON' });
  const alarmBtnText = h.ensureEl('modal-alarm-btn-text');
  const alertBackdrop = h.ensureEl('alarm-alert-backdrop');
  const alertStopName = h.ensureEl('alarm-alert-stop-name');
  h.ensureEl('btn-alarm-dismiss', { tagName: 'BUTTON' });

  // Missing stop/id is a no-op
  app.toggleProximityAlarm(null);
  app.toggleProximityAlarm({});
  assert.equal(h.geoWatches.length, 0);

  // Start alarm for Stop A at synthetic (10.0, 20.0)
  h.FakeNotification.permission = 'default';
  app.toggleProximityAlarm({ id: 'S1', name: 'Stop Alpha', lat: 10.0, lon: 20.0 });
  assert.equal(h.permissionRequests.length, 1);
  assert.equal(app.activeProximityAlarm.stopId, 'S1');
  assert.equal(alarmBtn.classList.contains('active'), true);
  assert.equal(alarmBtnText.textContent, 'modal.alarmOn');
  assert.equal(h.geoWatches.length, 1);
  const firstWatch = h.geoWatches[0];

  // Switching to Stop B replaces prior watch cleanly
  app.toggleProximityAlarm({ id: 'S2', name: 'Stop Beta', lat: 10.0, lon: 20.0 });
  assert.deepEqual(h.clearedWatches, [firstWatch.id], 'Prior geolocation watch must be cleared on replacement');
  assert.equal(app.activeProximityAlarm.stopId, 'S2');
  assert.equal(h.geoWatches.length, 2);
  const secondWatch = h.geoWatches[1];

  // Far position (~556 m away >= 350 m) does NOT trigger alert
  secondWatch.success({ coords: { latitude: 10.005, longitude: 20.0 } });
  assert.equal(alertBackdrop.classList.contains('active'), false);
  assert.equal(h.vibrations.length, 0);
  assert.equal(app.activeProximityAlarm.stopId, 'S2');

  // Near position (~111 m away < 350 m) triggers alert, vibrates, plays chime, notifies, clears alarm
  h.FakeNotification.permission = 'granted';
  secondWatch.success({ coords: { latitude: 10.001, longitude: 20.0 } });
  assert.equal(alertBackdrop.classList.contains('active'), true);
  assert.equal(alertStopName.textContent, 'Stop Beta');
  assert.equal(h.vibrations.length, 1);
  assert.equal(h.audioContexts.length, 1);
  assert.equal(h.notifications.length, 1);
  assert.equal(h.notifications[0].title, 'alarm.notifTitle');
  assert.equal(h.notifications[0].options.body, 'alarm.notifBody(stop=Stop Beta)');
  assert.deepEqual(h.clearedWatches, [firstWatch.id, secondWatch.id]);
  assert.equal(app.activeProximityAlarm, null);
  assert.equal(app.alarmWatchId, null);

  // dismissProximityAlert closes modal
  app.dismissProximityAlert();
  assert.equal(alertBackdrop.classList.contains('active'), false);

  // Toggling the same stop twice clears the alarm and resets button UI
  app.toggleProximityAlarm({ id: 'S3', name: 'Stop Gamma', lat: 10.0, lon: 20.0 });
  const thirdWatchId = app.alarmWatchId;
  assert.equal(alarmBtn.classList.contains('active'), true);
  app.toggleProximityAlarm({ id: 'S3', name: 'Stop Gamma', lat: 10.0, lon: 20.0 });
  assert.equal(alarmBtn.classList.contains('active'), false);
  assert.equal(alarmBtnText.textContent, 'modal.alarmOff');
  assert.equal(app.activeProximityAlarm, null);
  assert.equal(app.alarmWatchId, null);
  assert.equal(h.clearedWatches[h.clearedWatches.length - 1], thirdWatchId);

  // 3. toggleSound & playChime lifecycle
  const iconOn = h.ensureEl('sound-icon-on');
  const iconOff = h.ensureEl('sound-icon-off');
  const oscCountBefore = h.audioContexts[0].oscillators.length;

  app.toggleSound(); // false -> true: saves, updates icons, plays chime reusing AudioContext
  assert.equal(app.soundEnabled, true);
  assert.equal(h.storageMap.get('c10_sound'), 'true');
  assert.equal(iconOn.style.display, 'block');
  assert.equal(iconOff.style.display, 'none');
  assert.equal(h.audioContexts.length, 1, 'playChime must reuse existing AudioContext');
  assert.equal(h.audioContexts[0].oscillators.length, oscCountBefore + 1);
  const lastOsc = h.audioContexts[0].oscillators[h.audioContexts[0].oscillators.length - 1];
  assert.equal(lastOsc.type, 'sine');
  assert.deepEqual(lastOsc.freqCalls, [['set', 587.33, 1.5], ['ramp', 880, 1.8]]);
  assert.equal(lastOsc.started, true);
  assert.equal(lastOsc.stoppedAt, 1.9);

  app.toggleSound(); // true -> false: does NOT play chime
  assert.equal(app.soundEnabled, false);
  assert.equal(h.storageMap.get('c10_sound'), 'false');
  assert.equal(iconOn.style.display, 'none');
  assert.equal(iconOff.style.display, 'block');
  assert.equal(h.audioContexts[0].oscillators.length, oscCountBefore + 1);

  // playChime catches AudioContext construction errors gracefully
  const appAudioErr = h.createApp({ audioContext: null });
  h.setAudioThrow(true);
  appAudioErr.playChime();
  assert.equal(h.consoleWarns.length, 1);
}

async function testUnifiedAlarmBannerPresetsAndErrors() {
  const h = createAppHarness();
  const app = h.createApp();

  const banner = h.ensureEl('active-alarm-banner', { hidden: true });
  const alarmBtn = h.ensureEl('modal-proximity-alarm-btn', { tagName: 'BUTTON' });
  const alarmBtnText = h.ensureEl('modal-alarm-btn-text');
  const alertBackdrop = h.ensureEl('alarm-alert-backdrop');
  h.ensureEl('alarm-alert-stop-name');
  h.ensureEl('btn-alarm-dismiss', { tagName: 'BUTTON' });

  app.setupProximityAlarmEvents();

  // 1. Missing navigator.geolocation keeps alarm inactive and surfaces localized error
  const origGeo = h.navigatorObj.geolocation;
  h.navigatorObj.geolocation = undefined;
  app.toggleProximityAlarm({ id: 'S1', name: 'Pl. Tereses', lat: 10.0, lon: 20.0 });
  assert.equal(app.activeProximityAlarm, null);
  assert.equal(alarmBtn.classList.contains('active'), false);
  assert.equal(banner.hidden, false);
  assert.equal(banner.getAttribute('role'), 'alert');
  assert.ok(banner.innerHTML.includes('alarm.errUnsupported'));
  h.navigatorObj.geolocation = origGeo;

  // 2. Permission API returning 'denied' keeps alarm inactive and shows guidance + retry
  h.navigatorObj.permissions = {
    query: async () => ({ state: 'denied' })
  };
  app.toggleProximityAlarm({ id: 'S1', name: 'Pl. Tereses', lat: 10.0, lon: 20.0 });
  await h.flushMicrotasks();
  assert.equal(app.activeProximityAlarm, null);
  assert.equal(h.geoWatches.length, 0);
  assert.equal(banner.hidden, false);
  assert.ok(banner.innerHTML.includes('alarm.errDenied'));
  assert.ok(banner.innerHTML.includes('data-alarm-action="retry-proximity"'));

  // 3. Permission granted -> arms alarm, shows persistent banner with stop name, threshold, live distance
  h.navigatorObj.permissions = {
    query: async () => ({ state: 'granted' })
  };
  h.FakeNotification.permission = 'denied';
  app.toggleProximityAlarm({ id: 'S1', name: 'Pl. Tereses', lat: 10.0, lon: 20.0 });
  await h.flushMicrotasks();
  assert.equal(app.activeProximityAlarm.stopId, 'S1');
  assert.equal(banner.hidden, false);
  assert.equal(banner.getAttribute('role'), 'status');
  assert.ok(banner.innerHTML.includes('Pl. Tereses'));
  assert.ok(banner.innerHTML.includes('350 m'));
  assert.ok(banner.innerHTML.includes('alarm.warnNoNotif'), 'Must warn when Notification permission is denied');

  // Closing stop modal keeps persistent banner visible
  app.closeStopModal();
  assert.equal(banner.hidden, false);
  assert.ok(banner.innerHTML.includes('Pl. Tereses'));

  // Geolocation update updates live distance in banner
  const watch1 = h.geoWatches[h.geoWatches.length - 1];
  watch1.success({ coords: { latitude: 10.005, longitude: 20.0 } }); // ~556 m
  assert.ok(banner.innerHTML.includes('556 m'));
  assert.equal(alertBackdrop.classList.contains('active'), false);

  // Changing proximity radius preset to 1000 m persists in localStorage and triggers immediately since 556 m < 1000 m
  app.setProximityRadiusMeters(1000);
  assert.equal(h.storageMap.get('arribo_alarm_radius_m'), '1000');
  assert.equal(alertBackdrop.classList.contains('active'), true);
  assert.equal(app.activeProximityAlarm, null);
  app.dismissProximityAlert();

  // Re-arming reads persisted 1000 m radius
  const appReloaded = h.createApp();
  assert.equal(appReloaded.getProximityRadiusMeters(), 1000);

  // 4. watchPosition error codes (1, 2, 3) clear alarm and show actionable error banner
  delete h.navigatorObj.permissions;
  for (const [code, expectedKey] of [[1, 'alarm.errDenied'], [2, 'alarm.errUnavailable'], [3, 'alarm.errTimeout']]) {
    app.toggleProximityAlarm({ id: 'S2', name: 'Rodalies', lat: 10.0, lon: 20.0 });
    assert.equal(app.activeProximityAlarm.stopId, 'S2');
    const w = h.geoWatches[h.geoWatches.length - 1];
    w.error({ code });
    assert.equal(app.activeProximityAlarm, null);
    assert.equal(app.alarmWatchId, null);
    assert.equal(alarmBtn.classList.contains('active'), false);
    assert.ok(banner.innerHTML.includes(expectedKey), `Expected ${expectedKey} for code ${code}`);
  }

  // Clicking Retry in banner re-arms the failed stop
  banner.dispatchEvent({
    type: 'click',
    target: {
      closest(sel) {
        if (sel === '[data-alarm-action]') {
          return { getAttribute: () => 'retry-proximity' };
        }
        return null;
      }
    }
  });
  assert.equal(app.activeProximityAlarm.stopId, 'S2');

  // Clicking Cancel in banner clears alarm and syncs modal button
  banner.dispatchEvent({
    type: 'click',
    target: {
      closest(sel) {
        if (sel === '[data-alarm-action]') {
          return { getAttribute: () => 'cancel-proximity' };
        }
        return null;
      }
    }
  });
  assert.equal(app.activeProximityAlarm, null);
  assert.equal(banner.hidden, true);
  assert.equal(alarmBtn.classList.contains('active'), false);
  assert.equal(alarmBtnText.textContent, 'modal.alarmOff');
}

async function testArrivalAlertsCompositeDedupAudioResumeAndBackground() {
  const h = createAppHarness();
  const app = h.createApp({
    allStops: [{ id: 'ST1', name: 'Parc Central', lat: 10.0, lon: 20.0 }],
    targetStopsByLine: { '1_0': 'ST1' }
  });

  const banner = h.ensureEl('active-alarm-banner', { hidden: true });
  h.ensureEl('sound-icon-on');
  h.ensureEl('sound-icon-off');
  app.setupProximityAlarmEvents();

  // 1. Suspended AudioContext calls resume() before creating/starting oscillator
  let resumeCalls = 0;
  const suspendedCtx = {
    state: 'suspended',
    currentTime: 2.0,
    destination: { kind: 'dest' },
    oscillators: [],
    resume() {
      resumeCalls++;
      this.state = 'running';
      return Promise.resolve();
    },
    createOscillator() {
      const osc = {
        type: null,
        started: false,
        stoppedAt: null,
        frequency: { setValueAtTime() {}, exponentialRampToValueAtTime() {} },
        connect() {},
        start() { this.started = true; },
        stop(at) { this.stoppedAt = at; }
      };
      this.oscillators.push(osc);
      return osc;
    },
    createGain() {
      return {
        gain: { setValueAtTime() {}, exponentialRampToValueAtTime() {} },
        connect() {}
      };
    }
  };
  app.audioContext = suspendedCtx;
  app.playChime();
  assert.equal(resumeCalls, 1, 'Suspended AudioContext must call resume() before playback');
  await h.flushMicrotasks();
  assert.equal(suspendedCtx.oscillators.length, 1);
  assert.equal(suspendedCtx.oscillators[0].started, true);

  // 2. Arrival lead-time preset persistence & composite deduplication (stopId::vehicleId)
  app.setArrivalLeadTimeMinutes(5);
  assert.equal(h.storageMap.get('arribo_alarm_lead_min'), '5');
  app.toggleSound(); // enable arrival alerts
  assert.equal(app.soundEnabled, true);
  assert.equal(banner.hidden, false);
  assert.ok(banner.innerHTML.includes('5 min'));

  const oscBefore = suspendedCtx.oscillators.length;
  // Bus 2670 is 240s away (<= 5 min preset) -> triggers chime
  app.checkArrivalAlerts({
    activeBuses: [{ vehicleId: '2670', toStopId: 'ST1', secondsToNextStop: 240 }]
  }, 'ST1');
  assert.equal(suspendedCtx.oscillators.length, oscBefore + 1);

  // Same Bus 2670 still approaching -> does NOT double-chime
  app.checkArrivalAlerts({
    activeBuses: [{ vehicleId: '2670', toStopId: 'ST1', secondsToNextStop: 200 }]
  }, 'ST1');
  assert.equal(suspendedCtx.oscillators.length, oscBefore + 1);

  // Consecutive Bus 2671 approaching the SAME target stop -> triggers a fresh chime!
  app.checkArrivalAlerts({
    activeBuses: [
      { vehicleId: '2670', toStopId: 'ST1', secondsToNextStop: 120 },
      { vehicleId: '2671', toStopId: 'ST1', secondsToNextStop: 290 }
    ]
  }, 'ST1');
  assert.equal(suspendedCtx.oscillators.length, oscBefore + 2, 'Second bus approaching same stop must trigger fresh chime');

  // After Bus 2670 departs, its composite key is expired so a later trip can trigger again
  app.checkArrivalAlerts({
    activeBuses: [{ vehicleId: '2671', toStopId: 'ST1', secondsToNextStop: 200 }]
  }, 'ST1');
  assert.equal(app._alertedArrivalKeys.has('ST1::2670'), false, 'Departed bus key must be cleared');

  // 3. Page visibility: hidden tab with active alarm retains SSE stream, cancels RAF, polls at reduced cadence, and fires Notification
  let closeStreamCalls = 0;
  let refreshCalls = 0;
  let cancelRafCalls = 0;
  h.sandbox.cancelAnimationFrame = () => { cancelRafCalls++; };
  app.closeFleetStream = () => { closeStreamCalls++; };
  app.stopNetworkMapTimer = () => {};
  app.setupFleetStream = () => {};
  app.startAnimationLoop = () => {};
  app.refreshAllData = () => { refreshCalls++; };
  app.animFrameId = 42;
  app.setupPageVisibility();
  app.startAutoRefresh();

  h.documentObj.hidden = true;
  h.documentObj.dispatchEvent({ type: 'visibilitychange' });
  assert.equal(app.isTabVisible, false);
  assert.equal(cancelRafCalls, 1, 'RAF must always be cancelled when tab is hidden');
  assert.equal(closeStreamCalls, 0, 'SSE stream stays open while an alarm is armed');

  // Reduced-cadence background poll (60s) fires when alarm is armed
  await h.advance(59000);
  assert.equal(refreshCalls, 0);
  await h.advance(1000);
  assert.equal(refreshCalls, 1);

  // Background arrival triggers browser Notification when granted
  h.FakeNotification.permission = 'granted';
  app.checkArrivalAlerts({
    activeBuses: [{ vehicleId: '2675', toStopId: 'ST1', secondsToNextStop: 110 }]
  }, 'ST1');
  assert.equal(h.notifications.length, 1);
  assert.equal(h.notifications[0].title, 'alarm.arrivalNotifTitle');

  // 4. Hidden tab with NO alarm armed closes SSE stream and pauses polling as before
  app.toggleSound(); // disarm
  assert.equal(app.hasActiveAlarm(), false);
  assert.equal(closeStreamCalls, 1, 'Disarming last alarm while hidden closes SSE stream');

  h.documentObj.hidden = false;
  h.documentObj.dispatchEvent({ type: 'visibilitychange' });
  refreshCalls = 0;
  closeStreamCalls = 0;
  h.documentObj.hidden = true;
  h.documentObj.dispatchEvent({ type: 'visibilitychange' });
  assert.equal(closeStreamCalls, 1, 'Hiding tab with no alarm closes SSE stream');
  await h.advance(120000);
  assert.equal(refreshCalls, 0, 'Hiding tab with no alarm pauses polling');
}

(async () => {
  testIsDisruptionActiveTimeWindows();
  await testOpenDisruptionsModalAndRenderList();
  await testDisruptionsModalSearchOptimizationAndDebounce();
  testDisruptionsSearchBenchmark100Items();
  await testRenderLineDelayStats();
  testDecodeHtmlAndSafeUrl();
  testRenderDisruptionsBannerAndRailAlertsBanner();
  testRenderEtaDisplay();
  testRenderTelemetryFields();
  testStopFilters();
  await testShareLiveBusFallback();
  testLinePicker();
  await testFleetPollingAndActiveBusesCount();
  testProximityAlarmAndAudioLifecycle();
  await testUnifiedAlarmBannerPresetsAndErrors();
  await testArrivalAlertsCompositeDedupAudioResumeAndBackground();
  console.log('PASS app_alerts_eta_alarms_test.js (16 tests)');
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
