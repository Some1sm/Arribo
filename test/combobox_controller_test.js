/**
 * test/combobox_controller_test.js
 *
 * Verifies the shared WAI-ARIA 1.2 combobox controller (TransitUtils.attachCombobox)
 * in public/js/shared/combobox.js and its adoption across all seven search/autocomplete inputs
 * on public/plan.html and public/index.html.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing shared ARIA 1.2 combobox controller...');

function createMockElement(tag, id = '') {
  const attrs = new Map();
  const classes = new Set();
  const listeners = new Map();
  const children = [];
  const el = {
    tagName: tag.toUpperCase(),
    id,
    className: '',
    textContent: '',
    style: {},
    dataset: {},
    parentNode: null,
    nextSibling: null,
    scrollCalls: [],
    setAttribute(k, v) {
      attrs.set(k, String(v));
      if (k === 'id') this.id = String(v);
    },
    getAttribute(k) {
      return attrs.has(k) ? attrs.get(k) : null;
    },
    removeAttribute(k) {
      attrs.delete(k);
    },
    hasAttribute(k) {
      return attrs.has(k);
    },
    classList: {
      add(...cs) { cs.forEach((c) => classes.add(c)); },
      remove(...cs) { cs.forEach((c) => classes.delete(c)); },
      toggle(c, force) {
        if (force === undefined) {
          if (classes.has(c)) classes.delete(c);
          else classes.add(c);
        } else if (force) {
          classes.add(c);
        } else {
          classes.delete(c);
        }
      },
      contains(c) { return classes.has(c); }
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
    dispatch(type, eventInit = {}) {
      const ev = {
        type,
        defaultPrevented: false,
        propagationStopped: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this.propagationStopped = true; },
        target: this,
        ...eventInit
      };
      for (const fn of [...(listeners.get(type) || [])]) fn(ev);
      return ev;
    },
    appendChild(child) {
      child.parentNode = this;
      if (children.length > 0) children[children.length - 1].nextSibling = child;
      child.nextSibling = null;
      children.push(child);
      return child;
    },
    insertBefore(newNode, refNode) {
      newNode.parentNode = this;
      const idx = refNode ? children.indexOf(refNode) : -1;
      if (idx >= 0) children.splice(idx, 0, newNode);
      else children.push(newNode);
      for (let i = 0; i < children.length; i++) {
        children[i].nextSibling = children[i + 1] || null;
      }
      return newNode;
    },
    contains(other) {
      if (other === this) return true;
      return children.some((c) => c.contains(other));
    },
    closest(selector) {
      if (matchesSelector(this, selector)) return this;
      return this.parentNode && typeof this.parentNode.closest === 'function'
        ? this.parentNode.closest(selector)
        : null;
    },
    querySelectorAll(selector) {
      const out = [];
      const walk = (node) => {
        for (const c of node._children) {
          if (matchesSelector(c, selector)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    },
    scrollIntoView(opts) {
      this.scrollCalls.push(opts);
    },
    _children: children
  };
  return el;
}

function matchesSelector(el, selector) {
  if (!selector) return false;
  if (selector.startsWith('.')) return el.classList.contains(selector.slice(1));
  if (selector === '[role="option"]') return el.getAttribute('role') === 'option';
  return false;
}

function loadUtils() {
  const docListeners = new Map();
  const winListeners = new Map();
  const byId = new Map();

  const document = {
    hidden: false,
    documentElement: { setAttribute() {}, getAttribute() { return 'dark'; } },
    getElementById(id) { return byId.get(id) || null; },
    createElement(tag) {
      const el = createMockElement(tag);
      el.ownerDocument = document;
      return el;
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
    dispatch(type, ev = {}) {
      for (const fn of [...(docListeners.get(type) || [])]) fn(ev);
    }
  };

  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    Map,
    Set,
    RegExp,
    document,
    ArriboI18n: {
      t(key, vars) {
        const dict = {
          'util.combobox.oneResult': '1 suggestion available',
          'util.combobox.manyResults': '{count} suggestions available',
          'util.combobox.noResults': 'No suggestions found',
          'util.combobox.suggestionsLabel': 'Suggestions'
        };
        const raw = dict[key] || key;
        return vars ? raw.replace(/\{(\w+)\}/g, (_, k) => String(vars[k])) : raw;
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
    dispatchWindow(type, ev = {}) {
      for (const fn of [...(winListeners.get(type) || [])]) fn(ev);
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  return { TransitUtils: sandbox.TransitUtils, document, sandbox, byId };
}

// 1. Controller initialization, keyboard nav, live region, Enter/Escape, mousedown preservation
{
  const { TransitUtils, document } = loadUtils();
  assert.equal(typeof TransitUtils.attachCombobox, 'function', 'TransitUtils.attachCombobox must be a function');

  const wrapper = createMockElement('div', 'wrap');
  const input = createMockElement('input', 'test-origin');
  const listbox = createMockElement('div', 'test-origin-dropdown');
  input.ownerDocument = document;
  listbox.ownerDocument = document;
  wrapper.appendChild(input);
  wrapper.appendChild(listbox);

  const selected = [];
  const combo = TransitUtils.attachCombobox({
    input,
    listbox,
    optionSelector: '.opt',
    activeClass: 'is-active',
    useDisplayToggle: true,
    selectFirstOnEnter: false,
    onSelect: (el) => selected.push(el.dataset.name)
  });

  // Initial ARIA attributes
  assert.equal(input.getAttribute('role'), 'combobox');
  assert.equal(input.getAttribute('aria-autocomplete'), 'list');
  assert.equal(input.getAttribute('aria-expanded'), 'false');
  assert.equal(input.getAttribute('aria-controls'), 'test-origin-dropdown');
  assert.equal(input.getAttribute('aria-activedescendant'), null);
  assert.equal(listbox.getAttribute('role'), 'listbox');
  assert.equal(listbox.getAttribute('aria-label'), 'Suggestions');
  assert.ok(combo.liveRegion, 'creates a polite role="status" live region');
  assert.equal(combo.liveRegion.getAttribute('role'), 'status');
  assert.equal(combo.liveRegion.getAttribute('aria-live'), 'polite');
  assert.equal(combo.liveRegion.getAttribute('aria-atomic'), 'true');
  assert.equal(combo.liveRegion.className, 'sr-only');

  // Empty state announcement: must not expose non-option notice inside an open role="listbox"
  combo.open({ announce: true, emptyMessage: 'No stops found' });
  assert.equal(input.getAttribute('aria-expanded'), 'false');
  assert.equal(listbox.getAttribute('role'), 'note');
  assert.equal(combo.liveRegion.textContent, 'No stops found');

  // Populate 3 selectable options + 1 non-option header
  const header = createMockElement('div');
  header.classList.add('section-header');
  listbox.appendChild(header);
  const optNames = ['Hospital de Mataró', 'Mataró Parc', 'Estació Rodalies'];
  const opts = optNames.map((name) => {
    const o = createMockElement('div');
    o.classList.add('opt');
    o.dataset.name = name;
    listbox.appendChild(o);
    return o;
  });

  combo.open({ announce: true });
  assert.equal(input.getAttribute('aria-expanded'), 'true');
  assert.equal(listbox.getAttribute('role'), 'listbox');
  assert.equal(combo.liveRegion.textContent, '3 suggestions available');
  assert.equal(header.getAttribute('role'), null, 'non-option headers must not get role="option"');
  opts.forEach((o, i) => {
    assert.equal(o.id, `test-origin-dropdown-opt-${i}`);
    assert.equal(o.getAttribute('role'), 'option');
    assert.equal(o.getAttribute('aria-selected'), 'false');
  });

  // Enter when NO option is active and selectFirstOnEnter is false must NOT preventDefault
  const enterIdle = input.dispatch('keydown', { key: 'Enter' });
  assert.equal(enterIdle.defaultPrevented, false, 'Enter without active option lets form submit');
  assert.equal(selected.length, 0);

  // ArrowDown -> opt-0, ArrowDown -> opt-1, ArrowUp -> opt-0, End -> opt-2, Home -> opt-0
  const down1 = input.dispatch('keydown', { key: 'ArrowDown' });
  assert.equal(down1.defaultPrevented, true);
  assert.equal(input.getAttribute('aria-activedescendant'), 'test-origin-dropdown-opt-0');
  assert.equal(opts[0].getAttribute('aria-selected'), 'true');
  assert.equal(opts[0].classList.contains('is-active'), true);
  assert.equal(opts[0].scrollCalls[0]?.block, 'nearest');

  input.dispatch('keydown', { key: 'ArrowDown' });
  assert.equal(input.getAttribute('aria-activedescendant'), 'test-origin-dropdown-opt-1');
  assert.equal(opts[0].getAttribute('aria-selected'), 'false');
  assert.equal(opts[1].getAttribute('aria-selected'), 'true');

  input.dispatch('keydown', { key: 'End' });
  assert.equal(input.getAttribute('aria-activedescendant'), 'test-origin-dropdown-opt-2');
  assert.equal(opts[2].getAttribute('aria-selected'), 'true');

  input.dispatch('keydown', { key: 'Home' });
  assert.equal(input.getAttribute('aria-activedescendant'), 'test-origin-dropdown-opt-0');

  input.dispatch('keydown', { key: 'ArrowUp' });
  assert.equal(input.getAttribute('aria-activedescendant'), 'test-origin-dropdown-opt-2', 'ArrowUp wraps to last option');

  // Enter while active -> prevents default, commits option, closes listbox
  const enterActive = input.dispatch('keydown', { key: 'Enter' });
  assert.equal(enterActive.defaultPrevented, true);
  assert.deepEqual(selected, ['Estació Rodalies']);
  assert.equal(input.getAttribute('aria-expanded'), 'false');
  assert.equal(input.getAttribute('aria-activedescendant'), null);
  assert.equal(listbox.style.display, 'none');

  // Reopen with ArrowDown, then Escape closes and clears state
  input.dispatch('keydown', { key: 'ArrowDown' });
  assert.equal(input.getAttribute('aria-expanded'), 'true');
  assert.equal(input.getAttribute('aria-activedescendant'), 'test-origin-dropdown-opt-0');
  const escEv = input.dispatch('keydown', { key: 'Escape' });
  assert.equal(escEv.defaultPrevented, true);
  assert.equal(escEv.propagationStopped, true);
  assert.equal(input.getAttribute('aria-expanded'), 'false');
  assert.equal(input.getAttribute('aria-activedescendant'), null);

  // Pointer mousedown preserves focus (preventDefault) and click selects option
  combo.open({ announce: false });
  const mdEv = listbox.dispatch('mousedown', { target: opts[1] });
  assert.equal(mdEv.defaultPrevented, true, 'mousedown on listbox prevents blur race');
  listbox.dispatch('click', { target: opts[1] });
  assert.deepEqual(selected, ['Estació Rodalies', 'Mataró Parc']);
  assert.equal(input.getAttribute('aria-expanded'), 'false');

  combo.destroy();
  ok('TransitUtils.attachCombobox handles ARIA state, keyboard nav, Enter/Escape, mousedown, and live status');
}

// 1b. Zone picker configuration: openClass: 'open', useDisplayToggle: false, selectFirstOnEnter: true, Escape propagation stop
{
  const { TransitUtils, document } = loadUtils();

  const wrapper = createMockElement('div', 'zone-wrap');
  const input = createMockElement('input', 'zone-address-input');
  const listbox = createMockElement('div', 'zone-address-dropdown');
  input.ownerDocument = document;
  listbox.ownerDocument = document;
  wrapper.appendChild(input);
  wrapper.appendChild(listbox);

  const selected = [];
  const combo = TransitUtils.attachCombobox({
    input,
    listbox,
    optionSelector: '.zone-address-item',
    activeClass: 'is-active',
    openClass: 'open',
    useDisplayToggle: false,
    selectFirstOnEnter: true,
    onSelect: (el) => selected.push(el.getAttribute('data-geo-idx'))
  });

  // Loading state opens dropdown via class only (preserves flex layout) without exposing non-option notice inside role="listbox"
  combo.open({ announce: false });
  assert.equal(listbox.classList.contains('open'), true, 'openClass "open" is added');
  assert.equal(listbox.style.display, undefined, 'useDisplayToggle: false must not set inline style.display');
  assert.equal(input.getAttribute('aria-expanded'), 'false');
  assert.equal(listbox.getAttribute('role'), 'note');
  assert.equal(combo.liveRegion.textContent, '', 'announce: false suppresses empty-state announcement during fetch');

  // Escape during loading closes dropdown and stops propagation so parent modal stays open
  const escLoading = input.dispatch('keydown', { key: 'Escape' });
  assert.equal(escLoading.defaultPrevented, true);
  assert.equal(escLoading.propagationStopped, true);
  assert.equal(listbox.classList.contains('open'), false);
  assert.equal(listbox.getAttribute('role'), 'listbox', 'closing restores role="listbox"');
  assert.equal(listbox.style.display, undefined, 'closing with useDisplayToggle: false leaves style.display unset');

  // Populate rendered geocode options
  const opts = ['Balmes 120, Barcelona', 'Balmes 12, Mataró'].map((name, idx) => {
    const btn = createMockElement('button');
    btn.classList.add('zone-address-item');
    btn.setAttribute('data-geo-idx', String(idx));
    btn.textContent = name;
    listbox.appendChild(btn);
    return btn;
  });

  combo.open({ announce: true });
  assert.equal(input.getAttribute('aria-expanded'), 'true');
  assert.equal(listbox.getAttribute('role'), 'listbox');
  assert.equal(combo.liveRegion.textContent, '2 suggestions available');
  assert.equal(listbox.classList.contains('open'), true);
  assert.equal(listbox.style.display, undefined);
  assert.equal(opts[0].id, 'zone-address-dropdown-opt-0');
  assert.equal(opts[1].id, 'zone-address-dropdown-opt-1');

  // Enter with no active option and selectFirstOnEnter: true commits first option
  const enterFirst = input.dispatch('keydown', { key: 'Enter' });
  assert.equal(enterFirst.defaultPrevented, true);
  assert.deepEqual(selected, ['0']);
  assert.equal(listbox.classList.contains('open'), false);

  // Navigate to second option with ArrowDown x2, then Enter commits second option
  combo.open({ announce: false });
  input.dispatch('keydown', { key: 'ArrowDown' });
  input.dispatch('keydown', { key: 'ArrowDown' });
  assert.equal(input.getAttribute('aria-activedescendant'), 'zone-address-dropdown-opt-1');
  assert.equal(opts[1].getAttribute('aria-selected'), 'true');
  assert.equal(opts[1].classList.contains('is-active'), true);
  const enterSecond = input.dispatch('keydown', { key: 'Enter' });
  assert.equal(enterSecond.defaultPrevented, true);
  assert.deepEqual(selected, ['0', '1']);

  // First Escape closes only the dropdown; second Escape lets ModalFocusManager close the modal
  combo.open({ announce: false });
  const escFirst = input.dispatch('keydown', { key: 'Escape' });
  assert.equal(escFirst.defaultPrevented, true);
  assert.equal(escFirst.propagationStopped, true);
  assert.equal(combo.isOpen(), false);
  const escSecond = input.dispatch('keydown', { key: 'Escape' });
  assert.equal(escSecond.defaultPrevented, false, 'second Escape when closed must not preventDefault');
  assert.equal(escSecond.propagationStopped, false, 'second Escape when closed must bubble to ModalFocusManager');

  combo.destroy();
  ok('TransitUtils.attachCombobox supports openClass without display toggle, selectFirstOnEnter, and two-step Escape');
}

// 2. Verify all seven inputs in plan.html, index.html, public/js/screens/planner/, public/js/screens/main/, and stopFeatures.js adopt combobox semantics
{
  const planHtml = fl.read('public/plan.html');
  const indexHtml = fl.read('public/index.html');
  const planJs = fl.readConcat(fl.PLANNER_CORE_FILES);
  const appJs = fl.readConcat(fl.MAIN_APP_CORE_FILES);
  const stopFeaturesJs = fl.read(fl.STOP_FEATURES_FILE);
  const baseCss = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css');

  for (const [id, controls] of [
    ['page-planner-origin', 'page-planner-origin-dropdown'],
    ['page-planner-dest', 'page-planner-dest-dropdown']
  ]) {
    assert.ok(planHtml.includes(`id="${id}"`), `plan.html contains #${id}`);
    assert.ok(planHtml.includes(`aria-controls="${controls}"`), `plan.html wires aria-controls="${controls}"`);
    assert.ok(planHtml.includes(`id="${controls}" class="planner-dropdown" role="listbox"`), `plan.html gives #${controls} role="listbox"`);
  }

  for (const [id, controls] of [
    ['global-search-input', 'search-results-dropdown'],
    ['landing-hero-search-input', 'landing-search-results-dropdown'],
    ['zone-address-input', 'zone-address-dropdown']
  ]) {
    assert.ok(indexHtml.includes(`id="${id}"`), `index.html contains #${id}`);
    assert.ok(indexHtml.includes(`aria-controls="${controls}"`), `index.html wires aria-controls="${controls}"`);
    assert.ok(indexHtml.includes(`id="${controls}" role="listbox"`), `index.html gives #${controls} role="listbox"`);
  }

  const zoneInputLine = indexHtml.split('\n').find((line) => line.includes('id="zone-address-input"')) || '';
  assert.ok(zoneInputLine.includes('role="combobox"'), '#zone-address-input has role="combobox"');
  assert.ok(zoneInputLine.includes('aria-autocomplete="list"'), '#zone-address-input has aria-autocomplete="list"');
  assert.ok(zoneInputLine.includes('aria-expanded="false"'), '#zone-address-input has aria-expanded="false"');
  assert.ok(zoneInputLine.includes('aria-controls="zone-address-dropdown"'), '#zone-address-input has aria-controls="zone-address-dropdown"');

  const zoneDropdownLine = indexHtml.split('\n').find((line) => line.includes('id="zone-address-dropdown"')) || '';
  assert.ok(zoneDropdownLine.includes('role="listbox"'), '#zone-address-dropdown has role="listbox"');
  assert.ok(zoneDropdownLine.includes('aria-label="Suggeriments"'), '#zone-address-dropdown has accessible name');
  assert.ok(zoneDropdownLine.includes('data-i18n-aria-label="util.combobox.suggestionsLabel"'), '#zone-address-dropdown has localized aria-label key');

  assert.ok(planJs.includes('TransitUtils?.attachCombobox'), 'public/js/screens/planner/ adopts TransitUtils.attachCombobox');
  assert.ok(planJs.includes("e.key === 'Enter' && !e.defaultPrevented"), 'public/js/screens/planner/ guards Enter against active combobox option');
  const appAttachCount = (appJs.match(/TransitUtils\?\.attachCombobox/g) || []).length;
  assert.ok(appAttachCount >= 2, `public/js/screens/main/ adopts TransitUtils.attachCombobox across hero and global search (${appAttachCount})`);

  assert.ok(stopFeaturesJs.includes('TransitUtils?.attachCombobox'), 'stopFeatures.js adopts TransitUtils.attachCombobox');
  assert.ok(stopFeaturesJs.includes("e.key === 'Enter' && !e.defaultPrevented"), 'stopFeatures.js guards fallback Enter against combobox selection');
  assert.ok(stopFeaturesJs.includes('useDisplayToggle: false'), 'stopFeatures.js preserves flex layout with useDisplayToggle: false');
  assert.ok(stopFeaturesJs.includes("openClass: 'open'"), 'stopFeatures.js configures openClass: "open"');
  assert.ok(stopFeaturesJs.includes('selectFirstOnEnter: true'), 'stopFeatures.js configures selectFirstOnEnter: true');
  assert.ok(stopFeaturesJs.includes('_zoneAddrCombo?.close({ clearStatus: true })'), 'stopFeatures.js closes combobox and clears status');
  assert.ok(baseCss.includes('.zone-address-item.is-active') && baseCss.includes('.zone-address-item[aria-selected="true"]'), 'base.css styles active zone address option');

  ok('all five search, planner, and zone picker inputs adopt ARIA 1.2 combobox');
}

console.log('🎉 ALL COMBOBOX CONTROLLER ASSERTIONS PASSED!');
