'use strict';

/**
 * test/helpers/plannerDomHarness.cjs
 *
 * Reusable offline DOM + VM harness for /plan.html tests.
 * Builds the planner element tree, provides bubbling DOM events, selectors,
 * dataset/classList/geometry/pointer-capture support, in-memory localStorage,
 * a deterministic Date clock, and controllable fake timers, then loads the
 * planner modules through test/helpers/frontendLoader.cjs.
 */

const vm = require('node:vm');
const fl = require('./frontendLoader.cjs');

function camelToDataAttr(key) {
  return 'data-' + String(key).replace(/[A-Z]/g, ch => `-${ch.toLowerCase()}`);
}

function dataAttrToCamel(attr) {
  return attr.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
}

function parseSimpleSelector(selector) {
  const s = selector.trim();
  if (!s) return null;
  let rest = s;
  let tag = null;
  let id = null;
  const classes = [];
  const attrs = [];

  const tagMatch = rest.match(/^[a-zA-Z][a-zA-Z0-9-]*/);
  if (tagMatch) {
    tag = tagMatch[0].toUpperCase();
    rest = rest.slice(tagMatch[0].length);
  }

  while (rest.length > 0) {
    if (rest[0] === '#') {
      const m = rest.match(/^#([a-zA-Z0-9_-]+)/);
      if (!m) break;
      id = m[1];
      rest = rest.slice(m[0].length);
    } else if (rest[0] === '.') {
      const m = rest.match(/^\.([a-zA-Z0-9_-]+)/);
      if (!m) break;
      classes.push(m[1]);
      rest = rest.slice(m[0].length);
    } else if (rest[0] === '[') {
      const m = rest.match(/^\[([a-zA-Z0-9_-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]*)))?\]/);
      if (!m) break;
      const val = m[2] !== undefined ? m[2] : (m[3] !== undefined ? m[3] : m[4]);
      attrs.push({ name: m[1], value: val });
      rest = rest.slice(m[0].length);
    } else {
      break;
    }
  }

  return { tag, id, classes, attrs };
}

function matchesSingleSelector(el, selector) {
  const parsed = parseSimpleSelector(selector);
  if (!parsed) return false;
  if (parsed.tag && el.tagName !== parsed.tag) return false;
  if (parsed.id && el.id !== parsed.id) return false;
  for (const cls of parsed.classes) {
    if (!el.classList.contains(cls)) return false;
  }
  for (const a of parsed.attrs) {
    if (a.name === 'hidden') {
      if (!el.hidden && !el.hasAttribute('hidden')) return false;
      continue;
    }
    if (a.name === 'inert') {
      if (!el.inert && !el.hasAttribute('inert')) return false;
      continue;
    }
    if (!el.hasAttribute(a.name)) return false;
    if (a.value !== undefined && el.getAttribute(a.name) !== a.value) return false;
  }
  return true;
}

function matchesSelector(el, selectorList) {
  if (!el || typeof selectorList !== 'string') return false;
  const parts = selectorList.split(',');
  for (const part of parts) {
    if (matchesSingleSelector(el, part)) return true;
  }
  return false;
}

function createFakeTimers() {
  let now = 0;
  let nextId = 1;
  const timers = new Map();

  function setTimeoutFn(fn, delay = 0, ...args) {
    const id = nextId++;
    const ms = Math.max(0, Number(delay) || 0);
    timers.set(id, { id, fn, args, runAt: now + ms });
    return id;
  }

  function clearTimeoutFn(id) {
    timers.delete(id);
  }

  function advanceTimersByTime(ms) {
    const target = now + Math.max(0, Number(ms) || 0);
    while (true) {
      let next = null;
      for (const entry of timers.values()) {
        if (entry.runAt <= target) {
          if (!next || entry.runAt < next.runAt || (entry.runAt === next.runAt && entry.id < next.id)) {
            next = entry;
          }
        }
      }
      if (!next) break;
      timers.delete(next.id);
      now = next.runAt;
      if (typeof next.fn === 'function') {
        next.fn(...next.args);
      }
    }
    now = target;
  }

  function runAllTimers() {
    let guard = 0;
    while (timers.size > 0 && guard < 1000) {
      guard++;
      let next = null;
      for (const entry of timers.values()) {
        if (!next || entry.runAt < next.runAt || (entry.runAt === next.runAt && entry.id < next.id)) {
          next = entry;
        }
      }
      if (!next) break;
      timers.delete(next.id);
      now = next.runAt;
      if (typeof next.fn === 'function') {
        next.fn(...next.args);
      }
    }
  }

  return {
    setTimeout: setTimeoutFn,
    clearTimeout: clearTimeoutFn,
    advanceTimersByTime,
    runAllTimers,
    getPendingTimerCount: () => timers.size,
    getElapsedMs: () => now
  };
}

function createFixedDateClass(initialNowMs) {
  const RealDate = Date;
  let currentNowMs = initialNowMs;

  class FixedDate extends RealDate {
    constructor(...args) {
      if (args.length === 0) {
        super(currentNowMs);
      } else {
        super(...args);
      }
    }
    static now() {
      return currentNowMs;
    }
    static parse(str) {
      return RealDate.parse(str);
    }
    static UTC(...args) {
      return RealDate.UTC(...args);
    }
  }

  return {
    FixedDate,
    setNowMs(ms) { currentNowMs = ms; },
    getNowMs() { return currentNowMs; }
  };
}

function createLocalStorage(initial = {}) {
  const store = new Map(Object.entries(initial).map(([k, v]) => [String(k), String(v)]));
  return {
    getItem(key) {
      return store.has(String(key)) ? store.get(String(key)) : null;
    },
    setItem(key, val) {
      store.set(String(key), String(val));
    },
    removeItem(key) {
      store.delete(String(key));
    },
    clear() {
      store.clear();
    },
    get length() {
      return store.size;
    },
    _dump() {
      return Object.fromEntries(store.entries());
    }
  };
}

function createPlannerDomHarness(options = {}) {
  const nowMs = options.nowMs !== undefined
    ? options.nowMs
    : new Date(2026, 4, 15, 9, 7, 0).getTime();

  const clock = createFixedDateClass(nowMs);
  const timers = createFakeTimers();
  const localStorage = createLocalStorage(options.initialStorage || {});
  const byId = new Map();
  const docListeners = new Map();
  const winListeners = new Map();
  const consoleErrors = [];
  let activeElement = null;
  let docHidden = Boolean(options.documentHidden);

  function addListener(map, type, fn) {
    if (!map.has(type)) map.set(type, []);
    map.get(type).push(fn);
  }

  function removeListener(map, type, fn) {
    const list = map.get(type);
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx !== -1) list.splice(idx, 1);
  }

  function makeEvent(type, init = {}) {
    let defaultPrevented = Boolean(init.defaultPrevented);
    let propagationStopped = false;
    const ev = {
      type,
      bubbles: init.bubbles !== undefined ? Boolean(init.bubbles) : type !== 'scroll',
      target: init.target || null,
      currentTarget: null,
      key: init.key,
      clientY: init.clientY,
      clientX: init.clientX,
      button: init.button,
      pointerId: init.pointerId !== undefined ? init.pointerId : 1,
      get defaultPrevented() { return defaultPrevented; },
      get propagationStopped() { return propagationStopped; },
      preventDefault() { defaultPrevented = true; },
      stopPropagation() { propagationStopped = true; }
    };
    for (const [k, v] of Object.entries(init)) {
      if (!(k in ev) && k !== 'defaultPrevented') {
        ev[k] = v;
      }
    }
    return ev;
  }

  function createElement(tagName, opts = {}) {
    const attrs = new Map();
    const classes = new Set(opts.classes || []);
    const listeners = new Map();
    const children = [];
    const style = Object.assign({ display: '', transition: '', height: '', opacity: '' }, opts.style || {});
    let rect = Object.assign({ top: 0, left: 0, width: 320, height: 0 }, opts.rect || {});
    let elId = opts.id || '';

    if (opts.attrs) {
      for (const [k, v] of Object.entries(opts.attrs)) {
        attrs.set(k, String(v));
      }
    }
    if (opts.dataset) {
      for (const [k, v] of Object.entries(opts.dataset)) {
        if (v !== undefined) attrs.set(camelToDataAttr(k), String(v));
      }
    }

    const dataset = new Proxy({}, {
      get(_target, prop) {
        if (typeof prop !== 'string') return undefined;
        const attrName = camelToDataAttr(prop);
        return attrs.has(attrName) ? attrs.get(attrName) : undefined;
      },
      set(_target, prop, value) {
        if (typeof prop !== 'string') return false;
        attrs.set(camelToDataAttr(prop), String(value));
        return true;
      },
      deleteProperty(_target, prop) {
        if (typeof prop !== 'string') return false;
        attrs.delete(camelToDataAttr(prop));
        return true;
      },
      has(_target, prop) {
        if (typeof prop !== 'string') return false;
        return attrs.has(camelToDataAttr(prop));
      },
      ownKeys() {
        const keys = [];
        for (const k of attrs.keys()) {
          if (k.startsWith('data-')) keys.push(dataAttrToCamel(k));
        }
        return keys;
      },
      getOwnPropertyDescriptor(_target, prop) {
        if (typeof prop !== 'string') return undefined;
        const attrName = camelToDataAttr(prop);
        if (!attrs.has(attrName)) return undefined;
        return { configurable: true, enumerable: true, value: attrs.get(attrName) };
      }
    });

    const classList = {
      add(...cls) { for (const c of cls) if (c) classes.add(c); },
      remove(...cls) { for (const c of cls) classes.delete(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (classes.has(c)) { classes.delete(c); return false; }
          classes.add(c);
          return true;
        }
        if (force) classes.add(c);
        else classes.delete(c);
        return Boolean(force);
      },
      contains(c) { return classes.has(c); }
    };

    const el = {
      tagName: String(tagName || 'div').toUpperCase(),
      get id() { return elId; },
      set id(val) {
        if (elId && byId.get(elId) === el) byId.delete(elId);
        elId = String(val || '');
        if (elId) byId.set(elId, el);
      },
      get className() { return Array.from(classes).join(' '); },
      set className(val) {
        classes.clear();
        for (const c of String(val || '').split(/\s+/).filter(Boolean)) classes.add(c);
      },
      classList,
      dataset,
      style,
      children,
      parentElement: null,
      value: opts.value !== undefined ? String(opts.value) : '',
      textContent: opts.textContent !== undefined ? String(opts.textContent) : '',
      innerHTML: opts.innerHTML !== undefined ? String(opts.innerHTML) : '',
      hidden: Boolean(opts.hidden),
      disabled: Boolean(opts.disabled),
      inert: Boolean(opts.inert),
      scrollTop: Number(opts.scrollTop) || 0,
      isConnected: true,
      focusCount: 0,
      capturedPointers: [],
      scrollIntoViewCalls: [],
      appendChild(child) {
        if (child.parentElement) {
          const prevIdx = child.parentElement.children.indexOf(child);
          if (prevIdx !== -1) child.parentElement.children.splice(prevIdx, 1);
        }
        child.parentElement = el;
        children.push(child);
        if (child.id) byId.set(child.id, child);
        return child;
      },
      removeChild(child) {
        const idx = children.indexOf(child);
        if (idx !== -1) {
          children.splice(idx, 1);
          child.parentElement = null;
          if (child.id && byId.get(child.id) === child) byId.delete(child.id);
        }
        return child;
      },
      remove() {
        if (el.parentElement) el.parentElement.removeChild(el);
        else if (elId && byId.get(elId) === el) byId.delete(elId);
      },
      setAttribute(k, v) {
        attrs.set(String(k), String(v));
        if (k === 'id') el.id = String(v);
        if (k === 'hidden') el.hidden = true;
      },
      getAttribute(k) {
        return attrs.has(String(k)) ? attrs.get(String(k)) : null;
      },
      hasAttribute(k) {
        return attrs.has(String(k));
      },
      removeAttribute(k) {
        attrs.delete(String(k));
        if (k === 'hidden') el.hidden = false;
      },
      matches(selector) {
        return matchesSelector(el, selector);
      },
      closest(selector) {
        let cur = el;
        while (cur) {
          if (matchesSelector(cur, selector)) return cur;
          cur = cur.parentElement;
        }
        return null;
      },
      contains(target) {
        if (target === el) return true;
        return children.some(c => c.contains(target));
      },
      querySelectorAll(selector) {
        const out = [];
        const walk = (node) => {
          for (const child of node.children) {
            if (matchesSelector(child, selector)) out.push(child);
            walk(child);
          }
        };
        walk(el);
        return out;
      },
      querySelector(selector) {
        return el.querySelectorAll(selector)[0] || null;
      },
      addEventListener(type, fn) {
        addListener(listeners, type, fn);
      },
      removeEventListener(type, fn) {
        removeListener(listeners, type, fn);
      },
      dispatchEvent(rawEvent) {
        const ev = typeof rawEvent === 'string'
          ? makeEvent(rawEvent, { target: el })
          : rawEvent;
        if (!ev.target) ev.target = el;

        let cur = el;
        while (cur) {
          ev.currentTarget = cur;
          const list = cur._listeners.get(ev.type) || [];
          for (const fn of list.slice()) {
            fn.call(cur, ev);
          }
          if (ev.propagationStopped || !ev.bubbles) return !ev.defaultPrevented;
          cur = cur.parentElement;
        }

        if (ev.bubbles && !ev.propagationStopped) {
          ev.currentTarget = documentObj;
          for (const fn of (docListeners.get(ev.type) || []).slice()) {
            fn.call(documentObj, ev);
          }
        }
        if (ev.bubbles && !ev.propagationStopped) {
          ev.currentTarget = windowObj;
          for (const fn of (winListeners.get(ev.type) || []).slice()) {
            fn.call(windowObj, ev);
          }
        }
        return !ev.defaultPrevented;
      },
      focus() {
        el.focusCount++;
        activeElement = el;
      },
      getBoundingClientRect() {
        return { ...rect };
      },
      setRect(nextRect) {
        rect = Object.assign({}, rect, nextRect);
      },
      setPointerCapture(pointerId) {
        el.capturedPointers.push(pointerId);
      },
      scrollIntoView(scrollOpts) {
        el.scrollIntoViewCalls.push(scrollOpts ? { ...scrollOpts } : scrollOpts);
      },
      _listeners: listeners
    };

    if (elId) byId.set(elId, el);
    return el;
  }

  // Build /plan.html element tree
  const documentElement = createElement('html', { attrs: { lang: 'ca', 'data-theme': 'dark' } });
  const body = createElement('body', { classes: ['planner-page-body'] });
  documentElement.appendChild(body);

  const header = createElement('header', { classes: ['app-header', 'plan-header'] });
  const btnTheme = createElement('button', { id: 'btn-page-theme-toggle', classes: ['btn-theme-toggle'] });
  header.appendChild(btnTheme);
  body.appendChild(header);

  const main = createElement('main', { id: 'main-content', classes: ['plan-main-container'], rect: { width: 390, height: 800 } });
  body.appendChild(main);

  // Sidebar & mobile sheet bar
  const sidebar = createElement('aside', {
    id: 'plan-sidebar',
    classes: ['plan-sidebar', 'sheet-split'],
    rect: { width: 390, height: 400 }
  });
  main.appendChild(sidebar);

  const sheetBar = createElement('div', { id: 'plan-sheet-bar', classes: ['plan-sheet-bar'] });
  const dragPill = createElement('div', { id: 'sheet-drag-pill', classes: ['sheet-drag-pill'] });
  const sheetToggles = createElement('div', { classes: ['sheet-view-toggles'] });
  const btnSheetMap = createElement('button', { id: 'btn-sheet-map', classes: ['sheet-toggle-btn'] });
  const btnSheetSplit = createElement('button', { id: 'btn-sheet-split', classes: ['sheet-toggle-btn', 'active'] });
  const btnSheetRoutes = createElement('button', { id: 'btn-sheet-routes', classes: ['sheet-toggle-btn'] });
  const labelSheetRoutes = createElement('span', { id: 'label-sheet-routes', textContent: 'Rutes' });
  btnSheetRoutes.appendChild(labelSheetRoutes);
  sheetToggles.appendChild(btnSheetMap);
  sheetToggles.appendChild(btnSheetSplit);
  sheetToggles.appendChild(btnSheetRoutes);
  sheetBar.appendChild(dragPill);
  sheetBar.appendChild(sheetToggles);
  sidebar.appendChild(sheetBar);

  // Search box
  const searchBox = createElement('div', { id: 'plan-search-box', classes: ['plan-search-box'] });
  sidebar.appendChild(searchBox);

  const tripSummary = createElement('div', { id: 'plan-trip-summary', classes: ['plan-trip-summary', 'u-hidden'], style: { display: 'none' } });
  const btnExpandSearch = createElement('button', { id: 'btn-expand-search', classes: ['trip-summary-content'] });
  const btnTripEdit = createElement('button', { id: 'btn-trip-edit', classes: ['btn-trip-edit'] });
  tripSummary.appendChild(btnExpandSearch);
  tripSummary.appendChild(btnTripEdit);
  searchBox.appendChild(tripSummary);

  const searchForm = createElement('div', { id: 'plan-search-form', classes: ['plan-search-form'], style: { display: 'block' } });
  searchBox.appendChild(searchForm);

  const originInput = createElement('input', { id: 'page-planner-origin', classes: ['planner-input'] });
  const originDropdown = createElement('div', { id: 'page-planner-origin-dropdown', classes: ['planner-dropdown'] });
  const originError = createElement('p', { id: 'page-planner-origin-error', classes: ['planner-field-error'], hidden: true });
  const gpsBtn = createElement('button', { id: 'btn-page-planner-gps', classes: ['btn-planner-gps'] });
  const pickOriginBtn = createElement('button', { id: 'btn-page-planner-pick-origin', classes: ['btn-planner-map-pick'] });
  searchForm.appendChild(originInput);
  searchForm.appendChild(originDropdown);
  searchForm.appendChild(originError);
  searchForm.appendChild(gpsBtn);
  searchForm.appendChild(pickOriginBtn);

  const swapBtn = createElement('button', { id: 'btn-page-planner-swap', classes: ['btn-planner-swap'] });
  searchForm.appendChild(swapBtn);

  const destInput = createElement('input', { id: 'page-planner-dest', classes: ['planner-input'] });
  const destDropdown = createElement('div', { id: 'page-planner-dest-dropdown', classes: ['planner-dropdown'] });
  const destError = createElement('p', { id: 'page-planner-dest-error', classes: ['planner-field-error'], hidden: true });
  const pickDestBtn = createElement('button', { id: 'btn-page-planner-pick-dest', classes: ['btn-planner-map-pick'] });
  searchForm.appendChild(destInput);
  searchForm.appendChild(destDropdown);
  searchForm.appendChild(destError);
  searchForm.appendChild(pickDestBtn);

  // Presets container with synthetic preset chips
  const presetsContainer = createElement('div', { classes: ['plan-presets'] });
  const presetChipStation = createElement('button', {
    id: 'preset-chip-station',
    classes: ['plan-preset-chip'],
    attrs: { 'data-stop': 'Estació Central' }
  });
  const presetChipStationLabel = createElement('span', { textContent: 'Estació Central' });
  presetChipStation.appendChild(presetChipStationLabel);
  const presetChipHospital = createElement('button', {
    id: 'preset-chip-hospital',
    classes: ['plan-preset-chip'],
    attrs: { 'data-stop': 'Hospital Comarcal' }
  });
  presetsContainer.appendChild(presetChipStation);
  presetsContainer.appendChild(presetChipHospital);
  searchForm.appendChild(presetsContainer);

  // Preferences pills
  const prefsGroup = createElement('div', { id: 'planner-prefs-group', classes: ['planner-prefs-pills'] });
  const prefFastest = createElement('button', { id: 'pref-fastest', classes: ['plan-pref-pill', 'active'], dataset: { pref: 'fastest' } });
  const prefLeastWalk = createElement('button', { id: 'pref-least-walk', classes: ['plan-pref-pill'], dataset: { pref: 'least_walking' } });
  const prefLeastWalkLabel = createElement('span', { textContent: 'Menys caminar' });
  prefLeastWalk.appendChild(prefLeastWalkLabel);
  const prefDirect = createElement('button', { id: 'pref-direct', classes: ['plan-pref-pill'], dataset: { pref: 'direct_only' } });
  const prefDefaultFallback = createElement('button', { id: 'pref-fallback', classes: ['plan-pref-pill'] });
  prefsGroup.appendChild(prefFastest);
  prefsGroup.appendChild(prefLeastWalk);
  prefsGroup.appendChild(prefDirect);
  prefsGroup.appendChild(prefDefaultFallback);
  searchForm.appendChild(prefsGroup);

  const searchBtn = createElement('button', { id: 'btn-page-planner-search', classes: ['btn-planner-search'] });
  searchForm.appendChild(searchBtn);

  // Secondary options toggle & panel
  const toggleSecondaryBtn = createElement('button', {
    id: 'btn-toggle-secondary-options',
    classes: ['btn-toggle-secondary-options'],
    attrs: { 'aria-expanded': 'false' }
  });
  const labelSecondaryToggle = createElement('span', { id: 'label-secondary-toggle', textContent: 'Més opcions' });
  toggleSecondaryBtn.appendChild(labelSecondaryToggle);
  searchForm.appendChild(toggleSecondaryBtn);

  const secondaryOptions = createElement('div', {
    id: 'planner-secondary-options',
    classes: ['planner-secondary-options', 'is-collapsed']
  });
  searchForm.appendChild(secondaryOptions);

  // Departure time tabs & inputs
  const timeTabs = createElement('div', { id: 'planner-time-tabs', classes: ['planner-time-tabs'] });
  const btnTimeNow = createElement('button', { id: 'btn-time-now', classes: ['plan-time-tab', 'active'], dataset: { timeMode: 'now' } });
  const btnTimeFuture = createElement('button', { id: 'btn-time-future', classes: ['plan-time-tab'], dataset: { timeMode: 'future' } });
  const btnTimeFutureLabel = createElement('span', { textContent: 'Sortir a les...' });
  btnTimeFuture.appendChild(btnTimeFutureLabel);
  const btnTimeFallback = createElement('button', { id: 'btn-time-fallback', classes: ['plan-time-tab'] });
  timeTabs.appendChild(btnTimeNow);
  timeTabs.appendChild(btnTimeFuture);
  timeTabs.appendChild(btnTimeFallback);
  secondaryOptions.appendChild(timeTabs);

  const timeInputs = createElement('div', { id: 'planner-time-inputs', classes: ['planner-time-inputs'], style: { display: 'none' } });
  const timeInputVal = createElement('input', { id: 'plan-time-val', value: options.initialTimeVal || '' });
  const dateInputVal = createElement('input', { id: 'plan-date-val', value: options.initialDateVal || '' });
  timeInputs.appendChild(timeInputVal);
  timeInputs.appendChild(dateInputVal);
  secondaryOptions.appendChild(timeInputs);

  const journeyLibrary = createElement('section', { id: 'journey-library', classes: ['journey-library-card'] });
  secondaryOptions.appendChild(journeyLibrary);

  // Results area & scroll hint
  const resultsWrapper = createElement('div', { classes: ['plan-results-wrapper'] });
  const resultsArea = createElement('div', { id: 'page-planner-results', classes: ['plan-results-area'] });
  const scrollHint = createElement('div', { id: 'plan-scroll-hint', classes: ['plan-scroll-hint'], style: { opacity: '1' } });
  resultsWrapper.appendChild(resultsArea);
  resultsWrapper.appendChild(scrollHint);
  sidebar.appendChild(resultsWrapper);

  // Map area & banners
  const mapSection = createElement('section', { classes: ['plan-map-view'] });
  const mapDiv = createElement('div', { id: 'plan-map' });
  const mapPickBanner = createElement('div', { id: 'plan-map-pick-banner', classes: ['plan-map-pick-banner'], hidden: true });
  const mapPickText = createElement('span', { id: 'plan-map-pick-text', textContent: '' });
  const pickCancelBtn = createElement('button', { id: 'btn-plan-map-pick-cancel', classes: ['plan-map-pick-cancel'] });
  mapPickBanner.appendChild(mapPickText);
  mapPickBanner.appendChild(pickCancelBtn);
  const floatingRoutesBtn = createElement('button', { id: 'btn-floating-routes', classes: ['btn-floating-routes'] });
  mapSection.appendChild(mapDiv);
  mapSection.appendChild(mapPickBanner);
  mapSection.appendChild(floatingRoutesBtn);
  main.appendChild(mapSection);

  // Guided navigation modal
  const guideModal = createElement('div', { id: 'nav-guide-modal', classes: ['nav-guide-backdrop'] });
  const guideSheet = createElement('div', { classes: ['nav-guide-sheet'] });
  const btnCloseGuide = createElement('button', { id: 'btn-close-nav-guide', classes: ['nav-guide-close-btn'] });
  const btnNavPrev = createElement('button', { id: 'btn-nav-prev', classes: ['btn-nav-step'] });
  const btnNavNext = createElement('button', { id: 'btn-nav-next', classes: ['btn-nav-step', 'primary'] });
  guideSheet.appendChild(btnCloseGuide);
  guideSheet.appendChild(btnNavPrev);
  guideSheet.appendChild(btnNavNext);
  guideModal.appendChild(guideSheet);
  body.appendChild(guideModal);

  const documentObj = {
    documentElement,
    body,
    get activeElement() { return activeElement; },
    set activeElement(el) { activeElement = el; },
    get hidden() { return docHidden; },
    set hidden(val) { docHidden = Boolean(val); },
    getElementById(id) {
      return byId.get(String(id)) || null;
    },
    querySelector(sel) {
      return documentElement.querySelector(sel);
    },
    querySelectorAll(sel) {
      return documentElement.querySelectorAll(sel);
    },
    createElement(tag) {
      return createElement(tag);
    },
    addEventListener(type, fn) {
      addListener(docListeners, type, fn);
    },
    removeEventListener(type, fn) {
      removeListener(docListeners, type, fn);
    },
    dispatchEvent(rawEvent) {
      const ev = typeof rawEvent === 'string'
        ? makeEvent(rawEvent, { target: documentObj })
        : rawEvent;
      if (!ev.target) ev.target = documentObj;
      ev.currentTarget = documentObj;
      for (const fn of (docListeners.get(ev.type) || []).slice()) {
        fn.call(documentObj, ev);
      }
      return !ev.defaultPrevented;
    }
  };

  let modalOpen = Boolean(options.modalOpen);

  const defaultTransitUtils = {
    esc: (s) => String(s ?? ''),
    attachCombobox: () => ({ open() {}, close() {} }),
    ModalFocusManager: {
      isOpen: () => modalOpen
    }
  };

  const i18n = options.i18n || {
    lang: 'ca',
    t(key, vars) {
      if (!vars) return `t:${key}`;
      const pairs = Object.entries(vars).map(([k, v]) => `${k}=${v}`).join(',');
      return `t:${key}(${pairs})`;
    }
  };

  const journeyControlInstances = [];
  const DefaultJourneyControls = options.JourneyControls || class MockJourneyControls {
    constructor(app) {
      this.app = app;
      this.renderCalls = 0;
      journeyControlInstances.push(this);
    }
    render() {
      this.renderCalls++;
    }
  };

  const mapInstances = [];
  const DefaultTransitMap = options.TransitMap || class MockTransitMap {
    constructor(elementId) {
      this.elementId = elementId;
      this.themeCalls = [];
      this.renderedItineraries = [];
      this.invalidateSizeCalls = 0;
      this._mapHandlers = new Map();
      this.map = {
        on: (ev, fn) => {
          if (!this._mapHandlers.has(ev)) this._mapHandlers.set(ev, []);
          this._mapHandlers.get(ev).push(fn);
        },
        emit: (ev, payload) => {
          for (const fn of (this._mapHandlers.get(ev) || [])) fn(payload);
        },
        invalidateSize: () => {
          this.invalidateSizeCalls++;
        }
      };
      mapInstances.push(this);
    }
    setTheme(theme) {
      this.themeCalls.push(theme);
    }
    renderItinerary(it, opts) {
      this.renderedItineraries.push({ it, opts: opts ? { ...opts } : opts });
    }
  };

  const pwaInitCalls = [];
  const defaultTransitPwa = options.TransitPwa !== undefined
    ? options.TransitPwa
    : { init: () => pwaInitCalls.push(true) };

  const sandbox = {
    innerWidth: options.innerWidth !== undefined ? options.innerWidth : 390,
    innerHeight: options.innerHeight !== undefined ? options.innerHeight : 800,
    location: { search: options.search || '' },
    document: documentObj,
    localStorage,
    ArriboI18n: i18n,
    TransitUtils: options.TransitUtils !== undefined ? options.TransitUtils : defaultTransitUtils,
    JourneyControls: DefaultJourneyControls,
    TransitPwa: defaultTransitPwa,
    TransitMap: DefaultTransitMap,
    Date: clock.FixedDate,
    Intl,
    Math,
    Number,
    String,
    Boolean,
    Array,
    Object,
    JSON,
    Map,
    Set,
    URLSearchParams,
    AbortController,
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    console: {
      log: () => {},
      warn: () => {},
      error: (...args) => consoleErrors.push(args)
    },
    addEventListener(type, fn) {
      addListener(winListeners, type, fn);
    },
    removeEventListener(type, fn) {
      removeListener(winListeners, type, fn);
    },
    dispatchEvent(rawEvent) {
      const ev = typeof rawEvent === 'string'
        ? makeEvent(rawEvent, { target: sandbox })
        : rawEvent;
      if (!ev.target) ev.target = sandbox;
      ev.currentTarget = sandbox;
      for (const fn of (winListeners.get(ev.type) || []).slice()) {
        fn.call(sandbox, ev);
      }
      return !ev.defaultPrevented;
    }
  };
  const windowObj = sandbox;
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  sandbox.self = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.loadPlanner(ctx);

  return {
    ctx,
    window: windowObj,
    document: documentObj,
    localStorage,
    PlannerPageApp: ctx.window.PlannerPageApp,
    createElement,
    makeEvent,
    dispatch(target, type, init = {}) {
      const ev = makeEvent(type, { ...init, target });
      target.dispatchEvent(ev);
      return ev;
    },
    setModalOpen(open) { modalOpen = Boolean(open); },
    setDocumentHidden(hidden) { docHidden = Boolean(hidden); },
    setNowMs: clock.setNowMs,
    getNowMs: clock.getNowMs,
    advanceTimersByTime: timers.advanceTimersByTime,
    runAllTimers: timers.runAllTimers,
    getPendingTimerCount: timers.getPendingTimerCount,
    consoleErrors,
    journeyControlInstances,
    mapInstances,
    pwaInitCalls,
    elements: {
      documentElement,
      body,
      btnTheme,
      main,
      sidebar,
      sheetBar,
      dragPill,
      btnSheetMap,
      btnSheetSplit,
      btnSheetRoutes,
      labelSheetRoutes,
      tripSummary,
      btnExpandSearch,
      btnTripEdit,
      searchForm,
      originInput,
      originDropdown,
      originError,
      gpsBtn,
      pickOriginBtn,
      swapBtn,
      destInput,
      destDropdown,
      destError,
      pickDestBtn,
      presetsContainer,
      presetChipStation,
      presetChipStationLabel,
      presetChipHospital,
      prefsGroup,
      prefFastest,
      prefLeastWalk,
      prefLeastWalkLabel,
      prefDirect,
      prefDefaultFallback,
      searchBtn,
      toggleSecondaryBtn,
      labelSecondaryToggle,
      secondaryOptions,
      timeTabs,
      btnTimeNow,
      btnTimeFuture,
      btnTimeFutureLabel,
      btnTimeFallback,
      timeInputs,
      timeInputVal,
      dateInputVal,
      resultsArea,
      scrollHint,
      mapDiv,
      mapPickBanner,
      mapPickText,
      pickCancelBtn,
      floatingRoutesBtn,
      guideModal,
      guideSheet,
      btnCloseGuide,
      btnNavPrev,
      btnNavNext
    }
  };
}

module.exports = {
  createPlannerDomHarness
};
