'use strict';

/**
 * test/helpers/mainScreenHarness.cjs
 *
 * Reusable offline Node `vm` harness for testing main-screen TransitApp
 * modules loaded via `test/helpers/frontendLoader.cjs` (`loadSharedUtils`
 * and `loadMainApp`) with mock DOM elements, controllable `fetch`,
 * `AbortController`, controllable `localStorage` / `matchMedia`, fake
 * `MutationObserver` / `ResizeObserver`, and `bootRealApp()` for real
 * `new TransitApp()` instantiation.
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

function camelToDataAttr(key) {
  return 'data-' + String(key).replace(/[A-Z]/g, (m) => `-${m.toLowerCase()}`);
}

function dataAttrToCamel(attr) {
  return String(attr)
    .replace(/^data-/, '')
    .replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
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

function createMockStyle(initial = {}) {
  const props = new Map();
  const style = {
    setProperty(name, value) {
      const k = String(name);
      const v = String(value ?? '');
      props.set(k, v);
      if (!k.startsWith('--')) style[k] = v;
    },
    removeProperty(name) {
      const k = String(name);
      const prev = props.has(k) ? props.get(k) : (style[k] || '');
      props.delete(k);
      if (!k.startsWith('--') && k in style) style[k] = '';
      return prev;
    },
    getPropertyValue(name) {
      const k = String(name);
      if (props.has(k)) return props.get(k);
      if (!k.startsWith('--') && typeof style[k] === 'string') return style[k];
      return '';
    }
  };
  for (const [k, v] of Object.entries(initial || {})) {
    if (k.startsWith('--')) {
      props.set(k, String(v));
    } else {
      style[k] = v;
    }
  }
  return style;
}

function hasClass(el, cls) {
  if (!el || !cls) return false;
  if (el.classList && typeof el.classList.contains === 'function' && el.classList.contains(cls)) {
    return true;
  }
  if (typeof el.className === 'string' && el.className) {
    return el.className.split(/\s+/).includes(cls);
  }
  return false;
}

function getElementAttr(el, name) {
  if (!el) return null;
  if (typeof el.getAttribute === 'function') {
    const val = el.getAttribute(name);
    if (val !== null && val !== undefined) return val;
  }
  if (name === 'id' && el.id) return String(el.id);
  if (name === 'class' && el.className) return String(el.className);
  if (name.startsWith('data-') && el.dataset) {
    const camel = dataAttrToCamel(name);
    if (el.dataset[camel] !== undefined) return String(el.dataset[camel]);
  }
  return null;
}

function matchesCompoundSelector(el, compound) {
  if (!el || !compound) return false;
  const trimmed = compound.trim();
  if (!trimmed) return false;
  if (trimmed === '*') return true;

  // Tokenize tag, #id, .class, [attr], [attr="val"]
  const tokenRe = /([#.]?[a-zA-Z0-9_-]+)|\[([a-zA-Z0-9_-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]*)))?\]/g;
  let match;
  let matchedAny = false;
  let consumed = 0;

  while ((match = tokenRe.exec(trimmed)) !== null) {
    matchedAny = true;
    consumed += match[0].length;
    if (match[1]) {
      const part = match[1];
      if (part.startsWith('#')) {
        if (String(el.id || '') !== part.slice(1)) return false;
      } else if (part.startsWith('.')) {
        if (!hasClass(el, part.slice(1))) return false;
      } else {
        if (String(el.tagName || '').toLowerCase() !== part.toLowerCase()) return false;
      }
    } else if (match[2]) {
      const attrName = match[2];
      const expected = match[3] ?? match[4] ?? match[5];
      const actual = getElementAttr(el, attrName);
      if (actual === null) return false;
      if (expected !== undefined && String(actual) !== String(expected)) return false;
    }
  }
  return matchedAny && consumed === trimmed.length;
}

function matchesSingleSelector(el, selector) {
  const parts = String(selector || '').trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return false;
  if (!matchesCompoundSelector(el, parts[parts.length - 1])) return false;
  let curr = el.parentNode || null;
  for (let i = parts.length - 2; i >= 0; i--) {
    let found = false;
    while (curr) {
      if (matchesCompoundSelector(curr, parts[i])) {
        found = true;
        curr = curr.parentNode || null;
        break;
      }
      curr = curr.parentNode || null;
    }
    if (!found) return false;
  }
  return true;
}

function matchesSelector(el, selectorList) {
  const selectors = String(selectorList || '').split(',').map((s) => s.trim()).filter(Boolean);
  return selectors.some((sel) => matchesSingleSelector(el, sel));
}

function parseSimpleHtmlChildren(html, ownerDoc) {
  const created = [];
  if (!html || !html.includes('<')) return created;
  const tagRe = /<([a-zA-Z][a-zA-Z0-9-]*)\b([^>]*)>/g;
  const attrRe = /([a-zA-Z_:][a-zA-Z0-9_.:-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?/g;
  let m;
  while ((m = tagRe.exec(html)) !== null) {
    const tag = m[1].toUpperCase();
    const rawAttrs = m[2] || '';
    const attrs = {};
    let am;
    while ((am = attrRe.exec(rawAttrs)) !== null) {
      attrs[am[1]] = am[2] ?? am[3] ?? am[4] ?? '';
    }
    const hasUsefulAttr = attrs.id || attrs.class || attrs.role || Object.keys(attrs).some((k) => k.startsWith('data-'));
    if (!hasUsefulAttr) continue;
    const child = createMockElement(attrs.id || '', {
      tagName: tag,
      className: attrs.class || '',
      classes: attrs.class ? attrs.class.split(/\s+/).filter(Boolean) : [],
      ownerDocument: ownerDoc || null
    });
    for (const [k, v] of Object.entries(attrs)) {
      if (k === 'id' || k === 'class') continue;
      child.setAttribute(k, v);
    }
    created.push(child);
  }
  return created;
}

function collectDescendants(root, out = []) {
  for (const child of (root.children || [])) {
    out.push(child);
    collectDescendants(child, out);
  }
  return out;
}

function createMockElement(id = '', extra = {}) {
  const listeners = new Map();
  const attrs = new Map();
  const scrollCalls = [];
  const capturedPointers = [];
  const releasedPointers = [];
  const children = [];
  const initialClasses = [
    ...(Array.isArray(extra.classes) ? extra.classes : []),
    ...(typeof extra.className === 'string' ? extra.className.split(/\s+/).filter(Boolean) : [])
  ];
  let _innerHTML = '';
  let _rect = extra.rect
    ? { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, ...extra.rect }
    : { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 };

  const style = createMockStyle(extra.style || {});
  const dataset = { ...(extra.dataset || {}) };
  for (const [k, v] of Object.entries(dataset)) {
    attrs.set(camelToDataAttr(k), String(v));
  }
  if (extra.attributes && typeof extra.attributes === 'object') {
    for (const [k, v] of Object.entries(extra.attributes)) {
      attrs.set(String(k), String(v));
      if (String(k).startsWith('data-')) {
        dataset[dataAttrToCamel(k)] = String(v);
      }
    }
  }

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
    inert: Boolean(extra.inert),
    scrollLeft: Number(extra.scrollLeft || 0),
    scrollWidth: Number(extra.scrollWidth || 0),
    clientWidth: Number(extra.clientWidth || 0),
    offsetWidth: Number(extra.offsetWidth || 0),
    offsetHeight: Number(extra.offsetHeight || 0),
    parentNode: null,
    parentElement: null,
    ownerDocument: extra.ownerDocument || null,
    children,
    style,
    dataset,
    classList: createClassList(initialClasses),
    scrollCalls,
    capturedPointers,
    releasedPointers,
    focused: false,
    onclick: null,
    get innerHTML() {
      return _innerHTML;
    },
    set innerHTML(val) {
      _innerHTML = String(val ?? '');
      children.length = 0;
      const parsed = parseSimpleHtmlChildren(_innerHTML, el.ownerDocument);
      for (const node of parsed) {
        node.parentNode = el;
        node.parentElement = el;
        children.push(node);
      }
    },
    setRect(rect) {
      _rect = { ..._rect, ...(rect || {}) };
      if (rect && rect.height !== undefined && rect.bottom === undefined) {
        _rect.bottom = (_rect.top || 0) + rect.height;
      }
      if (rect && rect.width !== undefined && rect.right === undefined) {
        _rect.right = (_rect.left || 0) + rect.width;
      }
      return _rect;
    },
    getBoundingClientRect() {
      return { ..._rect };
    },
    appendChild(child) {
      if (!child) return child;
      if (child.parentNode && Array.isArray(child.parentNode.children)) {
        const idx = child.parentNode.children.indexOf(child);
        if (idx !== -1) child.parentNode.children.splice(idx, 1);
      }
      child.parentNode = el;
      child.parentElement = el;
      if (!child.ownerDocument && el.ownerDocument) child.ownerDocument = el.ownerDocument;
      children.push(child);
      return child;
    },
    append(...nodes) {
      for (const node of nodes) {
        if (node && typeof node === 'object') el.appendChild(node);
      }
    },
    insertBefore(newNode, refNode) {
      if (!newNode) return newNode;
      if (newNode.parentNode && Array.isArray(newNode.parentNode.children)) {
        const prevIdx = newNode.parentNode.children.indexOf(newNode);
        if (prevIdx !== -1) newNode.parentNode.children.splice(prevIdx, 1);
      }
      newNode.parentNode = el;
      newNode.parentElement = el;
      if (!newNode.ownerDocument && el.ownerDocument) newNode.ownerDocument = el.ownerDocument;
      const idx = refNode ? children.indexOf(refNode) : -1;
      if (idx === -1) children.push(newNode);
      else children.splice(idx, 0, newNode);
      return newNode;
    },
    remove() {
      if (el.parentNode && Array.isArray(el.parentNode.children)) {
        const idx = el.parentNode.children.indexOf(el);
        if (idx !== -1) el.parentNode.children.splice(idx, 1);
      }
      el.parentNode = null;
      el.parentElement = null;
    },
    replaceChildren(...nodes) {
      for (const c of children) {
        c.parentNode = null;
        c.parentElement = null;
      }
      children.length = 0;
      for (const node of nodes) {
        if (node && typeof node === 'object') el.appendChild(node);
      }
    },
    contains(node) {
      let curr = node;
      while (curr) {
        if (curr === el) return true;
        curr = curr.parentNode || null;
      }
      return false;
    },
    closest(selector) {
      let curr = el;
      while (curr) {
        if (matchesSelector(curr, selector)) return curr;
        curr = curr.parentNode || null;
      }
      return null;
    },
    querySelector(selector) {
      if (typeof extra.querySelector === 'function') {
        const custom = extra.querySelector.call(el, selector);
        if (custom) return custom;
      }
      for (const node of collectDescendants(el)) {
        if (matchesSelector(node, selector)) return node;
      }
      return null;
    },
    querySelectorAll(selector) {
      if (typeof extra.querySelectorAll === 'function') {
        const custom = extra.querySelectorAll.call(el, selector);
        if (Array.isArray(custom) && custom.length) return custom;
      }
      return collectDescendants(el).filter((node) => matchesSelector(node, selector));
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
      if (!ev.target) ev.target = el;
      if (!ev.currentTarget) ev.currentTarget = el;
      if (typeof ev.preventDefault !== 'function') {
        ev.preventDefault = () => { ev.defaultPrevented = true; };
      }
      if (typeof ev.stopPropagation !== 'function') {
        ev.stopPropagation = () => { ev.propagationStopped = true; };
      }
      const results = [];
      if (ev.type === 'click' && typeof el.onclick === 'function') {
        results.push(el.onclick(ev));
      }
      const list = (listeners.get(ev.type) || []).slice();
      for (const fn of list) {
        results.push(fn(ev));
      }
      return results;
    },
    click() {
      const ev = {
        type: 'click',
        target: el,
        defaultPrevented: false,
        propagationStopped: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this.propagationStopped = true; }
      };
      return this.dispatchEvent(ev);
    },
    setAttribute(name, value) {
      const k = String(name);
      const v = String(value);
      attrs.set(k, v);
      if (k === 'id') el.id = v;
      if (k === 'class') {
        el.className = v;
        el.classList = createClassList(v.split(/\s+/).filter(Boolean));
      }
      if (k.startsWith('data-')) {
        dataset[dataAttrToCamel(k)] = v;
      }
    },
    getAttribute(name) {
      const k = String(name);
      if (attrs.has(k)) return attrs.get(k);
      if (k.startsWith('data-')) {
        const camel = dataAttrToCamel(k);
        if (dataset[camel] !== undefined) return String(dataset[camel]);
      }
      return null;
    },
    removeAttribute(name) {
      const k = String(name);
      attrs.delete(k);
      if (k === 'style') {
        for (const prop of Object.keys(el.style)) {
          if (typeof el.style[prop] !== 'function') el.style[prop] = '';
        }
      }
      if (k.startsWith('data-')) {
        delete dataset[dataAttrToCamel(k)];
      }
    },
    scrollIntoView(opts) {
      scrollCalls.push(opts || null);
    },
    setPointerCapture(pointerId) {
      capturedPointers.push(pointerId);
    },
    releasePointerCapture(pointerId) {
      releasedPointers.push(pointerId);
    },
    focus() {
      el.focused = true;
      if (el.ownerDocument) el.ownerDocument.activeElement = el;
    }
  };

  return el;
}

function defaultI18n() {
  return {
    lang: 'ca',
    t(key, vars) {
      if (!vars) return key;
      const serialized = Object.keys(vars)
        .sort()
        .map((k) => `${k}=${vars[k]}`)
        .join(',');
      return `${key}[${serialized}]`;
    },
    list(items) {
      return Array.isArray(items) ? items.join(', ') : '';
    },
    apply() {}
  };
}

async function flushMicrotasks(rounds = 8) {
  for (let i = 0; i < rounds; i++) {
    await new Promise((resolve) => setImmediate(resolve));
  }
}

function createEventTargetMixin() {
  const listeners = new Map();
  return {
    _listeners: listeners,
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
      if (typeof ev.stopPropagation !== 'function') {
        ev.stopPropagation = () => { ev.propagationStopped = true; };
      }
      const list = (listeners.get(ev.type) || []).slice();
      for (const fn of list) fn(ev);
      return !ev.defaultPrevented;
    }
  };
}

function createMockTransitMapClass(calls = []) {
  return class MockTransitMap {
    constructor(containerId) {
      this.containerId = containerId;
      this.theme = 'dark';
      this.calls = calls;
      calls.push(['constructor', containerId]);
    }
    setTheme(theme) { this.theme = theme; calls.push(['setTheme', theme]); }
    invalidateSize() { calls.push(['invalidateSize']); }
    fitRouteBounds() { calls.push(['fitRouteBounds']); }
    clearAll() { calls.push(['clearAll']); }
    clearVehicleTrail() { calls.push(['clearVehicleTrail']); }
    focusTargetStop(lat, lon) { calls.push(['focusTargetStop', lat, lon]); }
    highlightBus(id, openPopup) { calls.push(['highlightBus', id, openPopup]); }
    renderStops(...args) { calls.push(['renderStops', ...args]); }
    renderBuses(...args) { calls.push(['renderBuses', ...args]); }
    updateTrafficOverlay(...args) { calls.push(['updateTrafficOverlay', ...args]); }
    buildBusPopupHtml(bus, ctx) {
      calls.push(['buildBusPopupHtml', bus, ctx]);
      return `<div class="bus-popup-mock">${bus?.vehicleId || bus?.tripId || 'bus'}</div>`;
    }
  };
}

function createMainScreenHarness(options = {}) {
  const elements = new Map();
  const warnings = [];
  const errors = [];
  const fetchCalls = [];
  const activeTimeouts = new Set();
  const activeIntervals = new Set();
  const mediaQueries = new Map();
  const mutationObservers = [];
  const resizeObservers = [];
  const scrollToCalls = [];
  const storageMap = new Map(Object.entries(options.localStorage || {}));
  let querySelectorImpl = null;
  let querySelectorAllImpl = null;
  let fetchImpl = async (url) => {
    throw new Error(`Unexpected offline fetch without handler: ${url}`);
  };

  const docEvents = createEventTargetMixin();
  const winEvents = createEventTargetMixin();

  const mockDocument = {
    hidden: false,
    title: '',
    activeElement: null,
    documentElement: null,
    body: null,
    getElementById(id) {
      if (elements.has(id)) return elements.get(id);
      if (mockDocument.body) {
        for (const node of collectDescendants(mockDocument.body)) {
          if (node.id === id) return node;
        }
      }
      return null;
    },
    querySelector(sel) {
      if (typeof querySelectorImpl === 'function') {
        const custom = querySelectorImpl(sel);
        if (custom) return custom;
      }
      if (mockDocument.body) {
        const inBody = mockDocument.body.querySelector(sel);
        if (inBody) return inBody;
      }
      for (const el of elements.values()) {
        if (matchesSelector(el, sel)) return el;
        const found = el.querySelector(sel);
        if (found) return found;
      }
      return null;
    },
    querySelectorAll(sel) {
      if (typeof querySelectorAllImpl === 'function') {
        const custom = querySelectorAllImpl(sel);
        if (Array.isArray(custom) && custom.length) return custom;
      }
      const results = [];
      const seen = new Set();
      const addIfMatch = (node) => {
        if (!seen.has(node) && matchesSelector(node, sel)) {
          seen.add(node);
          results.push(node);
        }
      };
      if (mockDocument.body) {
        for (const node of collectDescendants(mockDocument.body)) addIfMatch(node);
      }
      for (const el of elements.values()) {
        addIfMatch(el);
        for (const node of collectDescendants(el)) addIfMatch(node);
      }
      return results;
    },
    addEventListener: docEvents.addEventListener,
    removeEventListener: docEvents.removeEventListener,
    dispatchEvent: docEvents.dispatchEvent,
    createElement(tag) {
      return createMockElement('', {
        tagName: String(tag || 'DIV').toUpperCase(),
        ownerDocument: mockDocument
      });
    }
  };

  mockDocument.documentElement = createMockElement('html', { tagName: 'HTML', ownerDocument: mockDocument });
  mockDocument.body = createMockElement('body', { tagName: 'BODY', ownerDocument: mockDocument });

  function getOrCreate(id, extra = {}) {
    if (!elements.has(id)) {
      elements.set(id, createMockElement(id, { ...extra, ownerDocument: mockDocument }));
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
    querySelectorImpl = typeof fn === 'function' ? fn : null;
  }

  function setQuerySelectorAll(fn) {
    querySelectorAllImpl = typeof fn === 'function' ? fn : null;
  }

  function setFetch(fn) {
    fetchImpl = fn;
  }

  function mockFetch(url, init = {}) {
    const entry = { url: String(url), init };
    fetchCalls.push(entry);
    return fetchImpl(String(url), init);
  }

  function getOrCreateMediaQuery(query) {
    const key = String(query);
    if (!mediaQueries.has(key)) {
      const mqEvents = createEventTargetMixin();
      const initialMatches = Boolean(options.mediaQueries && options.mediaQueries[key]);
      mediaQueries.set(key, {
        media: key,
        matches: initialMatches,
        addEventListener: mqEvents.addEventListener,
        removeEventListener: mqEvents.removeEventListener,
        dispatchEvent: mqEvents.dispatchEvent
      });
    }
    return mediaQueries.get(key);
  }

  function setMediaQuery(query, matches, { dispatch = true } = {}) {
    const mq = getOrCreateMediaQuery(query);
    mq.matches = Boolean(matches);
    if (dispatch) {
      mq.dispatchEvent({ type: 'change', matches: mq.matches, media: mq.media });
    }
    return mq;
  }

  class MockMutationObserver {
    constructor(callback) {
      this.callback = callback;
      this.targets = [];
      this.disconnected = false;
      mutationObservers.push(this);
    }
    observe(target, opts) {
      this.disconnected = false;
      this.targets.push({ target, opts: opts || {} });
    }
    disconnect() {
      this.disconnected = true;
      this.targets = [];
    }
    trigger(records = []) {
      if (!this.disconnected && typeof this.callback === 'function') {
        this.callback(records, this);
      }
    }
  }

  class MockResizeObserver {
    constructor(callback) {
      this.callback = callback;
      this.targets = [];
      this.disconnected = false;
      resizeObservers.push(this);
    }
    observe(target) {
      this.disconnected = false;
      if (!this.targets.includes(target)) this.targets.push(target);
    }
    unobserve(target) {
      const idx = this.targets.indexOf(target);
      if (idx !== -1) this.targets.splice(idx, 1);
    }
    disconnect() {
      this.disconnected = true;
      this.targets = [];
    }
    trigger(entries = []) {
      if (!this.disconnected && typeof this.callback === 'function') {
        this.callback(entries, this);
      }
    }
  }

  const localStorageMock = {
    getItem(key) {
      const k = String(key);
      return storageMap.has(k) ? storageMap.get(k) : null;
    },
    setItem(key, value) {
      storageMap.set(String(key), String(value));
    },
    removeItem(key) {
      storageMap.delete(String(key));
    },
    clear() {
      storageMap.clear();
    }
  };

  function trackedSetTimeout(fn, delay, ...args) {
    const id = setTimeout(() => {
      activeTimeouts.delete(id);
      fn(...args);
    }, delay);
    if (typeof id.unref === 'function') id.unref();
    activeTimeouts.add(id);
    return id;
  }

  function trackedClearTimeout(id) {
    activeTimeouts.delete(id);
    clearTimeout(id);
  }

  function trackedSetInterval(fn, delay, ...args) {
    const id = setInterval(fn, delay, ...args);
    if (typeof id.unref === 'function') id.unref();
    activeIntervals.add(id);
    return id;
  }

  function trackedClearInterval(id) {
    activeIntervals.delete(id);
    clearInterval(id);
  }

  function trackedRequestAnimationFrame(fn) {
    return trackedSetTimeout(() => fn(Date.now()), 16);
  }

  function trackedCancelAnimationFrame(id) {
    trackedClearTimeout(id);
  }

  function cleanup() {
    for (const id of activeTimeouts) clearTimeout(id);
    activeTimeouts.clear();
    for (const id of activeIntervals) clearInterval(id);
    activeIntervals.clear();
  }

  const sandboxConsole = {
    log: () => {},
    info: () => {},
    debug: () => {},
    warn: (...args) => warnings.push(args),
    error: (...args) => errors.push(args)
  };

  const historyCalls = [];
  const locationObj = {
    search: options.search || '',
    pathname: options.pathname || '/',
    hash: options.hash || ''
  };
  const historyObj = {
    replaceState(state, title, url) {
      historyCalls.push({ method: 'replaceState', state, title, url });
      if (typeof url === 'string') {
        if (url.startsWith('#')) locationObj.hash = url;
        else if (!url.includes('#')) { locationObj.pathname = url; locationObj.hash = ''; }
      }
    },
    pushState(state, title, url) {
      historyCalls.push({ method: 'pushState', state, title, url });
      if (typeof url === 'string') {
        if (url.startsWith('#')) locationObj.hash = url;
        else if (!url.includes('#')) { locationObj.pathname = url; locationObj.hash = ''; }
      }
    }
  };

  const mapCalls = [];
  const TransitMapClass = options.TransitMap || createMockTransitMapClass(mapCalls);

  const mockWindow = {
    ArriboI18n: options.i18n !== undefined ? options.i18n : defaultI18n(),
    TransitStopFeatures: {
      loadFavoriteStops() { return []; },
      saveFavoriteStops() {},
      isFavoriteStop(stopId) {
        return Array.isArray(this.favoriteStops) && this.favoriteStops.some((s) => String(s.id ?? s) === String(stopId));
      },
      toggleFavoriteStop(stopId, stopName) {
        if (!Array.isArray(this.favoriteStops)) this.favoriteStops = [];
        const idx = this.favoriteStops.findIndex((s) => String(s.id ?? s) === String(stopId));
        if (idx !== -1) this.favoriteStops.splice(idx, 1);
        else this.favoriteStops.push({ id: String(stopId), name: stopName || String(stopId) });
      },
      updateHeaderFavoritesBadge() {},
      loadFavoriteLines() { return []; },
      saveFavoriteLines() {},
      resolveFavoriteLineKey(lineId) { return String(lineId || ''); },
      isFavoriteLine(lineId) {
        return Array.isArray(this.favoriteLines) && this.favoriteLines.includes(String(lineId));
      },
      toggleFavoriteLine(lineId) {
        if (!Array.isArray(this.favoriteLines)) this.favoriteLines = [];
        const k = String(lineId);
        const idx = this.favoriteLines.indexOf(k);
        if (idx !== -1) this.favoriteLines.splice(idx, 1);
        else this.favoriteLines.push(k);
      },
      renderNearbyStops() {},
      renderZonePreviewPill() {}
    },
    addEventListener: winEvents.addEventListener,
    removeEventListener: winEvents.removeEventListener,
    dispatchEvent: winEvents.dispatchEvent,
    location: locationObj,
    history: historyObj,
    localStorage: localStorageMock,
    innerWidth: options.innerWidth !== undefined ? options.innerWidth : 1280,
    innerHeight: options.innerHeight !== undefined ? options.innerHeight : 800,
    scrollY: 0,
    pageYOffset: 0,
    scrollTo(xOrOpts, y) {
      if (xOrOpts && typeof xOrOpts === 'object') {
        const top = Number(xOrOpts.top || 0);
        mockWindow.scrollY = top;
        mockWindow.pageYOffset = top;
        scrollToCalls.push(xOrOpts);
      } else {
        const top = Number(y || 0);
        mockWindow.scrollY = top;
        mockWindow.pageYOffset = top;
        scrollToCalls.push({ left: Number(xOrOpts || 0), top });
      }
    },
    matchMedia(query) {
      return getOrCreateMediaQuery(query);
    },
    getComputedStyle(el) {
      return {
        marginTop: el?.style?.marginTop || '200px',
        getPropertyValue(k) {
          return el?.style?.getPropertyValue?.(k) || '';
        }
      };
    },
    MutationObserver: MockMutationObserver,
    ResizeObserver: MockResizeObserver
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
    performance: { now: () => Date.now() },
    setTimeout: trackedSetTimeout,
    clearTimeout: trackedClearTimeout,
    setInterval: trackedSetInterval,
    clearInterval: trackedClearInterval,
    requestAnimationFrame: trackedRequestAnimationFrame,
    cancelAnimationFrame: trackedCancelAnimationFrame,
    fetch: mockFetch,
    window: mockWindow,
    document: mockDocument,
    history: historyObj,
    navigator: {},
    localStorage: localStorageMock,
    MutationObserver: MockMutationObserver,
    ResizeObserver: MockResizeObserver,
    getComputedStyle: mockWindow.getComputedStyle,
    TransitMap: TransitMapClass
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
    document: mockDocument,
    elements,
    warnings,
    errors,
    fetchCalls,
    historyCalls,
    scrollToCalls,
    mapCalls,
    storageMap,
    mediaQueries,
    mutationObservers,
    resizeObservers,
    getOrCreate,
    getElement,
    removeElement,
    setQuerySelector,
    setQuerySelectorAll,
    setFetch,
    setMediaQuery,
    createApp,
    cleanup,
    flushMicrotasks
  };
}

async function bootRealApp(options = {}) {
  const harness = createMainScreenHarness(options);

  if (typeof options.setupDom === 'function') {
    options.setupDom(harness);
  }

  if (typeof options.fetch === 'function') {
    harness.setFetch(options.fetch);
  } else {
    const defaultLines = options.lines || [
      {
        id: '1',
        code: 'L1',
        name: 'Línia 1 - Circular Mataró',
        color: '#ff00ff',
        textColor: '#09090b',
        agency: 'Mataró Bus',
        agencyId: 'mataro',
        group: 'mataro',
        directions: [{ dirId: '0', name: 'Circular' }]
      },
      {
        id: '2',
        code: 'L2',
        name: 'Línia 2 - Circular Mataró',
        color: '#804000',
        textColor: '#ffffff',
        agency: 'Mataró Bus',
        agencyId: 'mataro',
        group: 'mataro',
        directions: [{ dirId: '0', name: 'Circular' }]
      }
    ];
    harness.setFetch(async (url) => {
      if (url.startsWith('/api/lines')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            lines: defaultLines,
            operators: options.operators || [{ id: 'mataro', name: 'Mataró Bus', mode: 'bus' }]
          })
        };
      }
      if (url.startsWith('/api/health') || url.startsWith('/api/ready') || url.startsWith('/api/status')) {
        return { ok: true, status: 200, json: async () => ({ ok: true, status: 'ready' }) };
      }
      if (url.includes('/schedule')) {
        return { ok: true, status: 200, json: async () => ({ success: true, data: { departures: [] } }) };
      }
      if (url.includes('/target-eta')) {
        return { ok: true, status: 200, json: async () => ({ success: true, data: { departures: [] } }) };
      }
      if (url.startsWith('/api/line/')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            success: true,
            data: {
              id: '1',
              code: 'L1',
              name: 'Línia 1',
              color: '#ff00ff',
              stops: [{ id: '101', name: 'Estació', seq: 1, lat: 41.534, lon: 2.444 }],
              activeBuses: [],
              directions: [{ dirId: '0', name: 'Circular' }]
            }
          })
        };
      }
      return { ok: true, status: 200, json: async () => ({ success: true }) };
    });
  }

  const app = new harness.TransitApp();
  harness.window.transitApp = app;
  await flushMicrotasks(options.flushRounds || 12);

  const cleanup = () => {
    app.stopNetworkMapTimer?.();
    if (app.pollTimer) {
      harness.sandbox.clearInterval(app.pollTimer);
      app.pollTimer = null;
    }
    harness.cleanup();
  };

  return { app, harness, cleanup };
}

module.exports = {
  createDeferred,
  createAbortError,
  createMockElement,
  createMainScreenHarness,
  bootRealApp,
  flushMicrotasks
};
