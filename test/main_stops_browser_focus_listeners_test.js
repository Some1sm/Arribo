'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

/**
 * Offline VM unit tests for real main-screen handlers in:
 * - public/js/screens/main/stops-browser.js
 *     (isMapWidthExpanded, getActiveScheduleContainer, syncSchedulePlacement,
 *      renderLineSchedule, showToast, processPendingSharedFocus)
 * - public/js/screens/main/network-controls.js
 *     (setupEventListeners)
 */

function toCamelDatasetKey(attrName) {
  return attrName
    .slice(5)
    .replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
}

function splitSelectorList(selector) {
  return String(selector || '')
    .split(',')
    .map(part => part.trim())
    .filter(Boolean);
}

function matchSimpleSelector(el, simple) {
  if (!el || !simple) return false;
  let rest = simple.trim();
  if (!rest) return false;

  const tagMatch = rest.match(/^[a-zA-Z][a-zA-Z0-9-]*/);
  if (tagMatch) {
    if ((el.tagName || '').toLowerCase() !== tagMatch[0].toLowerCase()) return false;
    rest = rest.slice(tagMatch[0].length);
  }

  const tokenRe = /(#[^.#[\]]+|\.[^.#[\]]+|\[\s*([^\]=]+?)(?:\s*=\s*"([^"]*)"|\s*=\s*'([^']*)'|\s*=\s*([^\]]+))?\s*\])/g;
  let consumed = 0;
  let match;
  while ((match = tokenRe.exec(rest)) !== null) {
    if (match.index !== consumed) return false;
    consumed = tokenRe.lastIndex;
    const token = match[1];
    if (token.startsWith('#')) {
      if (el.id !== token.slice(1)) return false;
    } else if (token.startsWith('.')) {
      if (!el.classList.contains(token.slice(1))) return false;
    } else {
      const attrName = match[2].trim();
      const expected = match[3] ?? match[4] ?? (match[5] !== undefined ? match[5].trim() : undefined);
      const actual = el.getAttribute(attrName);
      if (expected === undefined) {
        if (actual === null) return false;
      } else if (actual !== expected) {
        return false;
      }
    }
  }
  return consumed === rest.length;
}

function matchesSelector(el, selector) {
  for (const branch of splitSelectorList(selector)) {
    const parts = branch.split(/\s+/).filter(Boolean);
    if (parts.length === 0) continue;
    if (!matchSimpleSelector(el, parts[parts.length - 1])) continue;
    let cur = el.parentNode;
    let idx = parts.length - 2;
    while (idx >= 0 && cur) {
      if (matchSimpleSelector(cur, parts[idx])) {
        idx -= 1;
      }
      cur = cur.parentNode;
    }
    if (idx < 0) return true;
  }
  return false;
}

function createFakeElement(tagName = 'div', opts = {}) {
  const classes = new Set();
  const attrs = new Map();
  const listeners = new Map();
  let html = '';

  const classList = {
    add(...names) {
      for (const name of names) {
        if (name) classes.add(String(name));
      }
    },
    remove(...names) {
      for (const name of names) classes.delete(String(name));
    },
    toggle(name, force) {
      if (force === undefined) {
        if (classes.has(name)) {
          classes.delete(name);
          return false;
        }
        classes.add(name);
        return true;
      }
      if (force) {
        classes.add(name);
        return true;
      }
      classes.delete(name);
      return false;
    },
    contains(name) {
      return classes.has(name);
    }
  };

  const el = {
    tagName: String(tagName).toUpperCase(),
    id: opts.id || '',
    value: opts.value || '',
    textContent: opts.textContent || '',
    hidden: Boolean(opts.hidden),
    style: {},
    dataset: {},
    classList,
    children: [],
    parentNode: null,
    scrollLeft: opts.scrollLeft || 0,
    focused: false,
    scrollIntoViewCalls: [],
    scrollByCalls: [],
    setAttribute(name, val) {
      const str = String(val);
      attrs.set(name, str);
      if (name === 'id') el.id = str;
      if (name === 'class') {
        classes.clear();
        for (const cls of str.split(/\s+/).filter(Boolean)) classes.add(cls);
      }
      if (name.startsWith('data-')) {
        el.dataset[toCamelDatasetKey(name)] = str;
      }
    },
    getAttribute(name) {
      if (name === 'id') return el.id || null;
      if (name === 'class') return classes.size ? Array.from(classes).join(' ') : null;
      return attrs.has(name) ? attrs.get(name) : null;
    },
    removeAttribute(name) {
      attrs.delete(name);
      if (name === 'id') el.id = '';
      if (name === 'class') classes.clear();
      if (name.startsWith('data-')) {
        delete el.dataset[toCamelDatasetKey(name)];
      }
    },
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = el;
      el.children.push(child);
      return child;
    },
    removeChild(child) {
      const idx = el.children.indexOf(child);
      if (idx >= 0) {
        el.children.splice(idx, 1);
        child.parentNode = null;
      }
      return child;
    },
    remove() {
      if (el.parentNode) {
        el.parentNode.removeChild(el);
      }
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
    listenerCount(type) {
      return (listeners.get(type) || []).length;
    },
    dispatchEvent(typeOrEvent, eventInit = {}) {
      const isObj = typeof typeOrEvent === 'object' && typeOrEvent !== null;
      const type = isObj ? typeOrEvent.type : typeOrEvent;
      const ev = isObj ? typeOrEvent : { type, ...eventInit };
      if (!ev.target) ev.target = el;
      ev.currentTarget = el;
      if (typeof ev.preventDefault !== 'function') {
        ev.defaultPrevented = false;
        ev.preventDefault = () => { ev.defaultPrevented = true; };
      }
      if (typeof ev.stopPropagation !== 'function') {
        ev.propagationStopped = false;
        ev.stopPropagation = () => { ev.propagationStopped = true; };
      }
      for (const fn of [...(listeners.get(type) || [])]) {
        fn(ev);
      }
      return ev;
    },
    click() {
      return el.dispatchEvent('click', { target: el });
    },
    focus() {
      el.focused = true;
    },
    scrollIntoView(arg) {
      el.scrollIntoViewCalls.push(arg && typeof arg === 'object' ? { ...arg } : arg);
    },
    scrollBy(arg) {
      el.scrollByCalls.push(arg && typeof arg === 'object' ? { ...arg } : arg);
    },
    matches(selector) {
      return matchesSelector(el, selector);
    },
    closest(selector) {
      let cur = el;
      while (cur) {
        if (matchesSelector(cur, selector)) return cur;
        cur = cur.parentNode;
      }
      return null;
    },
    querySelectorAll(selector) {
      const found = [];
      const walk = (node) => {
        for (const child of node.children) {
          if (matchesSelector(child, selector)) found.push(child);
          walk(child);
        }
      };
      walk(el);
      return found;
    },
    querySelector(selector) {
      return el.querySelectorAll(selector)[0] || null;
    }
  };

  Object.defineProperty(el, 'className', {
    get() {
      return Array.from(classes).join(' ');
    },
    set(val) {
      classes.clear();
      for (const cls of String(val || '').split(/\s+/).filter(Boolean)) classes.add(cls);
    },
    enumerable: true,
    configurable: true
  });

  Object.defineProperty(el, 'innerHTML', {
    get() {
      return html;
    },
    set(val) {
      html = String(val ?? '');
      el.children = [];
      hydrateInteractiveHtmlChildren(el, html);
    },
    enumerable: true,
    configurable: true
  });

  if (opts.className) el.className = opts.className;
  if (opts.attrs) {
    for (const [k, v] of Object.entries(opts.attrs)) {
      el.setAttribute(k, v);
    }
  }
  return el;
}

function parseAttributes(rawAttrs) {
  const out = {};
  const attrRe = /([a-zA-Z0-9_-]+)(?:="([^"]*)")?/g;
  let match;
  while ((match = attrRe.exec(rawAttrs || '')) !== null) {
    out[match[1]] = match[2] !== undefined ? match[2] : '';
  }
  return out;
}

function hydrateInteractiveHtmlChildren(parent, html) {
  const buttonRe = /<button\b([^>]*)>([\s\S]*?)<\/button>/gi;
  let match;
  while ((match = buttonRe.exec(html)) !== null) {
    const attrs = parseAttributes(match[1]);
    const btn = createFakeElement('button', { attrs });
    btn.textContent = match[2].replace(/<[^>]*>/g, '').trim();
    parent.appendChild(btn);
  }

  const selectRe = /<select\b([^>]*)>([\s\S]*?)<\/select>/gi;
  while ((match = selectRe.exec(html)) !== null) {
    const attrs = parseAttributes(match[1]);
    const select = createFakeElement('select', { attrs });
    const optionRe = /<option\b([^>]*)>([\s\S]*?)<\/option>/gi;
    let optMatch;
    let firstVal = '';
    let selectedVal = null;
    while ((optMatch = optionRe.exec(match[2])) !== null) {
      const optAttrs = parseAttributes(optMatch[1]);
      const optVal = optAttrs.value ?? '';
      if (firstVal === '' && optVal !== '') firstVal = optVal;
      if (Object.prototype.hasOwnProperty.call(optAttrs, 'selected')) {
        selectedVal = optVal;
      }
      const opt = createFakeElement('option', { value: optVal, attrs: optAttrs });
      opt.textContent = optMatch[2].replace(/<[^>]*>/g, '').trim();
      select.appendChild(opt);
    }
    select.value = selectedVal !== null ? selectedVal : firstVal;
    parent.appendChild(select);
  }
}

function createFakeTimers() {
  let nowMs = 0;
  let nextId = 1;
  const timers = new Map();
  const rafQueue = [];

  function setTimeoutFake(fn, delay = 0) {
    const id = nextId++;
    const ms = Math.max(0, Number(delay) || 0);
    timers.set(id, { id, fn, delay: ms, due: nowMs + ms });
    return id;
  }

  function clearTimeoutFake(id) {
    timers.delete(id);
  }

  function requestAnimationFrameFake(fn) {
    rafQueue.push(fn);
    return rafQueue.length;
  }

  function flushRaf() {
    while (rafQueue.length > 0) {
      const fn = rafQueue.shift();
      fn(nowMs);
    }
  }

  function advanceTimers(ms) {
    const target = nowMs + ms;
    while (true) {
      let next = null;
      for (const entry of timers.values()) {
        if (entry.due <= target && (!next || entry.due < next.due || (entry.due === next.due && entry.id < next.id))) {
          next = entry;
        }
      }
      if (!next) break;
      timers.delete(next.id);
      nowMs = next.due;
      next.fn();
    }
    nowMs = target;
  }

  function pendingDelays() {
    return Array.from(timers.values())
      .sort((a, b) => a.due - b.due || a.id - b.id)
      .map(t => t.delay);
  }

  return {
    setTimeout: setTimeoutFake,
    clearTimeout: clearTimeoutFake,
    requestAnimationFrame: requestAnimationFrameFake,
    flushRaf,
    advanceTimers,
    pendingDelays,
    pendingCount: () => timers.size
  };
}

function createFixedDateClass(hours, minutes) {
  const fixedInstant = new Date(2026, 4, 14, hours, minutes, 0, 0).getTime();
  return class FixedDate extends Date {
    constructor(...args) {
      if (args.length === 0) {
        super(fixedInstant);
      } else {
        super(...args);
      }
    }
    static now() {
      return fixedInstant;
    }
  };
}

function createLocalStorageStub(initial = {}, opts = {}) {
  const store = new Map(Object.entries(initial));
  return {
    store,
    throwOnGet: Boolean(opts.throwOnGet),
    throwOnSet: Boolean(opts.throwOnSet),
    getItem(key) {
      if (this.throwOnGet) throw new Error('localStorage.getItem denied');
      return store.has(key) ? store.get(key) : null;
    },
    setItem(key, value) {
      if (this.throwOnSet) throw new Error('localStorage.setItem quota exceeded');
      store.set(String(key), String(value));
    },
    removeItem(key) {
      store.delete(String(key));
    }
  };
}

function createHarness(opts = {}) {
  const timers = createFakeTimers();
  const localStorage = createLocalStorageStub(opts.storage || {}, opts.storageOpts || {});
  const announcements = [];
  const docListeners = new Map();
  const winListeners = new Map();
  const body = createFakeElement('body');

  function findById(root, id) {
    if (root.id === id) return root;
    for (const child of root.children) {
      const hit = findById(child, id);
      if (hit) return hit;
    }
    return null;
  }

  const document = {
    hidden: false,
    body,
    createElement(tag) {
      return createFakeElement(tag);
    },
    getElementById(id) {
      return findById(body, id);
    },
    querySelector(sel) {
      return body.querySelector(sel);
    },
    querySelectorAll(sel) {
      return body.querySelectorAll(sel);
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
    dispatchEvent(type, ev = {}) {
      const eventObj = {
        type,
        defaultPrevented: false,
        propagationStopped: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this.propagationStopped = true; },
        ...ev
      };
      for (const fn of [...(docListeners.get(type) || [])]) {
        fn(eventObj);
      }
      return eventObj;
    }
  };

  function escHtml(value) {
    return String(value ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function formatI18n(key, vars) {
    if (!vars || typeof vars !== 'object') return key;
    const pairs = Object.keys(vars).sort().map(k => `${k}=${vars[k]}`).join(',');
    return `${key}(${pairs})`;
  }

  const sandbox = {
    console,
    Date: createFixedDateClass(opts.fixedHours ?? 10, opts.fixedMinutes ?? 15),
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    requestAnimationFrame: timers.requestAnimationFrame,
    Map,
    Set,
    WeakMap,
    Intl,
    localStorage,
    document,
    location: { origin: 'https://arribo.test', protocol: 'https:', host: 'arribo.test', pathname: '/', hash: '' },
    ArriboI18n: {
      lang: opts.lang || 'ca',
      getLang: () => opts.lang || 'ca',
      t: formatI18n
    },
    TransitUtils: {
      esc: escHtml,
      safeUrl(url) {
        const str = String(url || '').trim();
        return /^https?:\/\//i.test(str) ? escHtml(str) : '';
      },
      t(key, vars) {
        return formatI18n(key, vars);
      },
      announceStatus(msg, politeness) {
        announcements.push({ msg, politeness });
      },
      parseCoordPair(latRaw, lonRaw) {
        const lat = parseFloat(latRaw);
        const lon = parseFloat(lonRaw);
        return Number.isFinite(lat) && Number.isFinite(lon) ? { lat, lon } : null;
      }
    },
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = winListeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchWindowEvent(type, ev = {}) {
      const eventObj = {
        type,
        defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        ...ev
      };
      for (const fn of [...(winListeners.get(type) || [])]) {
        fn(eventObj);
      }
      return eventObj;
    },
    windowListenerCount(type) {
      return (winListeners.get(type) || []).length;
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.loadMainApp(ctx);

  const app = Object.create(ctx.TransitApp.prototype);
  app.activeLineId = 'L1';
  app.activeDirection = '1';
  app.stopsViewMode = 'schematic';
  app.activeBuses = [];
  app.allStops = [];
  app.pendingDirection = null;
  app.pendingFocusBusId = null;
  app.pendingFocusStopId = null;
  app.pendingSearchQuery = null;

  return { app, ctx, sandbox, document, body, timers, localStorage, announcements };
}

function testSchedulePlacementAndContainerToggling() {
  const { app, body } = createHarness();
  const explorerGrid = createFakeElement('div', { className: 'explorer-grid' });
  const underCard = createFakeElement('section', { id: 'line-schedule-card' });
  const underMapBox = createFakeElement('div', { id: 'line-schedule-under-map' });
  const schedTabBtn = createFakeElement('button', { id: 'btn-stops-mode-schedule' });
  const schedScrollBox = createFakeElement('div', { id: 'stops-schedule-scroll' });

  underCard.appendChild(underMapBox);
  body.appendChild(explorerGrid);
  body.appendChild(underCard);
  body.appendChild(schedTabBtn);
  body.appendChild(schedScrollBox);

  const viewModeCalls = [];
  let renderCount = 0;
  app.setStopsViewMode = (mode) => {
    app.stopsViewMode = mode;
    viewModeCalls.push(mode);
  };
  app.renderLineSchedule = () => {
    renderCount += 1;
  };

  // Compact mode without schedule data
  assert.equal(app.isMapWidthExpanded(), false);
  assert.equal(app.getActiveScheduleContainer(), underMapBox);
  app.syncSchedulePlacement();
  assert.equal(underCard.hidden, false);
  assert.equal(schedTabBtn.hidden, true);
  assert.equal(renderCount, 0, 'should not render when _scheduleData is null');
  assert.deepEqual(viewModeCalls, []);

  // Expanded mode with schedule data
  explorerGrid.classList.add('expanded-width');
  app._scheduleData = { directions: [] };
  app.stopsViewMode = 'schedule';
  assert.equal(app.isMapWidthExpanded(), true);
  assert.equal(app.getActiveScheduleContainer(), schedScrollBox);
  app.syncSchedulePlacement();
  assert.equal(underCard.hidden, true);
  assert.equal(schedTabBtn.hidden, false);
  assert.equal(renderCount, 1);
  assert.deepEqual(viewModeCalls, [], 'stays in schedule view while expanded');

  // Collapse back to compact while in schedule tab -> falls back to schematic
  explorerGrid.classList.remove('expanded-width');
  app.syncSchedulePlacement();
  assert.equal(underCard.hidden, false);
  assert.equal(schedTabBtn.hidden, true);
  assert.deepEqual(viewModeCalls, ['schematic']);
  assert.equal(renderCount, 2);
}

function testRenderLineScheduleInteractiveAndEdgeCases() {
  const { app, body } = createHarness({ fixedHours: 10, fixedMinutes: 15 });
  const explorerGrid = createFakeElement('div', { className: 'explorer-grid' });
  const underMapBox = createFakeElement('div', { id: 'line-schedule-under-map' });
  const schedScrollBox = createFakeElement('div', { id: 'stops-schedule-scroll' });
  body.appendChild(explorerGrid);
  body.appendChild(underMapBox);
  body.appendChild(schedScrollBox);

  const loadedStops = [];
  app.loadLineSchedule = (stopId) => {
    loadedStops.push(stopId);
  };

  // Guard: no data -> no-op
  app._scheduleData = null;
  app.renderLineSchedule();
  assert.equal(underMapBox.innerHTML, '');

  // Full multi-direction fixture with 6 distinct hours (triggers sched-grid-wide in compact mode)
  app._scheduleDir = '1';
  app._scheduleDayType = 'weekday';
  app._scheduleStopId = 'S1';
  app._scheduleData = {
    todayDayType: 'weekday',
    agency: 'Mataró Bus',
    calendarExpired: true,
    directions: [
      {
        direction: '1',
        name: 'Cap a Cirera',
        selectedStop: { id: 'S2', name: 'Plaça Tereses' },
        stops: [
          { id: 'S1', name: 'Estació' },
          { id: 'S2', name: 'Plaça Tereses' }
        ],
        days: {
          weekday: {
            first: '06:00',
            last: '11:30',
            count: 7,
            avgHeadwayMin: 15,
            times: ['06:00', '07:00', '08:00', '09:45', '10:10', '10:20', '11:30']
          },
          saturday: {
            first: '08:00',
            last: '20:00',
            count: 2,
            avgHeadwayMin: 75,
            times: ['08:00', '10:30']
          },
          sunday: {
            first: null,
            last: null,
            count: 0,
            avgHeadwayMin: 0,
            times: []
          }
        }
      },
      {
        direction: '2',
        name: 'Centre',
        selectedStop: { id: 'S9', name: 'Hospital' },
        stops: [{ id: 'S9', name: 'Hospital' }],
        days: {
          weekday: {
            first: '07:00',
            last: '19:00',
            count: 2,
            avgHeadwayMin: 120,
            times: ['07:00', '19:00']
          },
          saturday: { count: 0, times: [] },
          sunday: { count: 0, times: [] }
        }
      }
    ]
  };

  app.renderLineSchedule();

  // Compact mode with 6 hour rows -> sched-grid-wide
  assert.ok(underMapBox.innerHTML.includes('sched-grid-wide'), 'compact >= 6 hour rows uses wide grid');
  assert.ok(underMapBox.innerHTML.includes('schedule.everyMin(m=15)'), 'headway < 60m formatted with everyMin');
  assert.ok(underMapBox.innerHTML.includes('schedule.expiredNote'), 'renders calendarExpired notice');
  assert.ok(
    underMapBox.innerHTML.includes('<span class="sched-time-chip is-next" title="schedule.nextBadge">10:20</span>'),
    'highlights first departure >= 10:15 on todayDayType'
  );
  assert.ok(!underMapBox.innerHTML.includes('is-next" title="schedule.nextBadge">10:10'), 'does not highlight past departure');

  // Switch to Saturday tab via real DOM click listener
  const satBtn = underMapBox.querySelectorAll('[data-sched-day]').find(b => b.dataset.schedDay === 'saturday');
  assert.ok(satBtn, 'saturday day tab button must exist');
  satBtn.click();
  assert.equal(app._scheduleDayType, 'saturday');
  assert.ok(underMapBox.innerHTML.includes('schedule.everyHM(h=1,m=15)'), 'headway 75m -> 1h 15m');
  assert.ok(!underMapBox.innerHTML.includes('is-next'), 'non-today tab does not highlight next chip');
  assert.ok(!underMapBox.innerHTML.includes('sched-grid-wide'), '< 6 hour rows omits wide grid');

  // Switch to Sunday tab -> empty times fallback + em-dash headway
  const sunBtn = underMapBox.querySelectorAll('[data-sched-day]').find(b => b.dataset.schedDay === 'sunday');
  assert.ok(sunBtn, 'sunday day tab button must exist');
  sunBtn.click();
  assert.equal(app._scheduleDayType, 'sunday');
  assert.ok(underMapBox.innerHTML.includes('schedule.noService'), 'empty times renders noService fallback');
  assert.ok(underMapBox.innerHTML.includes('<span class="sched-kpi-val">—</span>'), 'zero headway renders em-dash');

  // Change direction via #sched-dir-select -> resets _scheduleStopId and re-renders
  const dirSel = underMapBox.querySelector('#sched-dir-select');
  assert.ok(dirSel, 'multi-direction schedule renders #sched-dir-select');
  dirSel.value = '2';
  dirSel.dispatchEvent('change');
  assert.equal(app._scheduleDir, '2');
  assert.equal(app._scheduleStopId, '');

  // Switch back to weekday on direction 2 -> exact 120m headway uses schedule.everyH
  const wdBtn = underMapBox.querySelectorAll('[data-sched-day]').find(b => b.dataset.schedDay === 'weekday');
  wdBtn.click();
  assert.ok(underMapBox.innerHTML.includes('schedule.everyH(h=2)'), 'exact 120m headway formatted with everyH');

  // Change stop via #sched-stop-select -> calls loadLineSchedule(value)
  const stopSel = underMapBox.querySelector('#sched-stop-select');
  assert.ok(stopSel, 'renders #sched-stop-select');
  stopSel.value = 'S9';
  stopSel.dispatchEvent('change');
  assert.deepEqual(loadedStops, ['S9']);

  // Single-direction + cutoverWarning (safe link) + expanded width (no sched-grid-wide)
  explorerGrid.classList.add('expanded-width');
  app._scheduleDir = '1';
  app._scheduleDayType = 'weekday';
  app._scheduleData = {
    todayDayType: 'weekday',
    agency: 'TMB',
    cutoverWarning: {
      notices: { ca: 'Nou horari <oficial>' },
      referenceUrl: 'https://tmb.cat/horaris?line=1&a=2'
    },
    directions: [app._scheduleData.directions[0]]
  };
  app.renderLineSchedule();
  assert.equal(schedScrollBox.querySelector('#sched-dir-select'), null, 'single-direction omits #sched-dir-select');
  assert.ok(!schedScrollBox.innerHTML.includes('sched-grid-wide'), 'expanded mode omits sched-grid-wide');
  assert.ok(schedScrollBox.innerHTML.includes('Nou horari &lt;oficial&gt;'), 'escapes cutover notice HTML');
  assert.ok(
    schedScrollBox.innerHTML.includes('href="https://tmb.cat/horaris?line=1&amp;a=2"'),
    'renders safe https referenceUrl'
  );

  // Unsafe javascript: referenceUrl is omitted
  app._scheduleData.cutoverWarning.referenceUrl = 'javascript:alert(1)';
  app.renderLineSchedule();
  assert.ok(!schedScrollBox.innerHTML.includes('sched-note-link'), 'rejects non-http(s) cutover referenceUrl');
}

function testShowToastLifecycleAndEscaping() {
  const { app, document, timers, announcements } = createHarness();

  // First toast creates #app-toast-container, escapes HTML, announces politely, and auto-dismisses (3500ms -> 300ms)
  app.showToast('Alert <b>L1</b> & "ok"');
  const container = document.getElementById('app-toast-container');
  assert.ok(container, 'creates #app-toast-container on document.body');
  assert.equal(container.children.length, 1);

  const firstItem = container.children[0];
  assert.ok(firstItem.innerHTML.includes('Alert &lt;b&gt;L1&lt;/b&gt; &amp; &quot;ok&quot;'), 'escapes HTML in toast message');
  assert.deepEqual(announcements, [{ msg: 'Alert <b>L1</b> & "ok"', politeness: 'polite' }]);
  assert.equal(firstItem.classList.contains('show'), false);

  timers.flushRaf();
  assert.equal(firstItem.classList.contains('show'), true, 'requestAnimationFrame adds .show');
  assert.deepEqual(timers.pendingDelays(), [3500]);

  timers.advanceTimers(3499);
  assert.equal(container.children.length, 1);
  assert.equal(firstItem.classList.contains('hide'), false);

  timers.advanceTimers(1);
  assert.equal(firstItem.classList.contains('show'), false);
  assert.equal(firstItem.classList.contains('hide'), true);
  assert.deepEqual(timers.pendingDelays(), [300]);

  timers.advanceTimers(299);
  assert.equal(container.children.length, 1);
  timers.advanceTimers(1);
  assert.equal(container.children.length, 0, '300ms timer removes auto-dismissed toast');

  // Second toast reuses container and tests close button 250ms dismissal
  app.showToast('Closable toast', 3500);
  assert.equal(document.getElementById('app-toast-container'), container, 'reuses existing #app-toast-container');
  assert.equal(container.children.length, 1);
  const secondItem = container.children[0];
  timers.flushRaf();

  const closeBtn = secondItem.querySelector('.app-toast-close');
  assert.ok(closeBtn, 'renders .app-toast-close button');
  closeBtn.click();
  assert.equal(secondItem.classList.contains('hide'), true);
  assert.deepEqual(timers.pendingDelays(), [250, 3500]);

  timers.advanceTimers(250);
  assert.equal(container.children.length, 0, 'close click removes toast after 250ms');

  // Advancing through original 3500ms timer is a safe no-op (parentNode is null, no 300ms timer scheduled)
  timers.advanceTimers(3250);
  assert.equal(timers.pendingCount(), 0);
}

function testProcessPendingSharedFocusBranches() {
  // 1. pendingDirection mismatch early-returns and calls switchLine
  {
    const { app, timers } = createHarness();
    const switched = [];
    app.activeLineId = 'L3';
    app.activeDirection = '1';
    app.pendingDirection = '2';
    app.pendingFocusBusId = '1042';
    app.pendingFocusStopId = 'S1';
    app.pendingSearchQuery = 'centre';
    app.switchLine = (lineId, dir) => switched.push({ lineId, dir });

    app.processPendingSharedFocus({ code: 'L3' });
    assert.deepEqual(switched, [{ lineId: 'L3', dir: '2' }]);
    assert.equal(app.pendingDirection, null);
    assert.equal(app.pendingFocusBusId, '1042', 'early return preserves pending focus fields for next load');
    assert.equal(timers.pendingCount(), 0);
  }

  // 2. pendingFocusBusId: exact match, digit-stripped match, and missing fallback (400ms timer)
  {
    const { app, timers } = createHarness();
    const focused = [];
    const popups = [];
    const highlighted = [];
    const toasts = [];
    app.focusBusOnMap = (vId, coords) => focused.push({
      vId,
      coords: coords ? { lat: coords.lat, lon: coords.lon } : null
    });
    app.mapController = { openBusPopup: (vId) => popups.push(vId) };
    app.highlightSchematicBus = (vId) => highlighted.push(vId);
    app.showToast = (msg) => toasts.push(msg);

    // Exact match by vehicleId
    app.activeBuses = [{ vehicleId: 'B-101', lat: 41.54, lon: 2.44 }];
    app.pendingFocusBusId = ' B-101 ';
    app.processPendingSharedFocus({ code: 'L1' });
    assert.equal(app.pendingFocusBusId, null);
    assert.deepEqual(timers.pendingDelays(), [400]);

    timers.advanceTimers(400);
    assert.deepEqual(focused, [{ vId: 'B-101', coords: { lat: 41.54, lon: 2.44 } }]);
    assert.deepEqual(popups, ['B-101']);
    assert.deepEqual(highlighted, ['B-101']);
    assert.deepEqual(toasts, ['app.focusBusLive(id=B-101,line=L1)']);

    // Digit-stripped match (e.g., pending 'BUS-042' matches vehicleId 'V042')
    focused.length = 0;
    popups.length = 0;
    highlighted.length = 0;
    toasts.length = 0;
    app.activeBuses = [{ vehicleId: 'V042', lat: 41.55, lon: 2.45 }];
    app.pendingFocusBusId = 'BUS-042';
    app.processPendingSharedFocus(null);
    timers.advanceTimers(400);
    assert.deepEqual(focused, [{ vId: 'V042', coords: { lat: 41.55, lon: 2.45 } }]);
    assert.deepEqual(toasts, ['app.focusBusLive(id=V042,line=timeline.lineFallback)']);

    // Missing bus fallback
    focused.length = 0;
    toasts.length = 0;
    app.activeBuses = [{ vehicleId: 'V999', lat: 41.55, lon: 2.45 }];
    app.pendingFocusBusId = '777';
    app.processPendingSharedFocus({ code: 'L1' });
    timers.advanceTimers(400);
    assert.deepEqual(focused, []);
    assert.deepEqual(toasts, ['app.focusBusNotFound(id=777)']);
  }

  // 3. pendingFocusStopId: exact with coords, substring without coords, and unknown fallback
  {
    const { app, body, timers } = createHarness();
    const targets = [];
    const mapFocuses = [];
    const inspected = [];
    app.setTargetStop = (id) => targets.push(id);
    app.mapController = { focusTargetStop: (lat, lon) => mapFocuses.push({ lat, lon }) };
    app.inspectStop = (id, name) => inspected.push({ id, name });

    const block1 = createFakeElement('div', { className: 'schematic-stop-block' });
    const node1 = createFakeElement('div', { attrs: { 'data-stop-id': 'S10' } });
    block1.appendChild(node1);
    const block2 = createFakeElement('div', { className: 'schematic-stop-block' });
    const node2 = createFakeElement('div', { attrs: { 'data-stop-id': 'S20' } });
    block2.appendChild(node2);
    body.appendChild(block1);
    body.appendChild(block2);

    app.allStops = [
      { id: 'S10', code: 'C10', name: 'Plaça Santa Anna', lat: 41.539, lon: 2.445 },
      { id: 'S20', code: 'C20', name: 'Hospital de Mataró' }
    ];

    // Exact code match with coordinates
    app.pendingFocusStopId = 'c10';
    app.processPendingSharedFocus({ code: 'L1' });
    assert.deepEqual(timers.pendingDelays(), [400]);
    timers.advanceTimers(400);
    assert.deepEqual(targets, ['S10']);
    assert.deepEqual(mapFocuses, [{ lat: 41.539, lon: 2.445 }]);
    assert.deepEqual(inspected, [{ id: 'S10', name: 'Plaça Santa Anna' }]);
    assert.deepEqual(node1.scrollIntoViewCalls, [{ behavior: 'smooth', block: 'center' }]);

    // Substring match without coordinates -> sets target and scrolls, skips focusTargetStop & inspectStop
    targets.length = 0;
    mapFocuses.length = 0;
    inspected.length = 0;
    app.pendingFocusStopId = 'hospital';
    app.processPendingSharedFocus({ code: 'L1' });
    timers.advanceTimers(400);
    assert.deepEqual(targets, ['S20']);
    assert.deepEqual(mapFocuses, []);
    assert.deepEqual(inspected, []);
    assert.deepEqual(node2.scrollIntoViewCalls, [{ behavior: 'smooth', block: 'center' }]);

    // Unknown stop fallback -> calls setTargetStop(rawTarget)
    targets.length = 0;
    app.pendingFocusStopId = 'UNKNOWN_99';
    app.processPendingSharedFocus({ code: 'L1' });
    timers.advanceTimers(400);
    assert.deepEqual(targets, ['UNKNOWN_99']);
  }

  // 4. pendingSearchQuery in schematic vs list mode
  {
    const { app, body } = createHarness();
    const searchInput = createFakeElement('input', { id: 'stop-search-input' });
    body.appendChild(searchInput);

    const schematicFilters = [];
    const listFilters = [];
    app.filterSchematicStops = (q) => schematicFilters.push(q);
    app.filterListStops = (q) => listFilters.push(q);

    app.stopsViewMode = 'schematic';
    app.pendingSearchQuery = 'rocafonda';
    app.processPendingSharedFocus({ code: 'L1' });
    assert.equal(searchInput.value, 'rocafonda');
    assert.equal(app.pendingSearchQuery, null);
    assert.deepEqual(schematicFilters, ['rocafonda']);
    assert.deepEqual(listFilters, []);

    app.stopsViewMode = 'list';
    app.pendingSearchQuery = 'cerdanyola';
    app.processPendingSharedFocus({ code: 'L1' });
    assert.equal(searchInput.value, 'cerdanyola');
    assert.deepEqual(listFilters, ['cerdanyola']);
  }
}

function testSetupEventListenersInteractions() {
  const { app, sandbox, document, body, timers, localStorage } = createHarness({
    storage: { arribo_telemetry_open: '1' }
  });

  // Build main-screen DOM fixtures
  const telemetryCard = createFakeElement('div', { id: 'telemetry-card' });
  const telemetryToggle = createFakeElement('button', { id: 'telemetry-toggle' });
  const telemetryBody = createFakeElement('div', { id: 'telemetry-body' });
  const telemetryLabel = createFakeElement('span', { id: 'telemetry-toggle-label' });
  telemetryCard.appendChild(telemetryToggle);
  telemetryCard.appendChild(telemetryBody);
  telemetryCard.appendChild(telemetryLabel);
  body.appendChild(telemetryCard);

  const lineRow = createFakeElement('div', { attrs: { 'data-open-line': 'L4' } });
  const websiteLink = createFakeElement('a', { className: 'line-website-link' });
  lineRow.appendChild(websiteLink);
  body.appendChild(lineRow);

  const timelineContainer = createFakeElement('div', { id: 'corridor-timeline-container' });
  const timelineWrapper = createFakeElement('div', { className: 'corridor-timeline-wrapper' });
  const timelineTrack = createFakeElement('div', { className: 'corridor-timeline-track', scrollLeft: 100 });
  const timelineStep = createFakeElement('div', { className: 'corridor-step', attrs: { 'data-target-id': 'S42' } });
  const timelineInnerBtn = createFakeElement('button', { className: 'inner-btn' });
  const scrollLeftBtn = createFakeElement('button', { className: 'btn-timeline-scroll btn-timeline-scroll-left' });
  const scrollRightBtn = createFakeElement('button', { className: 'btn-timeline-scroll btn-timeline-scroll-right' });
  timelineTrack.appendChild(timelineStep);
  timelineTrack.appendChild(timelineInnerBtn);
  timelineWrapper.appendChild(scrollLeftBtn);
  timelineWrapper.appendChild(timelineTrack);
  timelineWrapper.appendChild(scrollRightBtn);
  timelineContainer.appendChild(timelineWrapper);
  body.appendChild(timelineContainer);

  const dirGroup = createFakeElement('div', { id: 'direction-toggle-group' });
  const dirBtn1 = createFakeElement('button', { className: 'btn-direction', attrs: { 'data-dir-id': '1' } });
  const dirBtn2 = createFakeElement('button', { className: 'btn-direction', attrs: { 'data-direction': '2' } });
  dirGroup.appendChild(dirBtn1);
  dirGroup.appendChild(dirBtn2);
  body.appendChild(dirGroup);

  const delegatedDirBtn = createFakeElement('button', { className: 'btn-select-dir-view', attrs: { 'data-dir-id': '2' } });
  const jumpTarget = createFakeElement('div', { id: 'dir-section-2' });
  const jumpBtn = createFakeElement('button', { className: 'btn-dir-jump', attrs: { 'data-dir-target': 'dir-section-2' } });
  const depItemValid = createFakeElement('div', {
    className: 'departure-item clickable-bus-dep',
    attrs: {
      'data-vehicle-id': 'BUS9',
      'data-bus-lat': '41.541',
      'data-bus-lon': '2.442',
      'data-stop-seq': '5',
      'data-stop-id': 'S5',
      'data-dep-index': '2'
    }
  });
  const depItemNoCoords = createFakeElement('div', {
    className: 'departure-item clickable-bus-dep',
    attrs: {
      'data-vehicle-id': 'BUS10',
      'data-bus-lat': 'invalid',
      'data-bus-lon': '',
      'data-stop-id': 'S6'
    }
  });
  const depInnerButton = createFakeElement('button');
  depItemValid.appendChild(depInnerButton);
  body.appendChild(delegatedDirBtn);
  body.appendChild(jumpTarget);
  body.appendChild(jumpBtn);
  body.appendChild(depItemValid);
  body.appendChild(depItemNoCoords);

  const stopsList = createFakeElement('div', { id: 'stops-list-scroll' });
  const stopRow = createFakeElement('div', {
    className: 'stop-row-item',
    attrs: { 'data-stop-id': 'S77', 'data-stop-name': 'Mataró Parc', 'data-dir-id': '1' }
  });
  const stopRowDirBtn = createFakeElement('button', { className: 'btn-select-dir-view', attrs: { 'data-dir-id': '2' } });
  stopRow.appendChild(stopRowDirBtn);
  stopsList.appendChild(stopRow);
  body.appendChild(stopsList);

  const schematicScroll = createFakeElement('div', { id: 'stops-schematic-scroll' });
  const shareBtn = createFakeElement('button', { attrs: { 'data-share-bus': 'V55' } });
  const busChip = createFakeElement('div', {
    className: 'schematic-bus-chip',
    attrs: { 'data-vehicle-id': 'V55', 'data-lat': '41.55', 'data-lon': '2.45' }
  });
  const stationNode = createFakeElement('div', {
    className: 'schematic-station-item',
    attrs: { 'data-stop-id': 'S88', 'data-stop-name': 'Estació', 'data-dir-id': '1' }
  });
  schematicScroll.appendChild(shareBtn);
  schematicScroll.appendChild(busChip);
  schematicScroll.appendChild(stationNode);
  body.appendChild(schematicScroll);

  const searchInput = createFakeElement('input', { id: 'stop-search-input' });
  const clearSearchBtn = createFakeElement('button', { id: 'btn-clear-stop-search' });
  body.appendChild(searchInput);
  body.appendChild(clearSearchBtn);

  const explorerGrid = createFakeElement('div', { className: 'explorer-grid' });
  const stopsBrowserCard = createFakeElement('section', { className: 'stops-browser-card' });
  const lineScheduleCard = createFakeElement('section', { id: 'line-schedule-card' });
  const btnLineSchedule = createFakeElement('button', { id: 'btn-line-schedule' });
  const headerLogo = createFakeElement('div', { id: 'header-logo-group' });
  body.appendChild(explorerGrid);
  body.appendChild(stopsBrowserCard);
  body.appendChild(lineScheduleCard);
  body.appendChild(btnLineSchedule);
  body.appendChild(headerLogo);

  // Spy methods on app instance
  const calls = {
    switchLine: [],
    switchDirection: [],
    setTargetStop: [],
    focusBusOnMap: [],
    inspectStop: [],
    shareLiveBus: [],
    updateTimelineScrollButtons: [],
    filterSchematicStops: [],
    filterListStops: [],
    setStopsViewMode: [],
    loadLineSchedule: 0,
    navigateToLanding: 0
  };

  Object.assign(app, {
    setupPageVisibility() {},
    setupGlobalSearch() {},
    setupLinePicker() {},
    setupMapResizeControls() {},
    setupWorkspaceCardOrder() {},
    setupDisruptionsModal() {},
    setupTrafficEvents() {},
    setupProximityAlarmEvents() {},
    switchLine(id) { calls.switchLine.push(id); },
    switchDirection(dir) {
      app.activeDirection = dir;
      calls.switchDirection.push(dir);
    },
    setTargetStop(id) { calls.setTargetStop.push(id); },
    focusBusOnMap(vId, coords, stopSeq, stopId, depIdx) {
      calls.focusBusOnMap.push({
        vId,
        coords: coords ? { lat: coords.lat, lon: coords.lon } : null,
        stopSeq,
        stopId,
        depIdx
      });
    },
    inspectStop(id, name, extra, dirId) {
      calls.inspectStop.push({ id, name, dirId });
    },
    shareLiveBus(id) { calls.shareLiveBus.push(id); },
    updateTimelineScrollButtons(track) { calls.updateTimelineScrollButtons.push(track); },
    filterSchematicStops(q) { calls.filterSchematicStops.push(q); },
    filterListStops(q) { calls.filterListStops.push(q); },
    setStopsViewMode(m) {
      app.stopsViewMode = m;
      calls.setStopsViewMode.push(m);
    },
    loadLineSchedule() { calls.loadLineSchedule += 1; },
    navigateToLanding() { calls.navigateToLanding += 1; }
  });

  app.setupEventListeners();

  // 1. #telemetry-toggle initial state from localStorage + click persistence + setItem error resilience
  assert.equal(telemetryToggle.getAttribute('aria-expanded'), 'true', 'loads open state from localStorage');
  assert.equal(telemetryBody.hidden, false);

  telemetryToggle.click();
  assert.equal(telemetryToggle.getAttribute('aria-expanded'), 'false');
  assert.equal(telemetryBody.hidden, true);
  assert.equal(localStorage.store.get('arribo_telemetry_open'), '0');

  localStorage.throwOnSet = true;
  telemetryToggle.click();
  assert.equal(telemetryToggle.getAttribute('aria-expanded'), 'true', 'still toggles when localStorage.setItem throws');
  assert.equal(telemetryBody.hidden, false);
  localStorage.throwOnSet = false;

  // 2. Document click delegation for .line-website-link and [data-open-line]
  const linkEv = document.dispatchEvent('click', { target: websiteLink });
  assert.equal(linkEv.propagationStopped, true);
  assert.deepEqual(calls.switchLine, []);

  document.dispatchEvent('click', { target: lineRow });
  assert.deepEqual(calls.switchLine, ['L4']);

  // 3. #corridor-timeline-container wheel scrolling
  const vertWheel = timelineContainer.dispatchEvent('wheel', {
    target: timelineStep,
    deltaY: 50,
    deltaX: 10
  });
  assert.equal(vertWheel.defaultPrevented, true);
  assert.equal(timelineTrack.scrollLeft, 160);

  const horizWheel = timelineContainer.dispatchEvent('wheel', {
    target: timelineStep,
    deltaY: 5,
    deltaX: 40
  });
  assert.equal(horizWheel.defaultPrevented, false, 'horizontal-dominant wheel is not hijacked');
  assert.equal(timelineTrack.scrollLeft, 160);

  // 4. #corridor-timeline-container drag-to-scroll: button ignored, short drag (< 4px) vs long drag (> 4px) + 60ms reset
  timelineContainer.dispatchEvent('mousedown', { target: timelineInnerBtn, pageX: 200 });
  assert.equal(timelineTrack.classList.contains('is-dragging'), false, 'mousedown on button does not start drag');

  // Short drag (dx = 3 <= 4): updates scrollLeft, does NOT suppress step click
  timelineContainer.dispatchEvent('mousedown', { target: timelineStep, pageX: 200 });
  assert.equal(timelineTrack.classList.contains('is-dragging'), true);
  const shortMove = sandbox.dispatchWindowEvent('mousemove', { pageX: 203 });
  assert.equal(shortMove.defaultPrevented, false);
  assert.equal(app._timelineDragged, false);
  assert.equal(timelineTrack.scrollLeft, 157);
  sandbox.dispatchWindowEvent('mouseup', {});
  assert.equal(timelineTrack.classList.contains('is-dragging'), false);
  assert.equal(sandbox.windowListenerCount('mousemove'), 0);
  assert.equal(sandbox.windowListenerCount('mouseup'), 0);

  document.dispatchEvent('click', { target: timelineStep });
  assert.deepEqual(calls.setTargetStop, ['S42'], 'short drag (< 4px) does not suppress step click');

  // Long drag (dx = 20 > 4): sets _timelineDragged, suppresses step click until 60ms timer resets it
  calls.setTargetStop.length = 0;
  timelineContainer.dispatchEvent('mousedown', { target: timelineStep, pageX: 300 });
  const longMove = sandbox.dispatchWindowEvent('mousemove', { pageX: 320 });
  assert.equal(longMove.defaultPrevented, true);
  assert.equal(app._timelineDragged, true);
  assert.equal(timelineTrack.scrollLeft, 137);
  sandbox.dispatchWindowEvent('mouseup', {});
  assert.equal(app._timelineDragged, true, 'remains true until 60ms reset timer fires');

  document.dispatchEvent('click', { target: timelineStep });
  assert.deepEqual(calls.setTargetStop, [], 'click suppressed while _timelineDragged is true');

  timers.advanceTimers(59);
  assert.equal(app._timelineDragged, true);
  timers.advanceTimers(1);
  assert.equal(app._timelineDragged, false, '60ms timer resets _timelineDragged');

  document.dispatchEvent('click', { target: timelineStep });
  assert.deepEqual(calls.setTargetStop, ['S42'], 'step click works after 60ms reset');

  // Scroll event updates scroll buttons
  timelineContainer.dispatchEvent('scroll', { target: timelineStep });
  assert.deepEqual(calls.updateTimelineScrollButtons, [timelineTrack]);

  // 5. #direction-toggle-group delegation
  dirGroup.dispatchEvent('click', { target: dirBtn1 });
  assert.deepEqual(calls.switchDirection, [], 'clicking active direction is a no-op');
  dirGroup.dispatchEvent('click', { target: dirBtn2 });
  assert.deepEqual(calls.switchDirection, ['2']);

  // 6. Global click delegation: timeline scroll arrows, dir view buttons, dir jump, departure items
  document.dispatchEvent('click', { target: scrollLeftBtn });
  document.dispatchEvent('click', { target: scrollRightBtn });
  assert.deepEqual(timelineTrack.scrollByCalls, [
    { left: -260, behavior: 'smooth' },
    { left: 260, behavior: 'smooth' }
  ]);

  app.activeDirection = '1';
  calls.switchDirection.length = 0;
  document.dispatchEvent('click', { target: delegatedDirBtn });
  assert.deepEqual(calls.switchDirection, ['2']);

  document.dispatchEvent('click', { target: jumpBtn });
  assert.deepEqual(jumpTarget.scrollIntoViewCalls, [{ behavior: 'smooth', block: 'start' }]);

  document.dispatchEvent('click', { target: depItemValid });
  document.dispatchEvent('click', { target: depItemNoCoords });
  assert.deepEqual(calls.focusBusOnMap, [
    { vId: 'BUS9', coords: { lat: 41.541, lon: 2.442 }, stopSeq: 5, stopId: 'S5', depIdx: 2 },
    { vId: 'BUS10', coords: null, stopSeq: null, stopId: 'S6', depIdx: 0 }
  ]);

  // Keyboard activation on departure card (Enter triggers click, ignored inside nested button)
  let depClicked = 0;
  depItemValid.click = () => { depClicked += 1; };
  document.dispatchEvent('keydown', { key: 'Enter', target: depInnerButton });
  assert.equal(depClicked, 0, 'keydown inside interactive button does not double-activate');
  const enterEv = document.dispatchEvent('keydown', { key: 'Enter', target: depItemValid });
  assert.equal(enterEv.defaultPrevented, true);
  assert.equal(depClicked, 1);

  // 7. #stops-list-scroll and #stops-schematic-scroll delegation
  stopsList.dispatchEvent('click', { target: stopRowDirBtn });
  assert.deepEqual(calls.inspectStop, [], 'skips direction action button inside stop row');
  stopsList.dispatchEvent('click', { target: stopRow });
  assert.deepEqual(calls.inspectStop, [{ id: 'S77', name: 'Mataró Parc', dirId: '1' }]);

  calls.focusBusOnMap.length = 0;
  calls.inspectStop.length = 0;
  schematicScroll.dispatchEvent('click', { target: shareBtn });
  assert.deepEqual(calls.shareLiveBus, ['V55']);
  schematicScroll.dispatchEvent('click', { target: busChip });
  assert.deepEqual(calls.focusBusOnMap, [{ vId: 'V55', coords: { lat: 41.55, lon: 2.45 }, stopSeq: undefined, stopId: undefined, depIdx: undefined }]);
  schematicScroll.dispatchEvent('click', { target: stationNode });
  assert.deepEqual(calls.inspectStop, [{ id: 'S88', name: 'Estació', dirId: '1' }]);

  // 8. #stop-search-input filtering, Escape clearing, and #btn-clear-stop-search in both modes
  app.stopsViewMode = 'schematic';
  searchInput.value = '  Plaça  ';
  searchInput.dispatchEvent('input', { target: searchInput });
  assert.deepEqual(calls.filterSchematicStops, ['plaça']);

  searchInput.dispatchEvent('keydown', { key: 'Escape', target: searchInput });
  assert.equal(searchInput.value, '');
  assert.deepEqual(calls.filterSchematicStops, ['plaça', '']);

  app.stopsViewMode = 'list';
  searchInput.value = '  Hospital ';
  searchInput.dispatchEvent('input', { target: searchInput });
  assert.deepEqual(calls.filterListStops, ['hospital']);

  searchInput.focused = false;
  clearSearchBtn.click();
  assert.equal(searchInput.value, '');
  assert.equal(searchInput.focused, true);
  assert.deepEqual(calls.filterListStops, ['hospital', '']);

  // 9. #btn-line-schedule (compact vs expanded) and #header-logo-group
  btnLineSchedule.click();
  assert.equal(calls.loadLineSchedule, 1);
  assert.deepEqual(lineScheduleCard.scrollIntoViewCalls, [{ behavior: 'smooth', block: 'start' }]);

  explorerGrid.classList.add('expanded-width');
  btnLineSchedule.click();
  assert.deepEqual(calls.setStopsViewMode, ['schedule']);
  assert.deepEqual(stopsBrowserCard.scrollIntoViewCalls, [{ behavior: 'smooth', block: 'start' }]);

  headerLogo.click();
  headerLogo.dispatchEvent('keydown', { key: 'Enter', target: headerLogo });
  assert.equal(calls.navigateToLanding, 2);
}

function testTelemetryToggleHandlesStorageGetError() {
  const { app, body } = createHarness({ storageOpts: { throwOnGet: true } });
  const telemetryToggle = createFakeElement('button', { id: 'telemetry-toggle' });
  const telemetryBody = createFakeElement('div', { id: 'telemetry-body' });
  body.appendChild(telemetryToggle);
  body.appendChild(telemetryBody);

  Object.assign(app, {
    setupPageVisibility() {},
    setupGlobalSearch() {},
    setupLinePicker() {},
    setupMapResizeControls() {},
    setupWorkspaceCardOrder() {},
    setupDisruptionsModal() {},
    setupTrafficEvents() {},
    setupProximityAlarmEvents() {}
  });

  app.setupEventListeners();
  assert.equal(telemetryToggle.getAttribute('aria-expanded'), 'false', 'defaults collapsed when localStorage.getItem throws');
  assert.equal(telemetryBody.hidden, true);
}

const tests = [
  ['schedule placement and container toggling', testSchedulePlacementAndContainerToggling],
  ['renderLineSchedule interactive tabs, headway, selectors, next chip, and notices', testRenderLineScheduleInteractiveAndEdgeCases],
  ['showToast creation, HTML escaping, announcements, close, and timers', testShowToastLifecycleAndEscaping],
  ['processPendingSharedFocus direction, bus, stop, and search handoff', testProcessPendingSharedFocusBranches],
  ['setupEventListeners telemetry, timeline drag/wheel, delegation, and stop search', testSetupEventListenersInteractions],
  ['setupEventListeners handles localStorage.getItem error on telemetry toggle', testTelemetryToggleHandlesStorageGetError]
];

for (const [name, fn] of tests) {
  fn();
  console.log(`PASS ${name}`);
}

console.log(`OK (${tests.length} main-screen focus, schedule, and listener checks passed)`);
