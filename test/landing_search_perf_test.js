const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function createHarness(opts = {}) {
  const elements = new Map();
  const docListeners = new Map();
  const consoleErrors = [];
  const storageMap = new Map();

  function makeClassList() {
    const set = new Set();
    return {
      add(c) { set.add(c); },
      remove(c) { set.delete(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (set.has(c)) set.delete(c);
          else set.add(c);
        } else if (force) {
          set.add(c);
        } else {
          set.delete(c);
        }
      },
      contains(c) { return set.has(c); }
    };
  }

  function makeEl(id) {
    const listeners = new Map();
    const attrs = new Map();
    return {
      id,
      value: '',
      innerHTML: '',
      textContent: '',
      hidden: false,
      style: {},
      dataset: {},
      classList: makeClassList(),
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of listeners.get(ev.type) || []) fn(ev);
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      focus() {},
      contains() { return false; }
    };
  }

  // Deterministic virtual clock for setTimeout / setInterval
  let now = 0;
  let nextTimerId = 1;
  const timers = new Map();
  const intervals = new Map();

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + (Number(delay) || 0) });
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

  async function flushMicrotasks(rounds = 4) {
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

  const fetchLog = [];
  const defaultSearchDelay = opts.searchDelayMs ?? 300;
  const searchResponder = opts.searchResponder || (() => ({ success: true, results: [] }));

  function fakeFetch(url, fetchOpts = {}) {
    const entry = {
      url: String(url),
      signal: fetchOpts.signal || null,
      aborted: false,
      resolved: false
    };
    fetchLog.push(entry);

    if (entry.url.includes('/api/mataro/stops/departures')) {
      const parsed = new URL(entry.url, 'http://localhost');
      const ids = (parsed.searchParams.get('stopIds') || '').split(',').map(s => s.trim()).filter(Boolean);
      const data = {};
      for (const id of ids) {
        data[id] = {
          departures: [{ lineId: '1', lineCode: 'L1', minutesAway: 4, isRealTime: false, destination: 'Hospital' }]
        };
      }
      entry.resolved = true;
      return Promise.resolve({
        ok: true,
        json: async () => ({ success: true, data })
      });
    }

    if (entry.url.includes('/departures')) {
      entry.resolved = true;
      return Promise.resolve({
        ok: true,
        json: async () => ({
          data: {
            departures: [{ lineId: '1', lineCode: 'L1', minutesAway: 4, isRealTime: false, destination: 'Hospital' }]
          }
        })
      });
    }

    if (entry.url.includes('/api/search/stops')) {
      const parsed = new URL(entry.url, 'http://localhost');
      const q = parsed.searchParams.get('q') || '';
      return new Promise((resolve, reject) => {
        const sig = fetchOpts.signal;
        const makeAbortErr = () => {
          const err = new Error('The operation was aborted.');
          err.name = 'AbortError';
          return err;
        };
        if (sig && sig.aborted) {
          entry.aborted = true;
          return reject(makeAbortErr());
        }
        let timerId = null;
        const onAbort = () => {
          entry.aborted = true;
          if (timerId !== null) fakeClearTimeout(timerId);
          reject(makeAbortErr());
        };
        if (sig) sig.addEventListener('abort', onAbort, { once: true });
        timerId = fakeSetTimeout(() => {
          if (sig) sig.removeEventListener('abort', onAbort);
          entry.resolved = true;
          const payload = searchResponder(q, entry);
          resolve({ ok: true, json: async () => payload });
        }, defaultSearchDelay);
      });
    }

    entry.resolved = true;
    return Promise.resolve({ ok: true, json: async () => ({ success: true }) });
  }

  const documentObj = {
    title: '',
    hidden: false,
    documentElement: { setAttribute() {} },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    },
    createElement(tag) { return makeEl(`el-${tag}`); }
  };

  const sandbox = {
    console: {
      log() {},
      warn() {},
      error(...args) { consoleErrors.push(args.map(String).join(' ')); }
    },
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    setInterval: fakeSetInterval,
    clearInterval: fakeClearInterval,
    AbortController,
    URLSearchParams,
    Map,
    Set,
    Date,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    RegExp,
    Promise,
    encodeURIComponent,
    fetch: fakeFetch,
    localStorage: {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); }
    },
    navigator: { language: 'ca' },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/' },
    document: documentObj,
    window: null,
    ArriboI18n: opts.i18n || undefined
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = () => {};
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext([fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.activeLineId = null;
  app.activeDirection = '1';
  app.isTabVisible = true;
  app.targetStopsByLine = {};
  app.allStops = [];
  app.availableLines = opts.lines || [
    { id: '1', code: 'L1', name: 'Línia 1 - Circular Mataró', agency: 'Mataró Bus', agencyId: 'mataro' },
    { id: '2', code: 'L2', name: 'Línia 2 - Circular Mataró', agency: 'Mataró Bus', agencyId: 'mataro' }
  ];
  app.catalogAllLines = app.availableLines;
  app.availableOperators = opts.operators || [{ id: 'mataro', name: 'Mataró Bus' }];
  app.favoriteStops = opts.favoriteStops || [
    { id: '101', code: '101', name: 'Pl. de les Tereses', lines: ['1'] },
    { id: '102', code: '102', name: 'Estació Rodalies', lines: ['1', '2'] },
    { id: '103', code: '103', name: 'Hospital de Mataró', lines: ['2'] }
  ];
  app.favoriteLines = opts.favoriteLines || [];
  app.expandedGroups = new Set();
  app.landingFilter = 'all';
  app.landingSearch = '';
  app.landingSearchResults = null;
  app.globalSearchResults = null;
  app._landingSearchSeq = 0;
  app._globalSearchSeq = 0;
  app._landingSearchAbort = null;
  app._globalSearchAbort = null;
  app.landingSearchDebounceTimer = null;
  app.landingCatalogDebounceTimer = null;
  app.searchDebounceTimer = null;
  app.pollTimer = null;
  app.landingFavRefreshSec = 60;
  app._landingFavRefreshElapsed = 0;
  app.showTrainsInUI = true;
  app.renderLandingHeader = () => {};
  app.renderLandingFilterTabs = () => {};
  app.renderPickerFilterTabs = () => {};
  app.renderLinePickerHeader = () => {};
  app.renderLinePicker = () => {};
  app.resumeNetworkMap = () => {};
  app.switchLine = () => {};
  app.setTargetStop = () => {};
  app.mapController = { focusTargetStop() {} };

  app.setupLandingControls();
  app.setupGlobalSearch();

  return {
    app,
    document: documentObj,
    fetchLog,
    consoleErrors,
    advance,
    flushMicrotasks,
    countDepartures: () => fetchLog.filter(f => f.url.includes('/departures')).length,
    searchRequests: () => fetchLog.filter(f => f.url.includes('/api/search/stops'))
  };
}

async function run() {
  console.log('🧪 Testing landing search performance, favorites decoupling, and AbortController cancellation...');

  // 1. Landing view entry renders favorites once; renderLandingLines() does NOT re-fetch departures
  {
    const h = createHarness();
    h.app.showLandingView();
    await h.flushMicrotasks();
    assert.equal(h.countDepartures(), 1, 'showLandingView() should batch departures into 1 request for 3 favorite stops');
    const favGrid = h.document.getElementById('landing-favorites-grid');
    const snapshotHtml = favGrid.innerHTML;
    assert.ok(snapshotHtml.includes('Pl. de les Tereses'), 'favorite stops should be rendered on landing entry');
    const headerFavText = h.document.getElementById('header-favs-count-text').textContent;
    assert.ok(headerFavText.includes('3'), 'header favorites badge should show saved count');

    h.app.renderLandingLines();
    h.app.renderLandingLines();
    await h.flushMicrotasks();
    assert.equal(h.countDepartures(), 1, 'renderLandingLines() must not trigger additional departure fetches');
    assert.equal(favGrid.innerHTML, snapshotHtml, 'renderLandingLines() must not wipe #landing-favorites-grid');
    console.log('  ✓ showLandingView() renders favorites once; renderLandingLines() never re-fetches departures');
  }

  // 2. 5-character hero search: zero departure fetches, debounced catalog render, skipped redundant post-fetch render
  {
    const h = createHarness({ searchDelayMs: 300 });
    h.app.showLandingView();
    await h.flushMicrotasks();
    const initialDeps = h.countDepartures();
    assert.equal(initialDeps, 1);

    let renderCalls = 0;
    const origRender = h.app.renderLandingLines.bind(h.app);
    h.app.renderLandingLines = () => {
      renderCalls++;
      return origRender();
    };

    const heroInput = h.document.getElementById('landing-hero-search-input');
    for (const q of ['m', 'ma', 'mat', 'mata', 'matar']) {
      heroInput.value = q;
      heroInput.dispatchEvent({ type: 'input', target: heroInput });
      await h.advance(50);
    }
    assert.equal(renderCalls, 0, 'rapid 5-char typing must debounce renderLandingLines() instead of redrawing on every keystroke');

    await h.advance(500);
    assert.equal(h.countDepartures() - initialDeps, 0, '5-char hero typing must issue 0 departure fetches');
    assert.equal(h.searchRequests().length, 1, 'rapid 5-char typing should issue 1 /api/search/stops request');
    assert.equal(renderCalls, 1, 'post-fetch renderLandingLines() should be skipped when stop results did not change');
    assert.equal(h.consoleErrors.length, 0, 'no console errors expected');
    console.log('  ✓ fast 5-character hero search: 0 departure fetches, 1 catalog render, 1 stop search');
  }

  // 3. Overlapping hero searches abort stale /api/search/stops requests cleanly and re-render when stops change
  {
    const h = createHarness({
      searchDelayMs: 300,
      searchResponder: (q) => ({
        success: true,
        results: q === 'matar'
          ? [{ type: 'stop', stopId: '201', stopName: 'Mataró Centre', lineId: '1', lineCode: 'L1' }]
          : []
      })
    });
    const heroInput = h.document.getElementById('landing-hero-search-input');
    for (const q of ['m', 'ma', 'mat', 'mata', 'matar']) {
      heroInput.value = q;
      heroInput.dispatchEvent({ type: 'input', target: heroInput });
      await h.advance(200);
    }
    await h.advance(500);

    const searches = h.searchRequests();
    assert.equal(searches.length, 5, 'slow typing (200ms/char) triggers 5 search requests');
    const aborted = searches.filter(r => r.aborted);
    assert.equal(aborted.length, 4, 'all 4 earlier in-flight /api/search/stops requests must be aborted');
    assert.equal(searches[4].aborted, false, 'final search request must not be aborted');
    assert.equal(searches[4].resolved, true, 'final search request must resolve');
    assert.equal(h.countDepartures(), 0, '0 departure fetches during slow 5-char hero search');
    assert.equal(h.consoleErrors.length, 0, 'AbortError must be ignored without console.error');
    const containerHtml = h.document.getElementById('landing-lines-container').innerHTML;
    assert.ok(containerHtml.includes('Mataró Centre'), 'catalog should render stop results when stops list changes');
    console.log('  ✓ slow 5-character hero search: 4/4 stale /api/search/stops aborted, 0 departure fetches, 0 AbortError logs');
  }

  // 4. 1-character query keeps large operator groups collapsed at GROUP_PREVIEW (8), honors manual expand, uncollapses at 2+ chars
  {
    const bigLines = Array.from({ length: 12 }, (_, i) => ({
      id: `r${i + 1}`,
      code: `R${i + 1}`,
      name: `Rodalies R${i + 1}`,
      agency: 'Rodalies',
      agencyId: 'rodalies'
    }));
    const h = createHarness({
      lines: bigLines,
      operators: [{ id: 'rodalies', name: 'Rodalies' }]
    });
    const container = h.document.getElementById('landing-lines-container');

    // 1-character query stays collapsed at 8 cards
    h.app.landingSearch = 'r';
    h.app.renderLandingLines();
    const cards1Char = (container.innerHTML.match(/class="landing-line-card"/g) || []).length;
    assert.equal(cards1Char, 8, '1-character query must cap unexpanded operator group at GROUP_PREVIEW (8)');
    assert.ok(container.innerHTML.includes('btn-expand-landing-group'), '1-character query must keep expand button');

    // Clicking .btn-expand-landing-group honors expandedGroups even for 1-char query
    container.dispatchEvent({
      type: 'click',
      preventDefault() {},
      target: {
        closest(sel) {
          if (sel === '.btn-expand-landing-group') {
            return { getAttribute: (k) => (k === 'data-group-id' ? 'op:rodalies' : null) };
          }
          return null;
        }
      }
    });
    const cardsExpanded = (container.innerHTML.match(/class="landing-line-card"/g) || []).length;
    assert.equal(cardsExpanded, 12, 'manual expand must show all 12 lines even on a 1-character query');

    // Reset expandedGroups and verify 2-character query uncollapses automatically
    h.app.expandedGroups.clear();
    h.app.landingSearch = 'ro';
    h.app.renderLandingLines();
    const cards2Char = (container.innerHTML.match(/class="landing-line-card"/g) || []).length;
    assert.equal(cards2Char, 12, '2-character query must uncollapse matching operator group');
    console.log('  ✓ 1-char query stays collapsed at 8, honors manual expand, and 2-char query uncollapses');
  }

  // 5. Clearing via backspace, clearBtn, and result selection cancels pending timers and aborts in-flight fetches
  {
    const h = createHarness({
      searchDelayMs: 300,
      searchResponder: () => ({
        success: true,
        results: [{ type: 'stop', stopId: '301', stopName: 'Late Stop', lineId: '1', lineCode: 'L1' }]
      })
    });
    const heroInput = h.document.getElementById('landing-hero-search-input');
    const clearBtn = h.document.getElementById('btn-landing-search-clear');
    const dropdown = h.document.getElementById('landing-search-results-dropdown');
    const container = h.document.getElementById('landing-lines-container');

    // 5a: Backspace to empty while fetch is in flight
    heroInput.value = 'ma';
    heroInput.dispatchEvent({ type: 'input', target: heroInput });
    await h.advance(200); // fetch started, not resolved yet
    assert.equal(h.searchRequests().length, 1);
    heroInput.value = '';
    heroInput.dispatchEvent({ type: 'input', target: heroInput });
    assert.equal(h.searchRequests()[0].aborted, true, 'emptying hero input must abort in-flight fetch');
    await h.advance(400);
    assert.ok(!container.innerHTML.includes('Late Stop'), 'late response must not overwrite cleared catalog');

    // 5b: clearBtn click while fetch is in flight
    heroInput.value = 'ma';
    heroInput.dispatchEvent({ type: 'input', target: heroInput });
    await h.advance(200); // second fetch in flight
    assert.equal(h.searchRequests().length, 2);
    clearBtn.dispatchEvent({ type: 'click', preventDefault() {} });
    assert.equal(h.searchRequests()[1].aborted, true, 'clearBtn click must abort in-flight fetch');
    await h.advance(400);
    assert.equal(h.app.landingSearch, '', 'clearBtn must leave landingSearch empty');
    assert.ok(!dropdown.classList.contains('active'), 'dropdown must stay closed after clearBtn');

    // 5c: Result selection aborts in-flight hero and global searches
    heroInput.value = 'ma';
    heroInput.dispatchEvent({ type: 'input', target: heroInput });
    const globalInput = h.document.getElementById('global-search-input');
    globalInput.value = 'ma';
    globalInput.dispatchEvent({ type: 'input', target: globalInput });
    await h.advance(200); // both fetches in flight (indices 2 and 3)
    assert.equal(h.searchRequests().length, 4);

    // Wire delegation once via renderSearchResults, then click a result item
    h.app.renderSearchResults([{ isLine: true, lineId: '1', lineCode: 'L1', lineName: 'Línia 1' }], dropdown, heroInput);
    dropdown.dispatchEvent({
      type: 'click',
      preventDefault() {},
      target: {
        closest(sel) {
          if (sel === '.search-result-item') {
            return {
              getAttribute(k) {
                if (k === 'data-type') return 'line';
                if (k === 'data-line-id') return '1';
                return null;
              }
            };
          }
          return null;
        }
      }
    });
    assert.equal(h.searchRequests()[2].aborted, true, 'result selection must abort in-flight hero search');
    assert.equal(h.searchRequests()[3].aborted, true, 'result selection must abort in-flight global search');
    console.log('  ✓ backspace, clearBtn, and result selection abort in-flight searches cleanly');
  }

  // 6. Global search aborts stale requests on subsequent input and empty input
  {
    const h = createHarness({ searchDelayMs: 300 });
    const globalInput = h.document.getElementById('global-search-input');
    globalInput.value = 'ho';
    globalInput.dispatchEvent({ type: 'input', target: globalInput });
    await h.advance(200);
    globalInput.value = 'hos';
    globalInput.dispatchEvent({ type: 'input', target: globalInput });
    await h.advance(200);
    globalInput.value = '';
    globalInput.dispatchEvent({ type: 'input', target: globalInput });
    await h.advance(400);

    const searches = h.searchRequests();
    assert.equal(searches.length, 2);
    assert.equal(searches[0].aborted, true, 'first global search must be aborted on new input');
    assert.equal(searches[1].aborted, true, 'second global search must be aborted on empty input');
    assert.equal(h.consoleErrors.length, 0, 'global search must ignore AbortError');
    console.log('  ✓ global search aborts stale requests on new input and empty input');
  }

  // 7. Language switch, favorite toggles, and visible-only periodic landing refresh
  {
    let activeLang = 'ca';
    const dicts = {
      ca: {
        'landing.stopsMany': '{n} parades',
        'landing.stopsOne': '1 parada',
        'landing.favCode': 'Parada #{code}',
        'landing.favRemove': 'Treure de preferides',
        'landing.favLoading': 'Carregant...',
        'fav.scheduled': 'Horari',
        'common.destination': 'Destinació',
        'stopFeat.favCount': 'Preferides ({n})'
      },
      en: {
        'landing.stopsMany': '{n} stops',
        'landing.stopsOne': '1 stop',
        'landing.favCode': 'Stop #{code}',
        'landing.favRemove': 'Remove from favorites',
        'landing.favLoading': 'Loading...',
        'fav.scheduled': 'Scheduled',
        'common.destination': 'Destination',
        'stopFeat.favCount': 'Favourites ({n})'
      }
    };
    const mockI18n = {
      get lang() { return activeLang; },
      t(key, vars) {
        const s = dicts[activeLang]?.[key] ?? key;
        return vars ? s.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m)) : s;
      }
    };

    const h = createHarness({ i18n: mockI18n });
    h.app.showLandingView();
    await h.flushMicrotasks();
    assert.equal(h.countDepartures(), 1);
    assert.ok(h.document.getElementById('landing-favorites-grid').innerHTML.includes('Treure de preferides'));
    assert.ok(h.document.getElementById('fav-arrivals-101').innerHTML.includes('Horari'));

    // Language switch redraws favorite cards and cached departures in the new language with 0 extra fetches
    activeLang = 'en';
    h.document.dispatchEvent({ type: 'arribo:lang', detail: { lang: 'en' } });
    await h.flushMicrotasks();
    assert.equal(h.countDepartures(), 1, 'arribo:lang must reuse cached favorite departures without re-fetching');
    assert.ok(h.document.getElementById('landing-favorites-grid').innerHTML.includes('Remove from favorites'), 'arribo:lang should re-render favorite card labels in new language');
    assert.ok(h.document.getElementById('fav-arrivals-101').innerHTML.includes('Scheduled'), 'arribo:lang should re-render cached arrival badges in new language');

    // Favorite stop toggle add fetches only the newly added uncached stop
    h.app.toggleFavoriteStop('104', 'Parc Central', ['1']);
    await h.flushMicrotasks();
    assert.equal(h.app.favoriteStops.length, 4);
    assert.equal(h.countDepartures(), 2, 'toggleFavoriteStop add should fetch only uncached stop in 1 request');
    const lastDepUrl = h.fetchLog.filter(f => f.url.includes('/departures')).at(-1).url;
    assert.equal(decodeURIComponent(lastDepUrl.split('stopIds=')[1]), '104', 'toggle add fetches only uncached stop 104');

    // Favorite stop toggle remove reuses cache with 0 extra requests
    h.app.toggleFavoriteStop('104');
    await h.flushMicrotasks();
    assert.equal(h.app.favoriteStops.length, 3);
    assert.equal(h.countDepartures(), 2, 'toggleFavoriteStop remove must reuse cache with 0 extra requests');
    h.app.toggleFavoriteStop('104', 'Parc Central', ['1']);
    await h.flushMicrotasks();
    assert.equal(h.app.favoriteStops.length, 4);
    assert.equal(h.countDepartures(), 3);

    // Favorite line toggle updates favorite lines and header badge directly
    h.app.toggleFavoriteLine('1');
    assert.equal(h.app.favoriteLines.length, 1);
    assert.ok(h.document.getElementById('landing-favorite-lines-grid').innerHTML.includes('L1'), 'toggleFavoriteLine should render favorite lines');
    assert.ok(h.document.getElementById('header-favs-count-text').textContent.includes('5'), 'header badge should reflect 4 stops + 1 line');

    // Periodic refresh only runs on visible landing views (and batches all favorites into 1 request)
    h.app.startAutoRefresh();
    h.app.isTabVisible = false;
    await h.advance(120000);
    assert.equal(h.countDepartures(), 3, 'hidden tab must not refresh landing favorites');

    h.app.isTabVisible = true;
    h.app.activeLineId = '1';
    await h.advance(60000);
    assert.equal(h.countDepartures(), 3, 'active line view must not refresh landing favorites');

    h.app.activeLineId = null;
    h.app._landingFavRefreshElapsed = 0;
    await h.advance(60000);
    assert.equal(h.countDepartures(), 4, 'visible landing view should periodically refresh favorite stop departures in 1 batched request');
    clearInterval(h.app.pollTimer);
    console.log('  ✓ language switch, favorite toggles, and visible-only periodic refresh all work');
  }

  // 7. Batch request count scaling: ceil(K / 50) for 10 and 60 favorite stops
  for (const k of [10, 60]) {
    const stops = Array.from({ length: k }, (_, i) => ({
      id: String(500 + i),
      code: String(500 + i),
      name: `Stop ${500 + i}`,
      lines: ['1']
    }));
    const expectedBatches = Math.ceil(k / 50);
    const h = createHarness({ favoriteStops: stops });
    h.app.showLandingView();
    await h.flushMicrotasks();
    assert.equal(h.countDepartures(), expectedBatches, `${k} favorite stops boot should issue ${expectedBatches} batch request(s)`);

    // Removing a stop reuses cache -> 0 new requests
    const removedStop = { ...stops[0] };
    h.app.toggleFavoriteStop(removedStop.id);
    await h.flushMicrotasks();
    assert.equal(h.countDepartures(), expectedBatches, `${k} stops: removing 1 favorite must issue 0 requests`);

    // Adding back 1 uncached stop -> 1 request for that stop only
    h.app.toggleFavoriteStop(removedStop.id, removedStop.name, removedStop.lines);
    await h.flushMicrotasks();
    assert.equal(h.countDepartures(), expectedBatches + 1, `${k} stops: adding 1 favorite must issue 1 request`);

    // 60-second periodic refresh -> ceil(K / 50) requests
    h.app.startAutoRefresh();
    h.app._landingFavRefreshElapsed = 0;
    await h.advance(60000);
    assert.equal(h.countDepartures(), expectedBatches * 2 + 1, `${k} stops: 60s refresh should issue ${expectedBatches} batch request(s)`);
    clearInterval(h.app.pollTimer);
  }
  console.log('  ✓ batch scaling verified for 10 (1 req) and 60 (2 reqs) favorite stops across boot, toggle, and 60s refresh');

  // 8. O(1) catalog lookup maps: exact match, gencat_bus legacy unique vs ambiguous fallback, first-match precedence, and lazy rebuild
  {
    const avail = [
      { id: '1', code: 'L1', name: 'First L1', agencyId: 'mataro' },
      { id: '2', code: 'L1', name: 'Duplicate code L1', agencyId: 'mataro' },
      { id: '3', code: 'C3', name: 'Line 3', agencyId: 'mataro' }
    ];
    const catalog = [
      { id: 'r1', lineRef: 'renfe_rodalies:R1', code: 'R1', name: 'First R1', agencyId: 'renfe_rodalies', openable: true },
      { id: 'r1-dup', lineRef: 'renfe_rodalies:R1', code: 'R1', name: 'Second R1', agencyId: 'renfe_rodalies', openable: true },
      { id: 'gb-e11', lineRef: 'gencat_bus:1234', code: 'e11.1', name: 'Unique Gencat Bus', agencyId: 'gencat_bus', openable: true },
      { id: 'gb-amb1', lineRef: 'gencat_bus:2001', code: 'C10', name: 'Ambiguous 1', agencyId: 'gencat_bus', openable: true },
      { id: 'gb-amb2', lineRef: 'gencat_bus:2002', code: 'c10', name: 'Ambiguous 2', agencyId: 'gencat_bus', openable: true }
    ];
    const h = createHarness({
      lines: avail,
      operators: [
        { id: 'mataro', name: 'Mataró Bus' },
        { id: 'renfe_rodalies', name: 'Rodalies' },
        { id: 'gencat_bus', name: 'Bus Interurbà' }
      ]
    });
    h.app.catalogAllLines = catalog;
    h.app._rebuildCatalogCaches();

    // Exact match + case-insensitive + first-match precedence
    assert.equal(h.app.railCatalogLine('RENFE_RODALIES:r1')?.name, 'First R1', 'railCatalogLine must preserve first-match precedence');
    assert.equal(h.app.catalogLine('renfe_rodalies:R1')?.name, 'First R1');
    assert.equal(h.app.catalogLine('L1')?.name, 'First L1', 'catalogLine must preserve first-match precedence');
    assert.equal(h.app.catalogLine('3')?.name, 'Line 3');
    assert.equal(h.app.catalogLine('c3')?.name, 'Line 3');

    // gencat_bus legacy code fallback: unique returns match, 2+ returns undefined
    assert.equal(h.app.railCatalogLine('gencat_bus:E11.1')?.name, 'Unique Gencat Bus');
    assert.equal(h.app.railCatalogLine('gencat_bus:C10'), undefined, 'ambiguous gencat_bus legacy code must return undefined');

    // Lazy rebuild on direct length mutation outside _rebuildCatalogCaches
    h.app.catalogAllLines.push({ id: 's1', lineRef: 'fgc:S1', code: 'S1', name: 'FGC S1', agencyId: 'fgc', openable: true });
    assert.equal(h.app.railCatalogLine('fgc:s1')?.name, 'FGC S1', 'length mutation must trigger lazy catalog map rebuild');
    h.app.availableLines.push({ id: '9', code: 'L9', name: 'Line 9', agencyId: 'mataro' });
    assert.equal(h.app.catalogLine('L9')?.name, 'Line 9', 'length mutation must trigger lazy availableLines map rebuild');

    // Lazy rebuild on direct array reassignment outside _rebuildCatalogCaches
    h.app.catalogAllLines = [
      { id: 'r2', lineRef: 'renfe_rodalies:R2', code: 'R2', name: 'New R2', agencyId: 'renfe_rodalies', openable: true }
    ];
    assert.equal(h.app.railCatalogLine('renfe_rodalies:R1'), undefined, 'reassignment must evict stale catalog entries');
    assert.equal(h.app.railCatalogLine('renfe_rodalies:R2')?.name, 'New R2');

    h.app.availableLines = [{ id: '8', code: 'L8', name: 'Only L8', agencyId: 'mataro' }];
    assert.equal(h.app.catalogLine('L1'), undefined, 'reassignment must evict stale availableLines entries');
    assert.equal(h.app.catalogLine('8')?.name, 'Only L8');
    console.log('  ✓ O(1) catalog lookup maps preserve precedence, gencat_bus ambiguity, and lazy cache invalidation');
  }

  // 9. Progressive "Show more" pagination caps expanded and 2+ char search groups at 40 cards per batch and resets on query change
  {
    const manyLines = Array.from({ length: 105 }, (_, i) => ({
      id: `gb${i + 1}`,
      lineRef: `gencat_bus:${i + 1}`,
      code: `B${i + 1}`,
      name: `Bus Route ${i + 1}`,
      agency: 'Bus Interurbà',
      agencyId: 'gencat_bus',
      openable: true
    }));
    const h = createHarness({
      lines: [],
      operators: [{ id: 'gencat_bus', name: 'Bus Interurbà' }],
      i18n: {
        t(k, v) {
          if (k === 'landing.showMoreLines') return `Show more (${v.n} remaining)`;
          if (k === 'landing.showAllLines') return `Show all ${v.n} lines`;
          return k;
        }
      }
    });
    h.app.catalogAllLines = manyLines;
    h.app._rebuildCatalogCaches();
    const container = h.document.getElementById('landing-lines-container');
    const clickExpand = () => container.dispatchEvent({
      type: 'click',
      preventDefault() {},
      target: {
        closest(sel) {
          if (sel === '.btn-expand-landing-group') {
            return { getAttribute: (k) => (k === 'data-group-id' ? 'op:gencat_bus' : null) };
          }
          return null;
        }
      }
    });
    const countCards = () => (container.innerHTML.match(/class="landing-line-card"/g) || []).length;

    // Collapsed starts at 8
    h.app.landingSearch = '';
    h.app.renderLandingLines();
    assert.equal(countCards(), 8, 'large unexpanded group starts at GROUP_PREVIEW (8)');
    assert.ok(container.innerHTML.includes('Show more (97 remaining)'));

    // Progressive clicks: 8 -> 40 -> 80 -> 105 (no button left)
    clickExpand();
    assert.equal(countCards(), 40, 'first expand reveals first batch of 40');
    assert.ok(container.innerHTML.includes('Show more (65 remaining)'));

    clickExpand();
    assert.equal(countCards(), 80, 'second click reveals 80 cards');
    assert.ok(container.innerHTML.includes('Show more (25 remaining)'));

    clickExpand();
    assert.equal(countCards(), 105, 'third click reveals all 105 cards');
    assert.ok(!container.innerHTML.includes('btn-expand-landing-group'), 'button disappears when all cards are visible');

    // Broad 2+ char search resets pagination and caps initial batch at 40
    h.app.expandedGroups.clear();
    h.app.landingSearch = 'bu';
    h.app.renderLandingLines();
    assert.equal(countCards(), 40, '2+ char search must cap initial batch at 40');
    assert.ok(container.innerHTML.includes('Show more (65 remaining)'));

    clickExpand();
    assert.equal(countCards(), 80, 'Show more during search advances to 80');

    // Changing search query resets pagination back to 40
    h.app.landingSearch = 'bus';
    h.app.renderLandingLines();
    assert.equal(countCards(), 40, 'changing search query must reset pagination limit to 40');

    // Clearing search query resets back to collapsed 8 (since expandedGroups was cleared)
    h.app.landingSearch = '';
    h.app.renderLandingLines();
    assert.equal(countCards(), 8, 'clearing search query returns unexpanded group to 8-card preview');
    console.log('  ✓ progressive Show more pagination caps expanded/search groups at 40 and resets on query change');
  }

  // Multi-token line search matches code/id + city/operator in any order
  {
    const h = createHarness({});
    const l1 = { id: '1', code: 'L1', name: 'Circular', agency: 'Mataró Bus' };
    const l10 = { id: '10', code: 'L10', name: 'Express Nord', agency: 'Mataró Bus' };
    const c10 = { id: 'moventis:C-10', code: 'C-10', name: 'Mataró - Barcelona', agency: 'Moventis' };
    for (const q of ['1 mataro', 'l1 mataro', 'mataro l1', 'mataro 1', 'linia 1 mataro']) {
      const { matches } = h.app._buildLineSearchMatcher(q);
      assert.equal(matches(l1), true, `${q} must match Mataró L1`);
      assert.equal(matches(l10), false, `${q} must not match L10`);
      assert.equal(matches(c10), false, `${q} must not match C-10`);
    }
    const { matches: mMov } = h.app._buildLineSearchMatcher('c10 mataro');
    assert.equal(mMov(c10), true, 'c10 mataro must match Moventis C-10');
    assert.equal(mMov(l1), false, 'c10 mataro must not match Mataró L1');
    console.log('  ✓ multi-token line search matches code/id + city/operator in any order');
  }

  console.log('🎉 ALL LANDING SEARCH PERFORMANCE & ABORT TESTS PASSED!');
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
