'use strict';

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

function plain(v) {
  return JSON.parse(JSON.stringify(v));
}

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeAbortError(msg = 'The operation was aborted.') {
  const err = new Error(msg);
  err.name = 'AbortError';
  return err;
}

function createHarness(opts = {}) {
  const elements = new Map();
  const storageMap = new Map();
  const pendingFetches = [];
  const consoleErrors = [];
  const announcements = [];
  const modalEvents = [];
  const geolocationCalls = [];
  const rafQueue = [];

  let storageThrowOnSet = false;
  let isSecureContext = opts.isSecureContext !== undefined ? opts.isSecureContext : true;
  let geolocationImpl = opts.geolocation !== undefined ? opts.geolocation : null;
  let useModalFocusManager = opts.useModalFocusManager !== undefined ? opts.useModalFocusManager : false;

  // Deterministic virtual clock
  let now = 1700000000000;
  let nextTimerId = 1;
  const timers = new Map();

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + Math.max(0, Number(delay) || 0) });
    return id;
  }

  function fakeClearTimeout(id) {
    timers.delete(id);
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
          earliest = { id, at: t.at, fn: t.fn };
        }
      }
      if (!earliest) break;
      now = earliest.at;
      timers.delete(earliest.id);
      earliest.fn();
      await flushMicrotasks();
    }
    now = target;
    await flushMicrotasks();
  }

  function flushRaf() {
    while (rafQueue.length > 0) {
      const fn = rafQueue.shift();
      fn();
    }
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

  function matchesSelector(el, sel) {
    if (!sel) return false;
    if (sel.startsWith('.')) {
      return el.classList.contains(sel.slice(1));
    }
    if (sel.startsWith('#')) {
      return el.id === sel.slice(1);
    }
    return el.tagName === sel.toUpperCase();
  }

  function makeEl(id, extra = {}) {
    const listeners = new Map();
    const attrs = new Map(Object.entries(extra.attrs || {}));
    const children = [];
    const el = {
      id,
      tagName: extra.tagName || 'DIV',
      value: extra.value || '',
      innerHTML: '',
      textContent: '',
      hidden: Boolean(extra.hidden),
      disabled: false,
      focused: false,
      scrolledIntoView: 0,
      style: {},
      dataset: {},
      parentElement: null,
      children,
      classList: makeClassList(extra.classes || []),
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        const event = {
          defaultPrevented: false,
          preventDefault() { this.defaultPrevented = true; },
          stopPropagation() {},
          target: el,
          ...ev
        };
        for (const fn of listeners.get(event.type) || []) {
          fn(event);
        }
        return event;
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      appendChild(child) {
        child.parentElement = el;
        children.push(child);
        return child;
      },
      closest(sel) {
        let cur = el;
        while (cur) {
          if (matchesSelector(cur, sel)) return cur;
          cur = cur.parentElement;
        }
        return null;
      },
      querySelector(sel) {
        const list = el.querySelectorAll(sel);
        return list.length > 0 ? list[0] : null;
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = (node) => {
          for (const child of node.children || []) {
            if (matchesSelector(child, sel)) out.push(child);
            walk(child);
          }
        };
        walk(el);
        return out;
      },
      focus() { el.focused = true; },
      scrollIntoView() { el.scrolledIntoView++; }
    };
    return el;
  }

  function ensureEl(id, extra = {}) {
    if (!elements.has(id)) {
      elements.set(id, makeEl(id, extra));
    }
    return elements.get(id);
  }

  function fakeFetch(url, fetchOpts = {}) {
    const d = deferred();
    const sig = fetchOpts.signal || null;
    const record = {
      url: String(url),
      signal: sig,
      aborted: false,
      settled: false,
      resolveJson(body, { ok = true, status = 200 } = {}) {
        if (record.settled) return;
        record.settled = true;
        d.resolve({
          ok,
          status,
          json: async () => body
        });
      },
      rejectWith(err) {
        if (record.settled) return;
        record.settled = true;
        d.reject(err);
      }
    };
    pendingFetches.push(record);

    const onAbort = () => {
      record.aborted = true;
      if (!record.settled) {
        record.settled = true;
        d.reject(makeAbortError());
      }
    };
    if (sig) {
      if (sig.aborted) onAbort();
      else sig.addEventListener('abort', onAbort, { once: true });
    }
    return d.promise;
  }

  // Minimal Leaflet mock for zone picker map + markers
  const leafletState = {
    maps: [],
    circles: [],
    markers: [],
    circleMarkers: [],
    layerClears: 0,
    tileUrlChanges: []
  };

  const fakeL = {
    map(el) {
      const m = {
        el,
        center: null,
        zoom: 13,
        fitBoundsCalls: [],
        invalidateCalls: 0,
        handlers: new Map(),
        setView(ll, z) {
          m.center = ll;
          m.zoom = z;
          return m;
        },
        getZoom() { return m.zoom; },
        fitBounds(bounds, o) { m.fitBoundsCalls.push({ bounds, o }); return m; },
        invalidateSize() { m.invalidateCalls++; },
        on(ev, fn) { m.handlers.set(ev, fn); }
      };
      leafletState.maps.push(m);
      return m;
    },
    tileLayer(url) {
      const layer = {
        url,
        addTo() { return layer; },
        setUrl(nextUrl) {
          layer.url = nextUrl;
          leafletState.tileUrlChanges.push(nextUrl);
        }
      };
      return layer;
    },
    circle(ll, cfg) {
      const c = {
        latLng: ll,
        radius: cfg.radius,
        addTo() { return c; },
        setRadius(r) { c.radius = r; return c; },
        setLatLng(next) { c.latLng = next; return c; },
        getBounds() { return { center: c.latLng, radius: c.radius }; }
      };
      leafletState.circles.push(c);
      return c;
    },
    layerGroup() {
      const g = {
        layers: [],
        addTo() { return g; },
        clearLayers() {
          leafletState.layerClears++;
          g.layers.length = 0;
        }
      };
      return g;
    },
    marker(ll) {
      const mk = {
        latLng: ll,
        handlers: new Map(),
        addTo() { return mk; },
        setLatLng(next) { mk.latLng = next; return mk; },
        getLatLng() { return { lat: mk.latLng[0], lng: mk.latLng[1] }; },
        on(ev, fn) { mk.handlers.set(ev, fn); }
      };
      leafletState.markers.push(mk);
      return mk;
    },
    circleMarker(ll, cfg) {
      const cm = {
        latLng: ll,
        cfg,
        tooltip: null,
        bindTooltip(txt) { cm.tooltip = txt; return cm; },
        addTo(group) {
          group.layers.push(cm);
          leafletState.circleMarkers.push(cm);
          return cm;
        }
      };
      return cm;
    }
  };

  let themeAttr = 'dark';
  const documentObj = {
    documentElement: {
      getAttribute(k) { return k === 'data-theme' ? themeAttr : null; }
    },
    getElementById(id) {
      return elements.has(id) ? elements.get(id) : null;
    }
  };

  const comboboxes = [];
  const transitUtils = {
    t(k, v, fb) { return sandbox.ArriboI18n ? sandbox.ArriboI18n.t(k, v) : (fb ?? k); },
    esc(v) {
      return String(v ?? '')
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;');
    },
    getTileLayerUrl(theme) { return `https://tiles.example/${theme}/{z}/{x}/{y}.png`; },
    prefersReducedMotion() { return false; },
    contrastInk(bg, textColor) { return textColor || (bg === '#000000' ? '#ffffff' : '#111111'); },
    announceStatus(msg, politeness) {
      announcements.push({ msg, politeness });
    },
    attachCombobox(cfg) {
      const hook = {
        cfg,
        isOpen: false,
        openCalls: [],
        closeCalls: [],
        open(o) {
          hook.isOpen = true;
          hook.openCalls.push(o);
          cfg.listbox.classList.add(cfg.openClass || 'open');
        },
        close(o) {
          hook.isOpen = false;
          hook.closeCalls.push(o);
          cfg.listbox.classList.remove(cfg.openClass || 'open');
        }
      };
      comboboxes.push(hook);
      return hook;
    }
  };
  if (useModalFocusManager) {
    transitUtils.ModalFocusManager = {
      open(modal, cfg) {
        modal.classList.add('active');
        modalEvents.push({ action: 'open', modalId: modal.id, hasOnClose: typeof cfg?.onClose === 'function' });
      },
      close(modal) {
        modal.classList.remove('active');
        modalEvents.push({ action: 'close', modalId: modal.id });
      }
    };
  }

  const sandbox = {
    console: {
      log() {},
      warn() {},
      error(...args) { consoleErrors.push(args.map(String).join(' ')); }
    },
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    requestAnimationFrame(fn) {
      rafQueue.push(fn);
      return rafQueue.length;
    },
    AbortController,
    DOMException,
    Map,
    Set,
    Date: FakeDate,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    RegExp,
    Promise,
    Error,
    TypeError,
    encodeURIComponent,
    parseFloat,
    fetch: fakeFetch,
    localStorage: {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) {
        if (storageThrowOnSet) throw new Error('QuotaExceededError');
        storageMap.set(k, String(v));
      },
      removeItem(k) { storageMap.delete(k); }
    },
    navigator: {
      get geolocation() {
        if (!geolocationImpl) return undefined;
        return {
          getCurrentPosition(success, error, geoOpts) {
            geolocationCalls.push({ geoOpts });
            geolocationImpl(success, error, geoOpts);
          }
        };
      }
    },
    get isSecureContext() { return isSecureContext; },
    set isSecureContext(v) { isSecureContext = v; },
    document: documentObj,
    L: fakeL,
    TransitUtils: transitUtils,
    window: null
  };
  sandbox.window = sandbox;

  fl.runFilesInContext([fl.STORAGE_FILE, fl.REQUESTS_FILE, fl.STOP_FEATURES_FILE], sandbox);

  function createHost(overrides = {}) {
    const calls = {
      updateTargetFavButton: 0,
      updateActiveLineFavButton: 0,
      renderLandingFavorites: 0,
      renderLandingFavoritesArgs: [],
      renderLandingFavoriteLines: 0,
      syncLandingLineFavButtons: 0
    };
    const host = Object.assign(
      Object.create(sandbox.TransitStopFeatures),
      {
        favoriteStops: [],
        favoriteLines: [],
        activeNearbyZone: null,
        activeLineData: null,
        esc: transitUtils.esc,
        catalogLine: () => null,
        railCatalogLine: () => null,
        updateTargetFavButton() { calls.updateTargetFavButton++; },
        updateActiveLineFavButton() { calls.updateActiveLineFavButton++; },
        renderLandingFavorites(opts) {
          calls.renderLandingFavorites++;
          calls.renderLandingFavoritesArgs.push(opts);
        },
        renderLandingFavoriteLines() { calls.renderLandingFavoriteLines++; },
        syncLandingLineFavButtons() { calls.syncLandingLineFavButtons++; }
      },
      overrides
    );
    host._calls = calls;
    return host;
  }

  return {
    sandbox,
    elements,
    storageMap,
    pendingFetches,
    consoleErrors,
    announcements,
    modalEvents,
    geolocationCalls,
    comboboxes,
    leafletState,
    timers,
    makeEl,
    ensureEl,
    createHost,
    advance,
    flushMicrotasks,
    flushRaf,
    setNow(v) { now = v; },
    setStorageThrowOnSet(v) { storageThrowOnSet = Boolean(v); },
    setGeolocation(fn) { geolocationImpl = fn; },
    setTheme(t) { themeAttr = t; }
  };
}

// ============================================================================
// 1. Favorite stops persistence, caps, corrupt JSON, toggle, & header badge
// ============================================================================
async function testFavoriteStopsAndHeaderBadge() {
  const h = createHarness();
  const btn = h.ensureEl('btn-header-favorites', { hidden: true });
  const badge = h.ensureEl('header-favs-count-text');
  const host = h.createHost();

  // Empty storage -> []
  assert.deepEqual(plain(host.loadFavoriteStops()), []);

  // Corrupt JSON -> []
  h.storageMap.set('arribo_mataro_fav_stops', '{not-valid-json');
  assert.deepEqual(plain(host.loadFavoriteStops()), []);

  // Non-array JSON -> []
  h.storageMap.set('arribo_mataro_fav_stops', JSON.stringify({ id: '10' }));
  assert.deepEqual(plain(host.loadFavoriteStops()), []);

  // Missing id filtering + 100-stop cap enforcement
  const rawStops = [
    null,
    { name: 'Missing ID' },
    ...Array.from({ length: 120 }, (_, i) => ({ id: String(i + 1), code: String(i + 1), name: `Stop ${i + 1}` }))
  ];
  h.storageMap.set('arribo_mataro_fav_stops', JSON.stringify(rawStops));
  const loaded = host.loadFavoriteStops();
  assert.equal(loaded.length, 100, 'loadFavoriteStops must enforce 100-stop cap');
  assert.equal(loaded[0].id, '1');
  assert.equal(loaded[99].id, '100');

  // Toggle add & fallback name, persistence, badge update
  host.favoriteStops = [];
  host.favoriteLines = [];
  host.updateHeaderFavoritesBadge();
  assert.equal(btn.hidden, true, 'header favorites button must be hidden at zero count');
  assert.equal(badge.textContent, 'Preferides');

  host.toggleFavoriteStop(''); // ignored
  assert.equal(host.favoriteStops.length, 0);

  h.setNow(1700000123456);
  host.toggleFavoriteStop(' 101 ', 'Plaça Tereses', ['L1', 'L2']);
  assert.equal(host.favoriteStops.length, 1);
  assert.equal(host.favoriteStops[0].id, '101');
  assert.equal(host.favoriteStops[0].name, 'Plaça Tereses');
  assert.deepEqual(host.favoriteStops[0].lines, ['L1', 'L2']);
  assert.equal(host.favoriteStops[0].addedAt, 1700000123456);
  assert.equal(host.isFavoriteStop('101'), true);
  assert.equal(host.isFavoriteStop(' 101 '), true);
  assert.equal(host.isFavoriteStop('999'), false);
  assert.equal(host.isFavoriteStop(''), false);
  assert.equal(btn.hidden, false);
  assert.equal(badge.textContent, 'Preferides (1)');
  assert.equal(host._calls.updateTargetFavButton, 1);
  assert.equal(host._calls.renderLandingFavorites, 1);
  assert.deepEqual(
    plain(host._calls.renderLandingFavoritesArgs.at(-1)),
    { reuseCache: true, fetchMissing: true },
    'adding a favorite must reuse cached stops and fetch only uncached stops'
  );

  const persisted = JSON.parse(h.storageMap.get('arribo_mataro_fav_stops'));
  assert.equal(persisted.length, 1);
  assert.equal(persisted[0].id, '101');

  // Add second stop with empty name -> fallback label
  host.toggleFavoriteStop('202');
  assert.equal(host.favoriteStops[1].name, 'Parada 202');
  assert.equal(badge.textContent, 'Preferides (2)');

  // Storage throw during save must still update badge without crashing
  h.setStorageThrowOnSet(true);
  host.toggleFavoriteStop('101'); // remove
  assert.equal(host.favoriteStops.length, 1);
  assert.equal(host.isFavoriteStop('101'), false);
  assert.equal(badge.textContent, 'Preferides (1)');
  assert.deepEqual(
    plain(host._calls.renderLandingFavoritesArgs.at(-1)),
    { reuseCache: true },
    'removing a favorite must render remaining stops from cache without refetching'
  );
  h.setStorageThrowOnSet(false);

  // Removing last stop hides header button
  host.toggleFavoriteStop('202');
  assert.equal(host.favoriteStops.length, 0);
  assert.equal(btn.hidden, true, 'header favorites button must hide when count returns to zero');
  assert.equal(badge.textContent, 'Preferides');

  // Verify ArriboI18n integration in updateHeaderFavoritesBadge
  h.sandbox.ArriboI18n = {
    t(k, v) {
      if (k === 'stopFeat.favCount') return `Favourites (${v.n})`;
      if (k === 'stopFeat.favLabel') return 'Favourites';
      return k;
    }
  };
  host.toggleFavoriteStop('303', 'Estació');
  assert.equal(badge.textContent, 'Favourites (1)');
  host.toggleFavoriteStop('303');
  assert.equal(badge.textContent, 'Favourites');

  console.log('  ✓ favorite stops load/save/corrupt-JSON/100-cap/toggle and header badge');
}

// ============================================================================
// 2. Favorite lines persistence, key resolution, 50-line cap, & toggle
// ============================================================================
async function testFavoriteLines() {
  const h = createHarness();
  const btn = h.ensureEl('btn-header-favorites', { hidden: true });
  const badge = h.ensureEl('header-favs-count-text');

  const catalog = new Map([
    ['1', { id: '1', code: 'L1', name: 'Circular 1', color: '#ff00ff', agencyId: 'mataro' }],
    ['fgc:l6', { id: 'fgc:L6', lineRef: 'fgc:L6', code: 'L6', name: 'Sarrià', agency: 'FGC', agencyId: 'fgc', mode: 'Rail', color: '#6b4c9a', textColor: '#ffffff' }]
  ]);

  const host = h.createHost({
    catalogLine(raw) { return catalog.get(String(raw).toLowerCase()) || null; },
    railCatalogLine(raw) {
      return String(raw).toLowerCase() === 'rodalies:r1'
        ? { id: 'r1', lineRef: 'rodalies:R1', code: 'R1', name: 'Maresme', agency: 'Rodalies', agencyId: 'rodalies', mode: 'Rail' }
        : null;
    }
  });

  // Corrupt JSON & non-array recovery
  h.storageMap.set('arribo_mataro_fav_lines', '<<<corrupt');
  assert.deepEqual(plain(host.loadFavoriteLines()), []);
  h.storageMap.set('arribo_mataro_fav_lines', JSON.stringify('not-an-array'));
  assert.deepEqual(plain(host.loadFavoriteLines()), []);

  // 50-line cap & invalid entry filtering
  const rawLines = [
    null,
    { code: 'missing-id' },
    ...Array.from({ length: 70 }, (_, i) => ({ id: `L${i + 1}`, code: `L${i + 1}` }))
  ];
  h.storageMap.set('arribo_mataro_fav_lines', JSON.stringify(rawLines));
  const loaded = host.loadFavoriteLines();
  assert.equal(loaded.length, 50, 'loadFavoriteLines must enforce 50-line cap');
  assert.equal(loaded[0].id, 'L1');
  assert.equal(loaded[49].id, 'L50');

  // resolveFavoriteLineKey
  assert.equal(host.resolveFavoriteLineKey(''), '');
  assert.equal(host.resolveFavoriteLineKey('1'), '1');
  assert.equal(host.resolveFavoriteLineKey('fgc:l6'), 'fgc:L6');
  assert.equal(host.resolveFavoriteLineKey('rodalies:r1'), 'rodalies:R1');
  assert.equal(host.resolveFavoriteLineKey('  custom:9  '), 'custom:9');

  // isFavoriteLine handles non-array & case-insensitive match
  host.favoriteLines = null;
  assert.equal(host.isFavoriteLine('1'), false);

  // toggleFavoriteLine add via catalog + railCatalog + explicit meta
  host.toggleFavoriteLine(''); // ignored
  assert.equal(host.favoriteLines, null);

  host.toggleFavoriteLine('fgc:l6');
  assert.equal(host.favoriteLines.length, 1);
  assert.equal(host.favoriteLines[0].id, 'fgc:L6');
  assert.equal(host.favoriteLines[0].agency, 'FGC');
  assert.equal(host.isFavoriteLine('fgc:L6'), true);
  assert.equal(host.isFavoriteLine('FGC:l6'), true);
  assert.equal(btn.hidden, false);
  assert.equal(badge.textContent, 'Preferides (1)');
  assert.equal(host._calls.updateActiveLineFavButton, 1);
  assert.equal(host._calls.renderLandingFavoriteLines, 1);
  assert.equal(host._calls.syncLandingLineFavButtons, 1);

  // Combined stops + lines count in badge
  host.toggleFavoriteStop('10', 'Centre');
  assert.equal(badge.textContent, 'Preferides (2)');

  // Remove line by case-insensitive key
  host.toggleFavoriteLine('FGC:L6');
  assert.equal(host.favoriteLines.length, 0);
  assert.equal(host.isFavoriteLine('fgc:L6'), false);
  assert.equal(badge.textContent, 'Preferides (1)');
  assert.equal(btn.hidden, false);

  // Remove remaining stop -> badge hides at zero
  host.toggleFavoriteStop('10');
  assert.equal(btn.hidden, true);
  assert.equal(badge.textContent, 'Preferides');

  // Explicit meta override & storage error tolerance
  h.setStorageThrowOnSet(true);
  host.toggleFavoriteLine('custom-x', { code: 'CX', name: 'Express', agencyId: 'custom' });
  assert.equal(host.favoriteLines.length, 1);
  assert.equal(host.favoriteLines[0].code, 'CX');
  assert.equal(btn.hidden, false);

  // Zero-favorite short-circuiting & O(1) favorite Set cache invalidation
  {
    let catalogCalls = 0;
    let railCalls = 0;
    const spyHost = h.createHost({
      favoriteLines: [],
      catalogLine(raw) {
        catalogCalls++;
        if (String(raw).toLowerCase() === 'alias-r1') {
          return { id: 'r1', lineRef: 'rodalies:R1', code: 'R1' };
        }
        return null;
      },
      railCatalogLine(raw) {
        railCalls++;
        return String(raw).toLowerCase() === 'rodalies:r1'
          ? { id: 'r1', lineRef: 'rodalies:R1', code: 'R1' }
          : null;
      }
    });

    assert.equal(spyHost.isFavoriteLine('rodalies:R1'), false);
    assert.equal(spyHost.isFavoriteLine('1'), false);
    assert.equal(catalogCalls, 0, 'empty favoriteLines must short-circuit before catalogLine');
    assert.equal(railCalls, 0, 'empty favoriteLines must short-circuit before railCatalogLine');

    // Non-empty favoriteLines: direct match uses cached Set without catalog lookup
    spyHost.favoriteLines = [{ id: 'rodalies:R1', code: 'R1' }];
    assert.equal(spyHost.isFavoriteLine('RODALIES:r1'), true);
    assert.equal(catalogCalls, 0, 'direct raw ID hit in Set skips resolveFavoriteLineKey');
    assert.equal(spyHost.isFavoriteLine('alias-r1'), true, 'canonical key lookup resolves alias against cached Set');
    assert.equal(catalogCalls, 1);

    // Direct array length mutation invalidates cached Set
    spyHost.favoriteLines.push({ id: 'fgc:S1', code: 'S1' });
    assert.equal(spyHost.isFavoriteLine('fgc:s1'), true, 'in-place push must invalidate cached Set via length guard');

    // Direct array reassignment invalidates cached Set
    spyHost.favoriteLines = [{ id: 'mataro:2', code: 'L2' }];
    assert.equal(spyHost.isFavoriteLine('rodalies:R1'), false, 'reassignment must invalidate previous favorites');
    assert.equal(spyHost.isFavoriteLine('mataro:2'), true);

    // toggleFavoriteLine invalidates cached Set immediately
    spyHost.toggleFavoriteLine('mataro:2');
    assert.equal(spyHost.isFavoriteLine('mataro:2'), false);
  }

  console.log('  ✓ favorite lines load/save/corrupt-JSON/50-cap/key-resolution/toggle/cache-short-circuit');
}

// ============================================================================
// 3. Zone picker controls, GPS, geocode debounce, preview, & close cancellation
// ============================================================================
async function testZonePickerAndPreview() {
  const h = createHarness({ useModalFocusManager: true });
  const host = h.createHost();

  // formatZoneRadius
  assert.equal(host.formatZoneRadius(450), '450 m');
  assert.equal(host.formatZoneRadius(0), '800 m');
  assert.equal(host.formatZoneRadius(NaN), '800 m');
  assert.equal(host.formatZoneRadius(1000), '1 km');
  assert.equal(host.formatZoneRadius(1500), '1.5 km');
  assert.equal(host.formatZoneRadius(3000), '3 km');

  // Build zone picker DOM
  const modal = h.ensureEl('zone-picker-modal-backdrop');
  const slider = h.ensureEl('zone-radius-slider', { tagName: 'INPUT', value: '800' });
  const valEl = h.ensureEl('zone-radius-value');
  const pillsWrap = h.ensureEl('zone-radius-pills');
  const pill500 = h.makeEl('pill-500', { tagName: 'BUTTON', classes: ['zone-radius-pill'], attrs: { 'data-radius': '500' } });
  const pill1500 = h.makeEl('pill-1500', { tagName: 'BUTTON', classes: ['zone-radius-pill'], attrs: { 'data-radius': '1500' } });
  pillsWrap.appendChild(pill500);
  pillsWrap.appendChild(pill1500);

  const cityWrap = h.ensureEl('zone-city-chips');
  const chipMataro = h.makeEl('chip-mataro', { tagName: 'BUTTON', classes: ['zone-city-chip'], attrs: { 'data-lat': '41.5400', 'data-lon': '2.4450', 'data-name': 'Mataró' } });
  const chipGirona = h.makeEl('chip-girona', { tagName: 'BUTTON', classes: ['zone-city-chip'], attrs: { 'data-lat': '41.9794', 'data-lon': '2.8214', 'data-name': 'Girona' } });
  const gpsBtn = h.ensureEl('btn-zone-picker-gps', { tagName: 'BUTTON', classes: ['zone-city-chip'] });
  gpsBtn.innerHTML = '<span>GPS</span>';
  const gpsFeedback = h.ensureEl('zone-gps-feedback');
  gpsFeedback.hidden = true;
  cityWrap.appendChild(chipMataro);
  cityWrap.appendChild(chipGirona);
  cityWrap.appendChild(gpsBtn);

  const applyBtn = h.ensureEl('btn-zone-picker-apply', { tagName: 'BUTTON' });
  const addrInput = h.ensureEl('zone-address-input', { tagName: 'INPUT' });
  const addrClear = h.ensureEl('btn-zone-address-clear', { tagName: 'BUTTON' });
  const addrDropdown = h.ensureEl('zone-address-dropdown');
  const previewPill = h.ensureEl('zone-preview-pill');
  h.ensureEl('zone-picker-map');

  // Spy on loadNearbyStops for Apply button check
  const loadNearbyCalls = [];
  host.loadNearbyStops = (lat, lon, label, radius) => {
    loadNearbyCalls.push({ lat, lon, label, radius });
  };

  // Open picker -> ModalFocusManager + initial RAF map setup + scheduled preview
  host.openZonePicker();
  assert.equal(modal.classList.contains('active'), true);
  assert.equal(h.modalEvents.length, 1);
  assert.equal(h.modalEvents[0].action, 'open');
  assert.equal(valEl.textContent, '800 m');
  assert.equal(slider.value, '800');

  h.flushRaf();
  assert.equal(h.leafletState.maps.length, 1);
  assert.equal(h.leafletState.circles.length, 1);

  // Advance 180ms so initial preview fires on neutral Catalonia default (Barcelona, not Mataró)
  await h.advance(180);
  assert.equal(h.pendingFetches.length, 1);
  assert.match(h.pendingFetches[0].url, /\/api\/stops\/nearby\?lat=41\.38700&lon=2\.17000&radius=800&limit=40&departures=false/);
  assert.equal(host._zonePickerState.label, 'Barcelona');
  h.pendingFetches[0].resolveJson({
    stops: [
      { id: 's1', name: 'Plaça Santa Anna', lat: 41.54, lon: 2.445, distanceMeters: 120, lines: [{ id: '1', code: 'L1', color: '#ff00ff' }] },
      { id: 's2', name: 'Estació', lat: 41.535, lon: 2.444, distanceMeters: 310, lines: [{ id: '1', code: 'L1' }, { id: '2', code: 'L2' }] }
    ]
  });
  await h.flushMicrotasks();
  assert.equal(previewPill.textContent, '2 parades · 2 línies dins de 800 m');
  assert.equal(h.leafletState.circleMarkers.length, 2);

  // Slider input updates radius & schedules preview
  slider.value = '1200';
  slider.dispatchEvent({ type: 'input' });
  assert.equal(host._zonePickerState.radius, 1200);
  assert.equal(valEl.textContent, '1.2 km');
  assert.equal(h.leafletState.circles[0].radius, 1200);

  // Radius pill click updates slider, active class, circle, & fits bounds
  pillsWrap.dispatchEvent({ type: 'click', target: pill1500 });
  assert.equal(host._zonePickerState.radius, 1500);
  assert.equal(slider.value, '1500');
  assert.equal(valEl.textContent, '1.5 km');
  assert.equal(pill1500.classList.contains('active'), true);
  assert.equal(pill500.classList.contains('active'), false);
  assert.ok(h.leafletState.maps[0].fitBoundsCalls.length >= 1);

  // City chip click updates center & active chip; clicking GPS chip inside cityWrap is ignored by cityWrap handler
  cityWrap.dispatchEvent({ type: 'click', target: chipGirona });
  assert.equal(host._zonePickerState.lat, 41.9794);
  assert.equal(host._zonePickerState.lon, 2.8214);
  assert.equal(host._zonePickerState.label, 'Girona');
  assert.equal(chipGirona.classList.contains('active'), true);
  assert.equal(chipMataro.classList.contains('active'), false);

  // GPS lookup blocked when isSecureContext === false and shows localized feedback
  h.setGeolocation((success) => success({ coords: { latitude: 41.55, longitude: 2.45 } }));
  h.sandbox.isSecureContext = false;
  gpsBtn.dispatchEvent({ type: 'click' });
  assert.equal(h.geolocationCalls.length, 0, 'GPS must not be called in insecure context');
  assert.equal(gpsFeedback.hidden, false);
  assert.ok(gpsFeedback.textContent.includes('HTTPS'), 'insecure context must explain HTTPS requirement');

  // GPS error (permission denied) shows loading state then explicit localized error
  h.sandbox.isSecureContext = true;
  let pendingGeoSuccess = null;
  let pendingGeoError = null;
  h.setGeolocation((success, error) => { pendingGeoSuccess = success; pendingGeoError = error; });
  gpsBtn.dispatchEvent({ type: 'click' });
  assert.equal(gpsBtn.disabled, true, 'GPS button enters loading state');
  assert.equal(gpsBtn.classList.contains('is-loading'), true);
  assert.ok(gpsBtn.innerHTML.includes('loading-spinner-inline'));
  pendingGeoError({ code: 1 });
  assert.equal(gpsBtn.disabled, false, 'GPS button resets after error');
  assert.equal(gpsBtn.classList.contains('is-loading'), false);
  assert.equal(gpsFeedback.hidden, false);
  assert.ok(gpsFeedback.textContent.includes('denegat'), 'permission denied shows localized guidance');

  // GPS lookup succeeds in secure context -> closes modal and auto-applies loadNearbyStops
  gpsBtn.dispatchEvent({ type: 'click' });
  assert.equal(h.geolocationCalls.length, 2);
  pendingGeoSuccess({ coords: { latitude: 41.55, longitude: 2.45 } });
  assert.equal(host._zonePickerState.lat, 41.55);
  assert.equal(host._zonePickerState.lon, 2.45);
  assert.equal(modal.classList.contains('active'), false, 'GPS success closes zone picker automatically');
  assert.equal(loadNearbyCalls.length, 1, 'GPS success auto-loads nearby stops without extra apply click');
  assert.equal(loadNearbyCalls[0].lat, 41.55);
  assert.equal(loadNearbyCalls[0].lon, 2.45);
  assert.equal(loadNearbyCalls[0].radius, 1500);
  loadNearbyCalls.length = 0;

  // Re-open picker to continue testing geocode, preview, and close cancellation
  host.openZonePicker();
  assert.equal(gpsFeedback.hidden, true, 'opening picker clears previous GPS feedback');
  pillsWrap.dispatchEvent({ type: 'click', target: pill1500 });

  // Let pending preview settle with empty stops
  await h.advance(180);
  const previewEmptyReq = h.pendingFetches[h.pendingFetches.length - 1];
  previewEmptyReq.resolveJson({ stops: [] });
  await h.flushMicrotasks();
  assert.equal(previewPill.textContent, 'Cap parada dins de 1.5 km');

  // Geocode search: < 2 chars clears dropdown without fetching
  const fetchCountBefore = h.pendingFetches.length;
  addrInput.value = 'a';
  addrInput.dispatchEvent({ type: 'input' });
  assert.equal(addrClear.style.display, 'inline-flex');
  await h.advance(400);
  assert.equal(h.pendingFetches.length, fetchCountBefore, 'queries shorter than 2 chars must not fetch geocode');

  // Geocode search: 320ms debounce
  addrInput.value = 'Riera';
  addrInput.dispatchEvent({ type: 'input' });
  await h.advance(319);
  assert.equal(h.pendingFetches.length, fetchCountBefore, 'geocode must wait full 320ms debounce');
  await h.advance(1);
  assert.equal(h.pendingFetches.length, fetchCountBefore + 1);
  const geoReq1 = h.pendingFetches[h.pendingFetches.length - 1];
  assert.match(geoReq1.url, /\/api\/geocode\?q=Riera/);
  assert.equal(addrDropdown.classList.contains('open'), true);

  // Resolve with 2 hits
  geoReq1.resolveJson({
    results: [
      { name: 'La Riera', subtitle: 'Mataró', lat: 41.541, lon: 2.444, type: 'place' },
      { name: 'Parada Riera', subtitle: 'L1', lat: 41.542, lon: 2.443, type: 'stop' }
    ]
  });
  await h.flushMicrotasks();
  assert.ok(addrDropdown.innerHTML.includes('La Riera'));
  assert.ok(addrDropdown.innerHTML.includes('🚏'));

  // Second geocode search that fails with AbortError must NOT close dropdown
  addrInput.value = 'Riera 2';
  addrInput.dispatchEvent({ type: 'input' });
  await h.advance(320);
  const geoReqAbort = h.pendingFetches[h.pendingFetches.length - 1];
  geoReqAbort.rejectWith(makeAbortError());
  await h.flushMicrotasks();
  assert.equal(addrDropdown.classList.contains('open'), true, 'AbortError must be suppressed without closing dropdown');

  // Enter key immediately triggers auto-pick without waiting 320ms
  addrInput.value = 'Estació';
  const fetchCountBeforeEnter = h.pendingFetches.length;
  const enterEv = addrInput.dispatchEvent({ type: 'keydown', key: 'Enter' });
  assert.equal(enterEv.defaultPrevented, true);
  assert.equal(h.pendingFetches.length, fetchCountBeforeEnter + 1);
  const geoEnterReq = h.pendingFetches[h.pendingFetches.length - 1];
  geoEnterReq.resolveJson({
    results: [{ name: 'Estació de Mataró', lat: 41.534, lon: 2.446 }]
  });
  await h.flushMicrotasks();
  assert.equal(addrInput.value, 'Estació de Mataró');
  assert.equal(host._zonePickerState.lat, 41.534);
  assert.equal(host._zonePickerState.lon, 2.446);
  assert.equal(host._zonePickerState.label, 'Estació de Mataró');
  assert.equal(addrDropdown.classList.contains('open'), false);

  // Clear button resets input, focuses it, hides button, clears hits
  addrClear.dispatchEvent({ type: 'click' });
  assert.equal(addrInput.value, '');
  assert.equal(addrInput.focused, true);
  assert.equal(addrClear.style.display, 'none');
  assert.deepEqual(plain(host._zoneLastHits), []);

  // Preview AbortError suppression vs real error message
  await h.advance(180);
  const prevAbortReq = h.pendingFetches[h.pendingFetches.length - 1];
  previewPill.textContent = 'Keep previous text';
  prevAbortReq.rejectWith(makeAbortError());
  await h.flushMicrotasks();
  assert.equal(previewPill.textContent, 'Keep previous text', 'refreshZonePreview must ignore AbortError');

  host.scheduleZonePreview();
  await h.advance(180);
  const prevErrReq = h.pendingFetches[h.pendingFetches.length - 1];
  prevErrReq.rejectWith(new Error('Network down'));
  await h.flushMicrotasks();
  assert.equal(previewPill.textContent, 'No s\'han pogut carregar les parades');

  // closeZonePicker cancels pending timers and aborts in-flight geocode & preview requests
  addrInput.value = 'Hospital';
  addrInput.dispatchEvent({ type: 'input' });
  await h.advance(320); // start geocode request
  const inflightGeo = h.pendingFetches[h.pendingFetches.length - 1];
  host.scheduleZonePreview();
  await h.advance(180); // start preview request
  const inflightPreview = h.pendingFetches[h.pendingFetches.length - 1];
  // Also schedule another pending timer
  host.scheduleZonePreview();
  const countBeforeClose = h.pendingFetches.length;

  host.closeZonePicker();
  assert.equal(inflightGeo.aborted, true, 'closeZonePicker must cancel in-flight geocode request');
  assert.equal(inflightPreview.aborted, true, 'closeZonePicker must cancel in-flight preview request');
  assert.equal(modal.classList.contains('active'), false);
  assert.equal(h.modalEvents[h.modalEvents.length - 1].action, 'close');

  // Advancing past debounce timers after close must not trigger any new fetches
  await h.advance(500);
  assert.equal(h.pendingFetches.length, countBeforeClose, 'pending timers must not fire after closeZonePicker');

  // Apply button closes picker and invokes loadNearbyStops with current state
  host.openZonePicker();
  host._zonePickerState = { lat: 41.541, lon: 2.444, radius: 600, label: 'Centre' };
  applyBtn.dispatchEvent({ type: 'click' });
  assert.equal(modal.classList.contains('active'), false);
  assert.deepEqual(loadNearbyCalls, [{ lat: 41.541, lon: 2.444, label: 'Centre', radius: 600 }]);

  console.log('  ✓ zone picker controls, GPS secure-context guard, geocode debounce, preview, & close cancellation');
}

// ============================================================================
// 4. loadNearbyStops radius clamping, rendering, empty state, & error handling
// ============================================================================
async function testLoadNearbyStops() {
  const h = createHarness();
  const section = h.ensureEl('landing-nearby-section');
  const titleEl = h.ensureEl('nearby-zone-title');
  const grid = h.ensureEl('landing-nearby-grid');
  const host = h.createHost();

  // Radius clamped to minimum 100 m and persisted via TransitStore
  const pMin = host.loadNearbyStops(41.54, 2.44, 'Test Min', 25);
  assert.equal(host.activeNearbyZone.radius, 100);
  assert.equal(titleEl.textContent, 'Test Min · 100 m');
  assert.equal(section.style.display, 'block');
  assert.equal(section.scrolledIntoView, 1);
  assert.ok(grid.innerHTML.includes('loading-spinner-inline'));
  const restored = host.loadSavedNearbyZone();
  assert.deepEqual(plain(restored), { lat: 41.54, lon: 2.44, radius: 100, baseLabel: 'Test Min', labelKey: null, label: 'Test Min · 100 m' });

  const reqMin = h.pendingFetches[0];
  assert.match(reqMin.url, /radius=100&limit=24/);
  reqMin.resolveJson({ stops: [] });
  await pMin;
  assert.ok(grid.innerHTML.includes('Cap parada dins de 100 m'), 'empty stops must render empty state');

  // Radius clamped to maximum 10000 m (10 km) + full rendering of stops, pills, and departures
  const pMax = host.loadNearbyStops(41.54, 2.44, 'Gran Àrea', 25000);
  assert.equal(host.activeNearbyZone.radius, 10000);
  assert.equal(titleEl.textContent, 'Gran Àrea · 10 km');
  const reqMax = h.pendingFetches[1];
  assert.match(reqMax.url, /radius=10000&limit=24/);

  reqMax.resolveJson({
    stops: [
      {
        id: '101',
        code: '101',
        name: 'Plaça Tereses',
        agency: 'Mataró Bus',
        distanceMeters: 250,
        walkingMinutes: 3,
        lineId: '1',
        lines: [
          { id: '1', code: 'L1', color: '#ff00ff' },
          { id: '2', code: 'L2', color: '#804000' }
        ],
        departures: [
          { lineId: '1', destination: 'Cap a Hospital', minutesAway: 0 },
          { lineId: 'L2', destination: 'Cerdanyola', minutesAway: 1 },
          { lineId: '2', destination: 'Rocafonda', minutesAway: 7 },
          { lineId: '3', destination: 'Camí Ral', departureTime: '14:30' }
        ]
      },
      {
        id: '202',
        name: 'Estació Nord',
        distanceMeters: 1500,
        walkingMinutes: 18,
        lines: [{ id: '1', code: 'L1', color: '#ff00ff' }],
        departures: []
      }
    ]
  });
  await pMax;

  assert.equal(host.currentNearbyStops.length, 2);
  assert.ok(grid.innerHTML.includes('nearby-lines-summary'), 'must render unique line summary');
  assert.ok(grid.innerHTML.includes('2 línies a l&#x27;àrea:') || grid.innerHTML.includes("2 línies a l'àrea:"));
  assert.ok(grid.innerHTML.includes('Plaça Tereses'));
  assert.ok(grid.innerHTML.includes('Mataró Bus'));
  assert.ok(grid.innerHTML.includes('250 m'));
  assert.ok(grid.innerHTML.includes('1.5 km'));
  assert.ok(grid.innerHTML.includes('Ara'));
  assert.ok(grid.innerHTML.includes('1 min'));
  assert.ok(grid.innerHTML.includes('7 min'));
  assert.ok(grid.innerHTML.includes('14:30'));
  assert.ok(grid.innerHTML.includes('Fes clic per veure sortides completes'));

  // AbortError suppression when a newer request cancels the previous one
  const prevHtml = grid.innerHTML;
  const pAbort = host.loadNearbyStops(41.54, 2.44, 'Cancel Test', 500);
  const reqAbort = h.pendingFetches[2];
  reqAbort.rejectWith(makeAbortError());
  await pAbort;
  assert.equal(h.consoleErrors.length, 0, 'AbortError must not log console.error');
  assert.ok(!grid.innerHTML.includes('Error en carregar'), 'AbortError must not render error state');
  assert.ok(prevHtml.length > 0);

  // Non-abort network error renders error message & logs error
  const pErr = host.loadNearbyStops(41.54, 2.44, 'Error Test', 800);
  const reqErr = h.pendingFetches[3];
  reqErr.rejectWith(new Error('503 Unavailable'));
  await pErr;
  assert.ok(grid.innerHTML.includes('Error en carregar les parades properes.'));
  assert.equal(h.consoleErrors.length, 1);

  console.log('  ✓ loadNearbyStops radius clamping (100m-10000m), rendering, empty, AbortError, & error states');
}

(async () => {
  console.log('Running stopFeatures.js offline VM state tests...');
  await testFavoriteStopsAndHeaderBadge();
  await testFavoriteLines();
  await testZonePickerAndPreview();
  await testLoadNearbyStops();
  console.log('All stopFeatures.js offline VM state tests passed.');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
