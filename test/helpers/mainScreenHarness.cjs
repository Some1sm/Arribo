'use strict';

/**
 * test/helpers/mainScreenHarness.cjs
 *
 * Reusable offline Node `vm` harness for testing main-screen TransitApp
 * modules loaded via `test/helpers/frontendLoader.cjs` (`loadSharedUtils`
 * and `loadMainApp`) with mock DOM elements, controllable `fetch`, and
 * `AbortController`.
 */

const vm = require('node:vm');
const fl = require('./frontendLoader.cjs');

function createDeferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function createAbortError(message = 'The operation was aborted.') {
  return new DOMException(message, 'AbortError');
}

function createClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...classes) {
      for (const c of classes) {
        if (c) set.add(c);
      }
    },
    remove(...classes) {
      for (const c of classes) {
        set.delete(c);
      }
    },
    toggle(c, force) {
      if (force === undefined) {
        if (set.has(c)) set.delete(c);
        else set.add(c);
      } else if (force) {
        set.add(c);
      } else {
        set.delete(c);
      }
      return set.has(c);
    },
    contains(c) {
      return set.has(c);
    },
    toArray() {
      return Array.from(set);
    }
  };
}

function createMockElement(id = '', extra = {}) {
  const listeners = new Map();
  const attrs = new Map();
  const scrollCalls = [];
  let _innerHTML = '';

  const el = {
    id,
    tagName: extra.tagName || 'DIV',
    className: extra.className || '',
    textContent: extra.textContent || '',
    value: extra.value !== undefined ? extra.value : '',
    options: Array.isArray(extra.options) ? extra.options : [],
    href: extra.href || '',
    title: extra.title || '',
    hidden: Boolean(extra.hidden),
    disabled: Boolean(extra.disabled),
    style: { ...(extra.style || {}) },
    dataset: { ...(extra.dataset || {}) },
    classList: createClassList(extra.classes || []),
    scrollCalls,
    get innerHTML() {
      return _innerHTML;
    },
    set innerHTML(val) {
      _innerHTML = String(val ?? '');
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx !== -1) list.splice(idx, 1);
    },
    dispatchEvent(event) {
      const ev = event && typeof event === 'object' ? event : { type: String(event) };
      if (typeof ev.preventDefault !== 'function') {
        ev.preventDefault = () => { ev.defaultPrevented = true; };
      }
      const list = listeners.get(ev.type) || [];
      return list.map((fn) => fn(ev));
    },
    click() {
      const ev = {
        type: 'click',
        defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; }
      };
      return this.dispatchEvent(ev);
    },
    setAttribute(name, value) {
      attrs.set(name, String(value));
    },
    getAttribute(name) {
      return attrs.has(name) ? attrs.get(name) : null;
    },
    removeAttribute(name) {
      attrs.delete(name);
    },
    scrollIntoView(opts) {
      scrollCalls.push(opts || null);
    },
    querySelector() {
      return null;
    },
    querySelectorAll() {
      return [];
    },
    focus() {}
  };

  return el;
}

function defaultI18n() {
  return {
    t(key, vars) {
      if (!vars) return key;
      const serialized = Object.keys(vars)
        .sort()
        .map((k) => `${k}=${vars[k]}`)
        .join(',');
      return `${key}[${serialized}]`;
    }
  };
}

async function flushMicrotasks(rounds = 8) {
  for (let i = 0; i < rounds; i++) {
    await new Promise((resolve) => setImmediate(resolve));
  }
}

function createMainScreenHarness(options = {}) {
  const elements = new Map();
  const warnings = [];
  const errors = [];
  const fetchCalls = [];
  let querySelectorImpl = () => null;
  let fetchImpl = async (url) => {
    throw new Error(`Unexpected offline fetch without handler: ${url}`);
  };

  function getOrCreate(id, extra = {}) {
    if (!elements.has(id)) {
      elements.set(id, createMockElement(id, extra));
    }
    return elements.get(id);
  }

  function getElement(id) {
    return elements.has(id) ? elements.get(id) : null;
  }

  function removeElement(id) {
    elements.delete(id);
  }

  function setQuerySelector(fn) {
    querySelectorImpl = typeof fn === 'function' ? fn : () => null;
  }

  function setFetch(fn) {
    fetchImpl = fn;
  }

  function mockFetch(url, init = {}) {
    const entry = { url: String(url), init };
    fetchCalls.push(entry);
    return fetchImpl(String(url), init);
  }

  const sandboxConsole = {
    log: () => {},
    info: () => {},
    debug: () => {},
    warn: (...args) => warnings.push(args),
    error: (...args) => errors.push(args)
  };

  const sandbox = {
    console: sandboxConsole,
    Date,
    Math,
    Number,
    String,
    Boolean,
    Array,
    Object,
    RegExp,
    Map,
    Set,
    WeakMap,
    Promise,
    JSON,
    URL,
    URLSearchParams,
    AbortController,
    DOMException,
    Intl,
    encodeURIComponent,
    decodeURIComponent,
    isNaN,
    isFinite,
    parseInt,
    parseFloat,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    fetch: mockFetch,
    window: null,
    document: {
      hidden: false,
      documentElement: createMockElement('html'),
      body: createMockElement('body'),
      getElementById(id) {
        return elements.has(id) ? elements.get(id) : null;
      },
      querySelector(sel) {
        return querySelectorImpl(sel);
      },
      querySelectorAll() {
        return [];
      },
      addEventListener() {},
      removeEventListener() {},
      dispatchEvent() { return true; },
      createElement(tag) {
        return createMockElement('', { tagName: String(tag || 'DIV').toUpperCase() });
      }
    },
    navigator: {},
    localStorage: {
      getItem() { return null; },
      setItem() {},
      removeItem() {}
    }
  };

  sandbox.window = {
    ArriboI18n: options.i18n !== undefined ? options.i18n : defaultI18n(),
    TransitStopFeatures: {
      isFavoriteStop(stopId) {
        return Array.isArray(this.favoriteStops) && this.favoriteStops.some((s) => String(s.id ?? s) === String(stopId));
      }
    },
    addEventListener() {},
    removeEventListener() {},
    location: { search: '', pathname: '/', hash: '' },
    history: { replaceState() {} },
    matchMedia() {
      return { matches: false, addEventListener() {}, removeEventListener() {} };
    }
  };
  sandbox.globalThis = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const TransitApp = sandbox.__TransitApp;

  function createApp(overrides = {}) {
    const app = Object.create(TransitApp.prototype);
    app.activeLineId = null;
    app.activeDirection = '1';
    app.availableLines = [];
    app.activeLineData = null;
    app.lineCache = new Map();
    app.targetStopsByLine = {};
    app.favoriteStops = [];
    app.allStops = [];
    app.selectedVehicleId = null;
    app.isTrafficVisible = false;
    app.activeProximityAlarm = null;
    app.mapController = null;
    return Object.assign(app, overrides);
  }

  return {
    TransitApp,
    TransitUtils: sandbox.window.TransitUtils,
    sandbox,
    window: sandbox.window,
    elements,
    warnings,
    errors,
    fetchCalls,
    getOrCreate,
    getElement,
    removeElement,
    setQuerySelector,
    setFetch,
    createApp,
    flushMicrotasks
  };
}

module.exports = {
  createDeferred,
  createAbortError,
  createMockElement,
  createMainScreenHarness,
  flushMicrotasks
};
