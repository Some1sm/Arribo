const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function buildSyntheticCatalog(totalLines, opCount) {
  const operators = Array.from({ length: opCount }, (_, i) => ({
    id: `op${i + 1}`,
    name: `Operador ${i + 1}`,
    shortName: `Op${i + 1}`,
    mode: i < 2 ? 'rail' : 'bus',
    lineCount: 0
  }));
  const cities = ['Barcelona', 'Mataró', 'Girona', 'Sarrià', 'Sabadell', 'Terrassa', 'Lleida', 'Granollers'];
  const lines = [];
  for (let i = 0; i < totalLines; i++) {
    const op = operators[i % opCount];
    op.lineCount++;
    const c1 = cities[i % cities.length];
    const c2 = cities[(i + 3) % cities.length];
    lines.push({
      id: `${op.id}:L${i + 1}`,
      lineRef: `${op.id}:L${i + 1}`,
      openable: true,
      trackable: false,
      code: `${op.mode === 'rail' ? 'R' : 'B'}${(i % 99) + 1}`,
      name: `Línia ${i + 1} - ${c1} — ${c2}`,
      agency: op.name,
      agencyId: op.id,
      mode: op.mode
    });
  }
  return { operators, lines };
}

function createHarness(opts = {}) {
  const elements = new Map();
  const docListeners = new Map();
  const consoleErrors = [];
  let normalizeCalls = 0;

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
      placeholder: '',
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

  // Deterministic virtual clock for setTimeout / clearTimeout
  let now = 0;
  let nextTimerId = 1;
  const timers = new Map();

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + (Number(delay) || 0) });
    return id;
  }

  function fakeClearTimeout(id) {
    timers.delete(id);
  }

  function advance(ms) {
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
    }
    now = target;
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
    setInterval() { return 1; },
    clearInterval() {},
    encodeURIComponent,
    localStorage: { getItem() { return null; }, setItem() {} },
    navigator: { language: 'ca' },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/' },
    document: documentObj,
    window: null,
    ArriboI18n: opts.i18n || undefined,
    __incNormalize() { normalizeCalls++; }
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = () => {};
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  vm.runInContext(`
    const _origNorm = String.prototype.normalize;
    String.prototype.normalize = function (...args) {
      __incNormalize();
      return _origNorm.apply(this, args);
    };
  `, sandbox);
  fl.loadSharedUtils(sandbox);
  fl.runFilesInContext([fl.STOP_FEATURES_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.activeLineId = opts.activeLineId || null;
  app.availableLines = opts.availableLines || [];
  app.catalogAllLines = opts.catalogAllLines || [];
  app.availableOperators = opts.operators || [];
  app.favoriteLines = [];
  app.expandedGroups = new Set();
  app.linePickerFilter = 'all';
  app.linePickerSearch = '';
  app.renderLandingHeader = () => {};
  app.renderLandingFilterTabs = () => {};
  app.renderPickerFilterTabs = () => {};
  app.loadNetworkRailRoutes = () => {};
  app._openModalBackdrop = (backdrop) => { backdrop?.classList.add('active'); };
  app._closeModalBackdrop = (backdrop) => { backdrop?.classList.remove('active'); };
  app.switchLine = () => {};

  if (opts.applyCatalog !== false) {
    app.applyCatalog();
  }
  app.setupLinePicker();

  return {
    app,
    document: documentObj,
    consoleErrors,
    advance,
    getNormalizeCalls: () => normalizeCalls,
    resetNormalizeCalls: () => { normalizeCalls = 0; },
    pendingTimers: () => timers.size
  };
}

function run() {
  console.log('🧪 Testing line picker debouncing, pre-folded search keys, Map grouping, and preview caps...');

  // 1. Rapid keystrokes debounce renderLinePicker (120ms), clearing renders immediately, close & filter tab cancel pending timers
  {
    const { operators, lines } = buildSyntheticCatalog(120, 4);
    const h = createHarness({ catalogAllLines: lines, operators });
    let renderCalls = 0;
    const origRender = h.app.renderLinePicker.bind(h.app);
    h.app.renderLinePicker = (...args) => {
      renderCalls++;
      return origRender(...args);
    };

    h.app.openLinePicker();
    assert.equal(renderCalls, 1, 'openLinePicker() should render once');

    const input = h.document.getElementById('line-picker-search-input');
    for (const q of ['b', 'ba', 'bar', 'barc', 'barce']) {
      input.value = q;
      input.dispatchEvent({ type: 'input', target: input });
      h.advance(50);
    }
    assert.equal(renderCalls, 1, 'rapid 5-char typing must debounce renderLinePicker() instead of redrawing on every keystroke');

    h.advance(120);
    assert.equal(renderCalls, 2, 'debounced renderLinePicker() must fire once after 120ms pause');

    // Clearing the input must render immediately without waiting for debounce
    input.value = '';
    input.dispatchEvent({ type: 'input', target: input });
    assert.equal(renderCalls, 3, 'clearing input must render immediately');
    assert.equal(h.pendingTimers(), 0, 'clearing input must not leave a pending debounce timer');

    // Closing modal cancels any pending debounce timer so stale renders cannot run
    input.value = 'girona';
    input.dispatchEvent({ type: 'input', target: input });
    assert.equal(h.pendingTimers(), 1, 'non-empty input should schedule 1 debounce timer');
    h.app.closeLinePicker();
    assert.equal(h.pendingTimers(), 0, 'closeLinePicker() must cancel pending debounce timer');
    h.advance(200);
    assert.equal(renderCalls, 3, 'cancelled timer must not trigger stale renderLinePicker() after close');

    // Switching a filter tab cancels any pending debounce timer
    h.app.openLinePicker();
    renderCalls = 0;
    input.value = 'barce';
    input.dispatchEvent({ type: 'input', target: input });
    assert.equal(h.pendingTimers(), 1);
    const tab = {
      getAttribute: (k) => (k === 'data-city' ? 'op:op1' : null),
      classList: { toggle() {} },
      setAttribute() {}
    };
    const filterTabs = h.document.getElementById('line-picker-filter-tabs');
    filterTabs.dispatchEvent({
      type: 'click',
      preventDefault() {},
      target: { closest: (sel) => (sel === '[data-city]' ? tab : null) }
    });
    assert.equal(renderCalls, 1, 'clicking filter tab should render immediately');
    assert.equal(h.pendingTimers(), 0, 'clicking filter tab must cancel pending debounce timer');
    h.advance(200);
    assert.equal(renderCalls, 1, 'stale debounced render must not overwrite filter tab selection');
    console.log('  ✓ rapid keystrokes debounce at 120ms, clear renders immediately, close & tab switch cancel timers');
  }

  // 2. Capped initial previews (GROUP_PREVIEW = 8), full count in title, click expansion, reset on open, uncollapse on op:<id> or 2+ chars
  {
    const { operators, lines } = buildSyntheticCatalog(36, 3); // 12 lines per operator
    const h = createHarness({ catalogAllLines: lines, operators });
    const container = h.document.getElementById('line-picker-container');

    h.app.openLinePicker();
    const initialCards = (container.innerHTML.match(/class="line-grid-card /g) || []).length;
    assert.equal(initialCards, 24, 'initial open with 3 operators of 12 lines must cap each at GROUP_PREVIEW=8 (24 total)');
    assert.ok(container.innerHTML.includes('Operador 1 (12)'), 'collapsed group title must preserve full line count');
    const expandBtns = (container.innerHTML.match(/btn-expand-picker-group/g) || []).length;
    assert.equal(expandBtns, 3, 'each collapsed operator group must render an expand button');

    // 1-character query still keeps large groups collapsed at 8
    h.app.linePickerSearch = 'l';
    h.app.renderLinePicker();
    const cards1Char = (container.innerHTML.match(/class="line-grid-card /g) || []).length;
    assert.equal(cards1Char, 24, '1-character query must stay capped at GROUP_PREVIEW=8 per operator');

    // Clicking .btn-expand-picker-group expands that operator group
    container.dispatchEvent({
      type: 'click',
      preventDefault() {},
      target: {
        closest(sel) {
          if (sel === '.btn-expand-picker-group') {
            return { getAttribute: (k) => (k === 'data-group-id' ? 'op:op1' : null) };
          }
          return null;
        }
      }
    });
    const cardsAfterExpand = (container.innerHTML.match(/class="line-grid-card /g) || []).length;
    assert.equal(cardsAfterExpand, 28, 'expanding op1 must show all 12 of op1 plus 8 each for op2 & op3 (28 total)');

    // Re-opening modal resets expanded groups back to collapsed
    h.app.openLinePicker();
    const cardsReopened = (container.innerHTML.match(/class="line-grid-card /g) || []).length;
    assert.equal(cardsReopened, 24, 'openLinePicker() must reset expanded groups');

    // Selecting a single operator tab (op:op1) shows all matching lines without expand click
    h.app.linePickerFilter = 'op:op1';
    h.app.renderLinePicker();
    const cardsSingleOp = (container.innerHTML.match(/class="line-grid-card /g) || []).length;
    assert.equal(cardsSingleOp, 12, 'selecting op:op1 must show all 12 lines without requiring expand');
    assert.ok(!container.innerHTML.includes('btn-expand-picker-group'), 'single operator tab must not render expand button');

    // 2+ character query with cityFilter='all' uncollapses matching groups automatically
    h.app.linePickerFilter = 'all';
    h.app.linePickerSearch = 'li';
    h.app.renderLinePicker();
    const cards2Char = (container.innerHTML.match(/class="line-grid-card /g) || []).length;
    assert.equal(cards2Char, 36, '2+ character query must show all matching lines without collapsing');
    console.log('  ✓ GROUP_PREVIEW=8 caps initial DOM, click expands, open resets, op:<id> & 2+ chars uncollapse');
  }

  // 3. Accent-insensitive, compact-code, and 'linia ' search semantics (both indexed via applyCatalog and lazy fallback)
  {
    const sampleLines = [
      { id: '1', code: 'L1', name: 'Circular Mataró', agency: 'Mataró Bus', agencyId: 'mataro' },
      { id: 'fgc:L6', lineRef: 'fgc:L6', openable: true, code: 'L6', name: 'Sarrià — Pl. Catalunya', agency: 'FGC', agencyId: 'fgc' },
      { id: 'rod:R1', lineRef: 'rod:R1', openable: true, code: 'R1', name: 'Molins de Rei - Maçanet', agency: 'Rodalies', agencyId: 'rodalies' }
    ];
    const sampleOps = [
      { id: 'mataro', name: 'Mataró Bus' },
      { id: 'fgc', name: 'FGC' },
      { id: 'rodalies', name: 'Rodalies' }
    ];

    for (const useApplyCatalog of [true, false]) {
      const h = createHarness({
        availableLines: [sampleLines[0]],
        catalogAllLines: sampleLines.slice(1),
        operators: sampleOps,
        applyCatalog: useApplyCatalog
      });
      const container = h.document.getElementById('line-picker-container');

      // Accent-insensitive name match
      h.app.linePickerSearch = 'sarria';
      h.app.renderLinePicker();
      assert.ok(container.innerHTML.includes('data-line-id="fgc:L6"'), `sarria must match Sarrià (applyCatalog=${useApplyCatalog})`);
      assert.ok(!container.innerHTML.includes('data-line-id="1"'));

      // Compact code match
      h.app.linePickerSearch = 'l 1';
      h.app.renderLinePicker();
      assert.ok(container.innerHTML.includes('data-line-id="1"'), `l 1 must match L1 (applyCatalog=${useApplyCatalog})`);
      assert.ok(!container.innerHTML.includes('data-line-id="fgc:L6"'));

      // 'linia ' prefix match
      h.app.linePickerSearch = 'línia r1';
      h.app.renderLinePicker();
      assert.ok(container.innerHTML.includes('data-line-id="rod:R1"'), `línia r1 must match R1 (applyCatalog=${useApplyCatalog})`);
      assert.ok(!container.innerHTML.includes('data-line-id="1"'));
    }

    // Mutating availableLines/catalogAllLines after applyCatalog() without re-calling applyCatalog() still works via lazy fallback
    const h = createHarness({
      availableLines: [sampleLines[0]],
      catalogAllLines: [],
      operators: sampleOps,
      applyCatalog: true
    });
    h.app.catalogAllLines = [sampleLines[1], sampleLines[2]];
    h.app.linePickerSearch = 'macanet';
    h.app.renderLinePicker();
    const html = h.document.getElementById('line-picker-container').innerHTML;
    assert.ok(html.includes('data-line-id="rod:R1"'), 'lazy fallback must match lines added after applyCatalog()');
    console.log('  ✓ accent-insensitive, compact-code, "linia " prefix, and lazy fallback search semantics verified');
  }

  // 4. openLinePicker() shares grouping between header and body; linesByOperator preserves catalog order
  {
    const { operators, lines } = buildSyntheticCatalog(40, 4);
    const h = createHarness({ catalogAllLines: lines, operators });
    let groupCalls = 0;
    const origGroup = h.app.linesByOperator.bind(h.app);
    h.app.linesByOperator = (...args) => {
      groupCalls++;
      return origGroup(...args);
    };

    h.app.openLinePicker();
    assert.equal(groupCalls, 1, 'openLinePicker() must group lines once and share between header and body');

    const grouped = origGroup(lines);
    assert.deepEqual([...grouped.map(g => g.op.id)], ['op1', 'op2', 'op3', 'op4'], 'linesByOperator() must preserve catalog operator order');
    assert.equal(grouped[0].lines.length, 10);
    console.log('  ✓ openLinePicker() shares single grouping pass and linesByOperator() preserves operator order');
  }

  // 5. Strict upper bound on String.prototype.normalize calls for 1,000-line / 22-operator open + 5-char typing
  {
    const { operators, lines } = buildSyntheticCatalog(1000, 22);
    const h = createHarness({ catalogAllLines: lines, operators });
    h.resetNormalizeCalls();

    const input = h.document.getElementById('line-picker-search-input');
    h.app.openLinePicker();
    for (const q of ['b', 'ba', 'bar', 'barc', 'barce']) {
      input.value = q;
      input.dispatchEvent({ type: 'input', target: input });
      h.advance(50);
    }
    h.advance(200);

    const nfdCalls = h.getNormalizeCalls();
    assert.ok(
      nfdCalls <= 10,
      `Expected <= 10 String.prototype.normalize calls on 1,000-line open + 5-char typing, got ${nfdCalls}`
    );
    assert.equal(h.consoleErrors.length, 0, 'no console errors expected');
    console.log(`  ✓ 1,000-line / 22-operator open + 5-char typing used only ${nfdCalls} NFD normalize() calls (bound <= 10)`);
  }

  // 6. Expanding a collapsed operator group preserves focus on the first newly revealed .line-grid-card (index GROUP_PREVIEW=8)
  {
    const { operators, lines } = buildSyntheticCatalog(36, 3); // 12 lines per operator
    const h = createHarness({ catalogAllLines: lines, operators });
    const container = h.document.getElementById('line-picker-container');
    const searchInput = h.document.getElementById('line-picker-search-input');

    // Wire lightweight parsed DOM for .line-category-group, .line-grid-card, .btn-expand-picker-group, and document.activeElement
    h.document.body = { tagName: 'BODY' };
    h.document.activeElement = h.document.body;
    searchInput.focus = () => { h.document.activeElement = searchInput; };

    let rawHtml = '';
    let parsedGroups = [];
    let parsedExpandBtns = [];
    const parsePickerHtml = (html) => {
      // Mark old nodes disconnected and reset focus to body like a real browser innerHTML wipe
      for (const g of parsedGroups) {
        for (const card of g._cards) {
          card.isConnected = false;
          if (h.document.activeElement === card) h.document.activeElement = h.document.body;
        }
      }
      for (const b of parsedExpandBtns) {
        b.isConnected = false;
        if (h.document.activeElement === b) h.document.activeElement = h.document.body;
      }
      parsedGroups = [];
      parsedExpandBtns = [];

      const groupParts = String(html || '').split('<div class="line-category-group"').slice(1);
      for (const part of groupParts) {
        const gidMatch = part.match(/data-group-id="([^"]+)"/);
        const groupId = gidMatch ? gidMatch[1] : null;
        const cards = [];
        const cardRe = /class="line-grid-card[^"]*"\s+data-line-id="([^"]+)"/g;
        let m;
        while ((m = cardRe.exec(part))) {
          const lineId = m[1];
          const card = {
            tagName: 'BUTTON',
            isConnected: true,
            parentElement: null,
            getAttribute(k) { return k === 'data-line-id' ? lineId : null; },
            focus() { h.document.activeElement = card; }
          };
          cards.push(card);
        }
        const groupNode = {
          tagName: 'DIV',
          isConnected: true,
          parentElement: container,
          _cards: cards,
          getAttribute(k) { return k === 'data-group-id' ? groupId : null; },
          querySelectorAll(sel) { return sel === '.line-grid-card' ? cards : []; },
          querySelector(sel) { return sel === '.line-grid-card' ? (cards[0] || null) : null; }
        };
        for (const c of cards) c.parentElement = groupNode;
        parsedGroups.push(groupNode);

        const expandMatch = part.match(/btn-expand-picker-group"[^>]*data-group-id="([^"]+)"/);
        if (expandMatch) {
          const expandGroupId = expandMatch[1];
          const expandBtn = {
            tagName: 'BUTTON',
            isConnected: true,
            parentElement: groupNode,
            getAttribute(k) { return k === 'data-group-id' ? expandGroupId : null; },
            closest(sel) { return sel === '.btn-expand-picker-group' ? expandBtn : null; },
            focus() { h.document.activeElement = expandBtn; }
          };
          parsedExpandBtns.push(expandBtn);
        }
      }
    };

    Object.defineProperty(container, 'innerHTML', {
      get() { return rawHtml; },
      set(val) {
        rawHtml = String(val ?? '');
        parsePickerHtml(rawHtml);
      },
      configurable: true
    });
    container.contains = (node) => (
      node === container
      || parsedGroups.some(g => g === node || g._cards.includes(node))
      || parsedExpandBtns.includes(node)
    );
    container.querySelectorAll = (sel) => {
      if (sel === '.line-category-group') return parsedGroups;
      if (sel === '.line-grid-card') return parsedGroups.flatMap(g => g._cards);
      return [];
    };
    container.querySelector = (sel) => container.querySelectorAll(sel)[0] || null;

    h.app.openLinePicker();
    const op2ExpandBtn = parsedExpandBtns.find(b => b.getAttribute('data-group-id') === 'op:op2');
    assert.ok(op2ExpandBtn, 'op2 expand button exists before expansion');

    // Keyboard activation: focus is on op2's expand button before click
    op2ExpandBtn.focus();
    assert.equal(h.document.activeElement, op2ExpandBtn);
    container.dispatchEvent({
      type: 'click',
      preventDefault() {},
      target: op2ExpandBtn
    });

    const op2GroupAfter = parsedGroups.find(g => g.getAttribute('data-group-id') === 'op:op2');
    assert.equal(op2GroupAfter._cards.length, 12, 'op2 expanded to 12 cards');
    assert.equal(
      h.document.activeElement,
      op2GroupAfter._cards[8],
      'expanding op2 moves focus to first newly revealed .line-grid-card at index GROUP_PREVIEW=8'
    );

    // Expanding op3 while focus is outside #line-picker-container must not steal focus from searchInput
    searchInput.focus();
    const op3ExpandBtn = parsedExpandBtns.find(b => b.getAttribute('data-group-id') === 'op:op3');
    assert.ok(op3ExpandBtn, 'op3 expand button exists');
    container.dispatchEvent({
      type: 'click',
      preventDefault() {},
      target: op3ExpandBtn
    });
    assert.equal(h.document.activeElement, searchInput, 'expanding a group does not steal focus when activeElement was outside container');
    console.log('  ✓ expanding operator group focuses first newly revealed .line-grid-card (index 8) without stealing external focus');
  }

  console.log('🎉 ALL LINE PICKER PERFORMANCE TESTS PASSED!');
}

run();
