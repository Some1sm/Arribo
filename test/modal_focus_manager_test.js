/**
 * test/modal_focus_manager_test.js
 *
 * Unit and structural tests for TransitUtils.ModalFocusManager and the seven
 * modals across / (index.html) and /plan.html:
 *  - LIFO modal stacking, inert background landmarks, and restoration
 *  - Focus placement via requestAnimationFrame (initialFocus or first focusable)
 *  - Dynamic Tab / Shift+Tab wrapping without escaping to background landmarks
 *  - Escape dismissal with onClose callback and mapPickMode coordination
 *  - Trigger focus restoration and fallbackFocus when trigger is disconnected
 *  - Re-opening an already-open modal preserves its original trigger element
 *  - Structural checks on #alarm-alert-backdrop and #nav-guide-modal markup/CSS/JS
 */
'use strict';

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const read = (f) => fl.read(f).replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

function createMockDOM() {
  const listeners = new Map();
  let activeElement = null;

  function makeNode(tagName, id = '', extra = {}) {
    const attrs = new Map();
    const classes = new Set();
    const children = [];
    const node = {
      tagName: tagName.toUpperCase(),
      id,
      className: '',
      textContent: '',
      parentElement: null,
      children,
      inert: false,
      hidden: false,
      disabled: false,
      isConnected: true,
      focusCount: 0,
      focus() {
        this.focusCount++;
        activeElement = this;
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      hasAttribute(k) { return attrs.has(k); },
      closest() { return null; },
      contains(target) {
        if (target === this) return true;
        return children.some(c => c.contains(target));
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = (n) => {
          for (const c of n.children) {
            if (matchesFocusable(c, sel)) out.push(c);
            walk(c);
          }
        };
        walk(this);
        return out;
      },
      querySelector(sel) {
        if (sel.startsWith('#')) {
          const targetId = sel.slice(1);
          const find = (n) => {
            for (const c of n.children) {
              if (c.id === targetId) return c;
              const hit = find(c);
              if (hit) return hit;
            }
            return null;
          };
          return find(this);
        }
        return this.querySelectorAll(sel)[0] || null;
      },
      appendChild(child) {
        child.parentElement = this;
        children.push(child);
        return child;
      },
      classList: {
        add(c) { classes.add(c); },
        remove(c) { classes.delete(c); },
        contains(c) { return classes.has(c); }
      },
      ...extra
    };
    return node;
  }

  function matchesFocusable(el) {
    if (el.disabled) return false;
    const tag = el.tagName;
    if (tag === 'BUTTON' || tag === 'INPUT' || tag === 'SELECT' || tag === 'TEXTAREA') return true;
    if (tag === 'A' && el.hasAttribute('href')) return true;
    const ti = el.getAttribute('tabindex');
    if (ti !== null && ti !== '-1') return true;
    return false;
  }

  const body = makeNode('BODY');
  const documentElement = makeNode('HTML');

  const document = {
    body,
    documentElement,
    get activeElement() { return activeElement; },
    set activeElement(v) { activeElement = v; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(type, event) {
      for (const fn of [...(listeners.get(type) || [])]) fn(event);
    },
    listenerCount(type) {
      return listeners.get(type)?.size || 0;
    },
    createElement(tag) {
      return makeNode(tag);
    },
    getElementById(id) {
      return body.querySelector(`#${id}`);
    },
    querySelector(sel) {
      return body.querySelector(sel);
    }
  };

  return { document, body, makeNode };
}

function loadUtils(mockDom) {
  const frames = [];
  let nextFrameId = 1;
  const sandbox = {
    window: null,
    document: mockDom.document,
    navigator: { onLine: true },
    requestAnimationFrame(fn) {
      const id = nextFrameId++;
      frames.push({ id, fn, cancelled: false });
      return id;
    },
    cancelAnimationFrame(id) {
      for (const frame of frames) {
        if (frame.id === id) frame.cancelled = true;
      }
    },
    setTimeout, clearTimeout,
    console, Map, Set, Array, Object, String, Number, Boolean, RegExp, Math, Date, JSON, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  return {
    TransitUtils: sandbox.TransitUtils,
    ModalFocusManager: sandbox.TransitUtils.ModalFocusManager,
    flushFrames() {
      while (frames.length) {
        const frame = frames.shift();
        if (!frame.cancelled) frame.fn();
      }
    }
  };
}

function keyEvent(key, extra = {}) {
  return {
    key,
    shiftKey: false,
    defaultPrevented: false,
    stopped: false,
    preventDefault() { this.defaultPrevented = true; },
    stopPropagation() { this.stopped = true; },
    ...extra
  };
}

console.log('🧪 Testing TransitUtils.ModalFocusManager and modal accessibility...');

// 1. Open, inert background landmarks, rAF focus placement, Tab/Shift+Tab wrap, Escape & restore
{
  const dom = createMockDOM();
  const skipLink = dom.makeNode('A', 'skip');
  skipLink.setAttribute('href', '#main-content');
  const header = dom.makeNode('HEADER');
  const triggerBtn = dom.makeNode('BUTTON', 'open-btn');
  header.appendChild(triggerBtn);
  const main = dom.makeNode('MAIN', 'main-content');
  const footer = dom.makeNode('FOOTER');
  const scriptEl = dom.makeNode('SCRIPT');
  const updateBanner = dom.makeNode('BUTTON', 'update-banner');
  updateBanner.className = 'update-banner';
  updateBanner.setAttribute('role', 'status');
  updateBanner.setAttribute('aria-live', 'polite');

  const modal1 = dom.makeNode('DIV', 'modal-1');
  const m1Input = dom.makeNode('INPUT', 'm1-input');
  const m1Close = dom.makeNode('BUTTON', 'm1-close');
  modal1.appendChild(m1Input);
  modal1.appendChild(m1Close);

  const modal2 = dom.makeNode('DIV', 'modal-2');
  const m2Dismiss = dom.makeNode('BUTTON', 'm2-dismiss');
  modal2.appendChild(m2Dismiss);

  for (const el of [skipLink, header, main, modal1, modal2, footer, updateBanner, scriptEl]) {
    dom.body.appendChild(el);
  }

  const { TransitUtils, ModalFocusManager, flushFrames } = loadUtils(dom);
  const livePolite = dom.document.getElementById('arribo-live-polite');
  const liveAssertive = dom.document.getElementById('arribo-live-assertive');
  assert.ok(livePolite, 'polite live region is mounted in body');
  assert.ok(liveAssertive, 'assertive live region is mounted in body');
  assert.equal(livePolite.getAttribute('data-modal-inert-exempt'), 'true', 'polite live region opts out of modal inert');
  assert.equal(liveAssertive.getAttribute('data-modal-inert-exempt'), 'true', 'assertive live region opts out of modal inert');

  triggerBtn.focus();
  let close1Calls = 0;
  ModalFocusManager.open(modal1, {
    initialFocus: m1Input,
    onClose: () => {
      close1Calls++;
      ModalFocusManager.close(modal1);
    }
  });

  assert.equal(modal1.classList.contains('active'), true, 'modal1 gets .active class');
  assert.equal(skipLink.inert, true, 'skip link is marked inert');
  assert.equal(header.inert, true, 'header is marked inert');
  assert.equal(main.inert, true, 'main is marked inert');
  assert.equal(footer.inert, true, 'footer is marked inert');
  assert.equal(updateBanner.inert, true, 'interactive role=status button is still marked inert');
  assert.equal(modal2.inert, true, 'inactive modal2 is marked inert');
  assert.equal(modal1.inert, false, 'active modal1 is not inert');
  assert.equal(livePolite.inert, false, 'polite live region stays non-inert when modal1 opens');
  assert.equal(liveAssertive.inert, false, 'assertive live region stays non-inert when modal1 opens');
  assert.equal(scriptEl.inert, false, 'script tag is skipped');
  assert.equal(dom.document.listenerCount('keydown'), 1, 'one document keydown listener attached');

  TransitUtils.announceStatus('3 stops within 500 m', 'polite');
  assert.equal(livePolite.textContent, '', 'live region clears before next animation frame');
  flushFrames();
  assert.equal(dom.document.activeElement, m1Input, 'rAF moves focus to initialFocus');
  assert.equal(livePolite.inert, false, 'polite live region remains non-inert after announcement');
  assert.equal(livePolite.textContent, '3 stops within 500 m', 'announceStatus updates non-inert live region while modal is open');

  // Shift+Tab from first wraps to last
  const st = keyEvent('Tab', { shiftKey: true });
  dom.document.dispatchEvent('keydown', st);
  assert.equal(st.defaultPrevented, true, 'Shift+Tab at first prevents default');
  assert.equal(dom.document.activeElement, m1Close, 'Shift+Tab wraps to last focusable');

  // Dynamically append a new button inside modal1 and verify Tab sees it immediately
  const m1Dynamic = dom.makeNode('BUTTON', 'm1-dynamic');
  modal1.appendChild(m1Dynamic);
  // Active is m1Close (no longer last), so Tab should NOT wrap yet
  const tMid = keyEvent('Tab');
  dom.document.dispatchEvent('keydown', tMid);
  assert.equal(tMid.defaultPrevented, false, 'Tab on middle element uses native traversal');

  // Move to dynamic last element and press Tab -> wraps to first
  m1Dynamic.focus();
  const tWrap = keyEvent('Tab');
  dom.document.dispatchEvent('keydown', tWrap);
  assert.equal(tWrap.defaultPrevented, true, 'Tab at dynamic last prevents default');
  assert.equal(dom.document.activeElement, m1Input, 'Tab wraps to first focusable');

  // Stack modal2 on top of modal1 (LIFO)
  ModalFocusManager.open(modal2, { initialFocus: m2Dismiss });
  TransitUtils.announceStatus('Alarm active', 'assertive');
  flushFrames();
  assert.equal(ModalFocusManager.getTop(), modal2, 'modal2 is top of LIFO stack');
  assert.equal(modal1.inert, true, 'modal1 becomes inert while modal2 is stacked on top');
  assert.equal(modal2.inert, false, 'modal2 is active and not inert');
  assert.equal(updateBanner.inert, true, 'interactive role=status button remains inert while stacked');
  assert.equal(livePolite.inert, false, 'polite live region stays non-inert when modal2 stacks');
  assert.equal(liveAssertive.inert, false, 'assertive live region stays non-inert when modal2 stacks');
  assert.equal(liveAssertive.textContent, 'Alarm active', 'assertive announcement updates non-inert region while stacked');
  assert.equal(dom.document.activeElement, m2Dismiss, 'focus moves into modal2');

  // Escape closes modal2 first, restoring modal1
  const esc2 = keyEvent('Escape');
  dom.document.dispatchEvent('keydown', esc2);
  assert.equal(modal2.classList.contains('active'), false, 'Escape closes top modal2');
  assert.equal(ModalFocusManager.getTop(), modal1, 'modal1 is restored as top of stack');
  assert.equal(modal1.inert, false, 'modal1 inert cleared when modal2 closes');
  assert.equal(header.inert, true, 'background header remains inert while modal1 is still open');
  assert.equal(updateBanner.inert, true, 'interactive role=status button remains inert while modal1 is still open');
  assert.equal(livePolite.inert, false, 'polite live region stays non-inert after closing modal2');
  assert.equal(liveAssertive.inert, false, 'assertive live region stays non-inert after closing modal2');
  assert.equal(dom.document.activeElement, m1Input, 'focus returns to modal1 element');

  // Re-opening modal1 while already open preserves original triggerBtn
  m1Close.focus();
  ModalFocusManager.open(modal1, { onClose: () => { close1Calls++; ModalFocusManager.close(modal1); } });
  flushFrames();

  // Escape closes modal1 via onClose, clears inert, detaches listener, restores triggerBtn
  const esc1 = keyEvent('Escape');
  dom.document.dispatchEvent('keydown', esc1);
  assert.equal(close1Calls, 1, 'onClose callback invoked on Escape');
  assert.equal(ModalFocusManager.isOpen(), false, 'stack is now empty');
  assert.equal(header.inert, false, 'header inert restored');
  assert.equal(main.inert, false, 'main inert restored');
  assert.equal(footer.inert, false, 'footer inert restored');
  assert.equal(skipLink.inert, false, 'skip link inert restored');
  assert.equal(updateBanner.inert, false, 'interactive role=status button inert restored');
  assert.equal(modal2.inert, false, 'modal2 inert restored');
  assert.equal(livePolite.inert, false, 'polite live region remains non-inert after closing all modals');
  assert.equal(liveAssertive.inert, false, 'assertive live region remains non-inert after closing all modals');
  assert.equal(dom.document.listenerCount('keydown'), 0, 'document keydown listener detached');
  assert.equal(dom.document.activeElement, triggerBtn, 'focus restored to original triggerBtn');
  ok('LIFO stack, inert landmarks, dynamic Tab wrap, Escape, re-open preservation, and focus restore work');
}

// 2. Fallback focus when trigger element is disconnected before close
{
  const dom = createMockDOM();
  const dynamicTrigger = dom.makeNode('BUTTON', 'ephemeral-trigger');
  const fallbackBtn = dom.makeNode('BUTTON', 'fallback-btn');
  const modal = dom.makeNode('DIV', 'modal-fb');
  const closeBtn = dom.makeNode('BUTTON', 'fb-close');
  modal.appendChild(closeBtn);
  dom.body.appendChild(dynamicTrigger);
  dom.body.appendChild(fallbackBtn);
  dom.body.appendChild(modal);

  const { ModalFocusManager, flushFrames } = loadUtils(dom);
  dynamicTrigger.focus();
  ModalFocusManager.open(modal, { fallbackFocus: () => fallbackBtn });
  flushFrames();
  assert.equal(dom.document.activeElement, closeBtn, 'focus moves to first focusable');

  // Simulate re-render detaching trigger
  dynamicTrigger.isConnected = false;
  ModalFocusManager.close(modal);
  assert.equal(dom.document.activeElement, fallbackBtn, 'fallbackFocus receives focus when trigger is disconnected');
  ok('fallbackFocus restores focus cleanly when original trigger was re-rendered away');
}

// 3. Structural checks across index.html, plan.html, public/css/, public/js/screens/main/, stopFeatures.js, public/js/screens/planner/
{
  const indexHtml = read('public/index.html');
  const planHtml = read('public/plan.html');
  const css = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/plan.css');
  const appJs = fl.readConcat(fl.MAIN_APP_CORE_FILES).replace(/\r\n/g, '\n');
  const stopFeaturesJs = read(fl.STOP_FEATURES_FILE);
  const planJs = fl.readConcat(fl.PLANNER_CORE_FILES).replace(/\r\n/g, '\n');

  assert.doesNotMatch(indexHtml, /id="alarm-alert-backdrop"[^>]*style="/, '#alarm-alert-backdrop has no inline style');
  assert.doesNotMatch(planHtml, /id="nav-guide-modal"[^>]*style="/, '#nav-guide-modal has no inline style');
  assert.match(planHtml, /id="nav-guide-modal"[^>]*aria-labelledby="nav-guide-title"/, '#nav-guide-modal aria-labelledby points to nav-guide-title');
  assert.match(planHtml, /id="nav-guide-title"/, '#nav-guide-title exists on dialog title');
  assert.match(planHtml, /id="nav-guide-body"[^>]*aria-live="polite"/, '#nav-guide-body has aria-live="polite"');
  assert.match(planJs, /<h2 class="nav-step-title">/, 'guided nav step heading uses <h2>');
  assert.doesNotMatch(planJs, /<h4 class="nav-step-title">/, 'guided nav step heading no longer uses <h4>');
  assert.match(css, /\.nav-guide-backdrop\s*\{[^}]*\bdisplay:\s*none;/, '.nav-guide-backdrop is hidden by default');
  assert.match(css, /\.nav-guide-backdrop\.active\s*\{\s*display:\s*flex;/, '.nav-guide-backdrop toggles via .active class');
  assert.match(appJs, /ModalFocusManager/, 'public/js/screens/main/ delegates modal management to ModalFocusManager');
  assert.match(stopFeaturesJs, /ModalFocusManager/, 'stopFeatures.js delegates zone picker to ModalFocusManager');
  assert.match(planJs, /ModalFocusManager/, 'public/js/screens/planner/ delegates guided navigation to ModalFocusManager');

  const focusBusStart = appJs.indexOf('focusBusOnMap(');
  const focusBusEnd = appJs.indexOf('_createRequest()', focusBusStart);
  assert.ok(focusBusStart !== -1 && focusBusEnd > focusBusStart, 'located focusBusOnMap method in public/js/screens/main/');
  const focusBusBody = appJs.slice(focusBusStart, focusBusEnd);
  assert.match(focusBusBody, /this\.closeStopModal\(\)/, 'focusBusOnMap closes stop modal via this.closeStopModal()');
  assert.doesNotMatch(focusBusBody, /stopModal\.classList\.remove\(['"]active['"]\)/, 'focusBusOnMap does not remove .active directly on stopModal');
  ok('HTML semantics, CSS .active toggling, and JS ModalFocusManager wiring verified');

  // Line-not-found modal structural & i18n checks
  const modalStart = appJs.indexOf('showLineNotFoundModal(lineId)');
  const modalEnd = appJs.indexOf('\n  showLandingView()', modalStart);
  assert.ok(modalStart >= 0 && modalEnd > modalStart, 'showLineNotFoundModal exists in public/js/screens/main/');
  const modalSrc = appJs.slice(modalStart, modalEnd);

  assert.match(modalSrc, /overlay\.className\s*=\s*'modal-backdrop line-not-found-backdrop'/, '#line-not-found-overlay uses .modal-backdrop and .line-not-found-backdrop');
  assert.doesNotMatch(modalSrc, /style\.cssText|style="/, '#line-not-found-overlay has no inline styles');
  assert.match(modalSrc, /role="dialog"[^>]*aria-modal="true"[^>]*aria-labelledby="line-not-found-title"[^>]*aria-describedby="line-not-found-desc"/, 'line-not-found dialog sets aria-labelledby and aria-describedby');
  assert.match(modalSrc, /<div class="line-not-found-icon" aria-hidden="true">/, 'decorative bus-stop emoji is aria-hidden');
  assert.match(modalSrc, /<h2 id="line-not-found-title"/, 'dialog title has id="line-not-found-title"');
  assert.match(modalSrc, /<p id="line-not-found-desc"/, 'dialog description has id="line-not-found-desc"');
  assert.match(modalSrc, /id="line-not-found-back" class="line-not-found-action"/, 'action button uses .line-not-found-action');
  assert.match(modalSrc, /this\._openModalBackdrop\(\s*overlay,\s*backBtn,\s*\{\s*onClose:\s*closeDialog,\s*fallbackFocus\s*\}\s*\)/, 'showLineNotFoundModal delegates to _openModalBackdrop');
  assert.match(modalSrc, /this\._closeModalBackdrop\(\s*overlay,\s*\{\s*fallbackFocus\s*\}\s*\)/, 'closeDialog delegates to _closeModalBackdrop');
  assert.doesNotMatch(modalSrc, /document\.addEventListener\(\s*'keydown'/, 'showLineNotFoundModal has no standalone keydown listener');
  assert.doesNotMatch(modalSrc, /navigator\.language/, 'showLineNotFoundModal does not read navigator.language');
  assert.match(appJs, /_getLineNotFoundCopy[\s\S]*?app\.lineNotFoundTitle[\s\S]*?app\.lineNotFoundBody[\s\S]*?app\.lineNotFoundAction/, 'public/js/screens/main/ localizes line-not-found copy via ArriboI18n keys');
  assert.match(appJs, /document\.addEventListener\(\s*'arribo:lang'[\s\S]*?this\._syncLineNotFoundModal/, 'arribo:lang listener refreshes open line-not-found modal');
  assert.match(css, /\.line-not-found-backdrop\s*\{/, 'base.css defines .line-not-found-backdrop');
  assert.match(css, /\.line-not-found-card\s*\{/, 'base.css defines .line-not-found-card');
  assert.match(css, /\.line-not-found-action\s*\{/, 'base.css defines .line-not-found-action');
  ok('#line-not-found-overlay ARIA, ModalFocusManager delegation, i18n wiring, and CSS classes verified');
}

// 4. Runtime test: #line-not-found-overlay opens on initial load (no trigger), traps Tab,
// and restores focus to #landing-hero-search-input via fallbackFocus on Escape
{
  const dom = createMockDOM();
  const header = dom.makeNode('HEADER');
  const main = dom.makeNode('MAIN', 'main-content');
  const heroInput = dom.makeNode('INPUT', 'landing-hero-search-input');
  main.appendChild(heroInput);
  dom.body.appendChild(header);
  dom.body.appendChild(main);

  const { ModalFocusManager, flushFrames } = loadUtils(dom);

  const overlay = dom.makeNode('DIV', 'line-not-found-overlay');
  const backBtn = dom.makeNode('BUTTON', 'line-not-found-back');
  overlay.appendChild(backBtn);
  dom.body.appendChild(overlay);

  const fallbackFocus = () => dom.document.getElementById('landing-hero-search-input');
  let removed = false;
  const closeDialog = () => {
    ModalFocusManager.close(overlay, { fallbackFocus });
    removed = true;
  };

  // No trigger element held focus on initial page load
  dom.document.activeElement = dom.body;
  ModalFocusManager.open(overlay, { initialFocus: backBtn, onClose: closeDialog, fallbackFocus });
  flushFrames();

  assert.equal(overlay.classList.contains('active'), true, 'line-not-found overlay activates');
  assert.equal(header.inert, true, 'header is inert while line-not-found modal is open');
  assert.equal(main.inert, true, 'main landmark is inert while line-not-found modal is open');
  assert.equal(dom.document.activeElement, backBtn, 'focus moves to #line-not-found-back');

  const tabEv = keyEvent('Tab');
  dom.document.dispatchEvent('keydown', tabEv);
  assert.equal(tabEv.defaultPrevented, true, 'Tab wraps inside single-button line-not-found modal');
  assert.equal(dom.document.activeElement, backBtn, 'Tab keeps focus on #line-not-found-back');

  const escEv = keyEvent('Escape');
  dom.document.dispatchEvent('keydown', escEv);
  assert.equal(removed, true, 'Escape invokes closeDialog');
  assert.equal(header.inert, false, 'header inert cleared on Escape');
  assert.equal(main.inert, false, 'main inert cleared on Escape');
  assert.equal(dom.document.activeElement, heroInput, 'Escape moves focus to #landing-hero-search-input via fallbackFocus');
  ok('#line-not-found-overlay runtime inert isolation, Tab trap, and Escape fallbackFocus verified');
}

// 5. Runtime test: ArriboI18n line-not-found keys resolve and interpolate across ca, es, and en
{
  const expected = {
    ca: {
      title: 'Línia no trobada',
      body: 'La línia «L99» no existeix o ja no està disponible.',
      action: 'Veure totes les línies'
    },
    es: {
      title: 'Línea no encontrada',
      body: 'La línea «L99» no existe o ya no está disponible.',
      action: 'Ver todas las líneas'
    },
    en: {
      title: 'Line not found',
      body: 'Line "L99" does not exist or is no longer available.',
      action: 'View all lines'
    }
  };

  for (const locale of ['ca', 'es', 'en']) {
    const sandbox = {
      window: null,
      document: {
        readyState: 'complete',
        documentElement: { lang: locale },
        querySelector() { return null; },
        querySelectorAll() { return []; },
        addEventListener() {},
        dispatchEvent() {}
      },
      localStorage: {
        getItem(k) { return k === 'arribo_lang' ? locale : null; },
        setItem() {}
      },
      navigator: { language: locale, languages: [locale] },
      CustomEvent: function CustomEvent(type, opts) { this.type = type; this.detail = opts?.detail; },
      console, Object, Array, String, Number, Boolean, RegExp, Promise
    };
    sandbox.window = sandbox;
    sandbox.globalThis = sandbox;
    vm.createContext(sandbox);
    fl.runFilesInContext([...fl.I18N_LOCALE_FILES(locale, ['common', 'main', 'main-line']), fl.I18N_ENGINE_FILE], sandbox);

    assert.equal(sandbox.ArriboI18n.lang, locale, `ArriboI18n initialized to ${locale}`);
    assert.equal(sandbox.ArriboI18n.t('app.lineNotFoundTitle'), expected[locale].title, `${locale} title matches`);
    assert.equal(sandbox.ArriboI18n.t('app.lineNotFoundBody', { lineId: 'L99' }), expected[locale].body, `${locale} body interpolates {lineId}`);
    assert.equal(sandbox.ArriboI18n.t('app.lineNotFoundAction'), expected[locale].action, `${locale} action matches`);
  }
  ok('ArriboI18n line-not-found keys and {lineId} interpolation verified across ca, es, and en');
}

// 4. focusBusOnMap closes #stop-modal-backdrop through closeStopModal() so ModalFocusManager clears inert and keydown trap
{
  const dom = createMockDOM();
  const header = dom.makeNode('HEADER');
  const triggerBtn = dom.makeNode('BUTTON', 'stop-trigger-btn');
  header.appendChild(triggerBtn);

  const main = dom.makeNode('MAIN', 'main-content');
  const events = [];
  const mapContainer = dom.makeNode('DIV', 'map-container', {
    scrollIntoView() { events.push('scrollIntoView'); }
  });
  main.appendChild(mapContainer);

  const stopModal = dom.makeNode('DIV', 'stop-modal-backdrop');
  const busDepRow = dom.makeNode('BUTTON', 'modal-bus-dep');
  stopModal.appendChild(busDepRow);

  const footer = dom.makeNode('FOOTER');
  for (const el of [header, main, stopModal, footer]) {
    dom.body.appendChild(el);
  }

  const origFocus = triggerBtn.focus.bind(triggerBtn);
  triggerBtn.focus = () => {
    events.push('restoreFocus');
    origFocus();
  };

  const sandbox = {
    window: null,
    document: dom.document,
    navigator: { onLine: true },
    AbortController,
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    addEventListener() {},
    removeEventListener() {},
    fetch: () => Promise.resolve({ json: () => Promise.resolve({ success: false }) }),
    requestAnimationFrame(fn) { fn(); return 1; },
    cancelAnimationFrame() {},
    setTimeout, clearTimeout, encodeURIComponent,
    console, Map, Set, Array, Object, String, Number, Boolean, RegExp, Math, Date, JSON, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const ModalFocusManager = sandbox.TransitUtils.ModalFocusManager;
  const app = Object.create(sandbox.__TransitApp.prototype);
  let highlighted = null;
  let popupOpened = null;
  let focusedStop = null;
  app.mapController = {
    highlightBus(id, zoom, coords) { highlighted = { id, zoom, coords }; },
    openBusPopup(id) { popupOpened = id; },
    focusTargetStop(lat, lon) { focusedStop = { lat, lon }; },
    fitRouteBounds() {}
  };
  app.renderTelemetryCockpit = () => {};
  app.allStops = [{ id: 'S1', lat: 41.54, lon: 2.44 }];

  // 4a. Normal path with vehicleId & coords
  triggerBtn.focus();
  events.length = 0;
  let cancelCalls = 0;
  app._inspectStopSeq = 3;
  app._activeInspectStopId = 'S1';
  app._inspectStopReq = { cancel() { cancelCalls++; } };
  app._openModalBackdrop(stopModal, null, { onClose: () => app.closeStopModal() });

  assert.equal(stopModal.classList.contains('active'), true, 'stop modal opens with .active');
  assert.equal(ModalFocusManager.isOpen(stopModal), true, 'ModalFocusManager tracks stop modal as open');
  assert.equal(header.inert, true, 'header is inert while stop modal is open');
  assert.equal(main.inert, true, 'main is inert while stop modal is open');
  assert.equal(footer.inert, true, 'footer is inert while stop modal is open');
  assert.equal(dom.document.listenerCount('keydown'), 1, 'keydown trap attached while stop modal is open');

  app.focusBusOnMap('2679', { lat: 41.54, lon: 2.44 });

  assert.equal(stopModal.classList.contains('active'), false, 'focusBusOnMap removes .active via closeStopModal');
  assert.equal(ModalFocusManager.isOpen(stopModal), false, 'ModalFocusManager marks stop modal closed');
  assert.equal(ModalFocusManager.isOpen(), false, 'ModalFocusManager stack is empty');
  assert.equal(header.inert, false, 'header inert cleared after focusBusOnMap');
  assert.equal(main.inert, false, 'main inert cleared after focusBusOnMap');
  assert.equal(footer.inert, false, 'footer inert cleared after focusBusOnMap');
  assert.equal(dom.document.listenerCount('keydown'), 0, 'keydown trap detached after focusBusOnMap');
  assert.equal(cancelCalls, 1, '_inspectStopReq.cancel() called by closeStopModal');
  assert.equal(app._activeInspectStopId, null, '_activeInspectStopId cleared');
  assert.equal(app._inspectStopSeq, 4, '_inspectStopSeq incremented');
  assert.deepEqual(highlighted, { id: '2679', zoom: true, coords: { lat: 41.54, lon: 2.44 } }, 'bus highlighted on map');
  assert.equal(popupOpened, '2679', 'bus popup opened');
  assert.deepEqual(events, ['restoreFocus', 'scrollIntoView'], 'focus restores before mapContainer.scrollIntoView');

  // 4b. Early-return path when no vehicle or coordinate resolves
  events.length = 0;
  let earlyCancelCalls = 0;
  app._inspectStopSeq = 10;
  app._activeInspectStopId = 'S1';
  app._inspectStopReq = { cancel() { earlyCancelCalls++; } };
  app._openModalBackdrop(stopModal, null, { onClose: () => app.closeStopModal() });
  assert.equal(header.inert, true, 'header is inert before early-return focusBusOnMap');

  app.focusBusOnMap(null, null, null, 'S1');

  assert.equal(stopModal.classList.contains('active'), false, 'early-return focusBusOnMap closes stop modal');
  assert.equal(ModalFocusManager.isOpen(stopModal), false, 'ModalFocusManager closes stop modal on early return');
  assert.equal(header.inert, false, 'header inert cleared on early-return focusBusOnMap');
  assert.equal(main.inert, false, 'main inert cleared on early-return focusBusOnMap');
  assert.equal(footer.inert, false, 'footer inert cleared on early-return focusBusOnMap');
  assert.equal(dom.document.listenerCount('keydown'), 0, 'keydown trap detached on early-return focusBusOnMap');
  assert.equal(earlyCancelCalls, 1, '_inspectStopReq.cancel() called on early-return focusBusOnMap');
  assert.deepEqual(focusedStop, { lat: 41.54, lon: 2.44 }, 'stop focused on map during early return');
  assert.deepEqual(events, ['restoreFocus', 'scrollIntoView'], 'focus restores before scrollIntoView on early return');

  // 4c. Closed-modal guard: clicking a departure outside the modal does not mutate stop inspection state
  let closedCancelCalls = 0;
  app._inspectStopSeq = 20;
  app._activeInspectStopId = 'S_OTHER';
  app._inspectStopReq = { cancel() { closedCancelCalls++; } };
  app.focusBusOnMap('2680', { lat: 41.55, lon: 2.45 });

  assert.equal(closedCancelCalls, 0, 'closed stop modal does not trigger _inspectStopReq.cancel()');
  assert.equal(app._inspectStopSeq, 20, 'closed stop modal leaves _inspectStopSeq untouched');
  assert.equal(app._activeInspectStopId, 'S_OTHER', 'closed stop modal leaves _activeInspectStopId untouched');
  ok('focusBusOnMap dismisses stop modal via closeStopModal on normal and early-return paths while guarding closed state');
}

// 6. Hoisted Filter modal (#network-map-filter-modal), capture-phase Escape, and OverlayCoordinator
{
  const indexHtml = read('public/index.html');
  const css = fl.bundleCss('public/css/base.css') + '\n' + fl.bundleCss('public/css/index.css');

  // Structural assertions: hoisted out of #network-map-filter-wrap directly under <body>
  const wrapStart = indexHtml.indexOf('id="network-map-filter-wrap"');
  const wrapEnd = indexHtml.indexOf('</div>', wrapStart);
  assert.ok(wrapStart > 0 && wrapEnd > wrapStart, '#network-map-filter-wrap exists in index.html');
  const wrapHtml = indexHtml.slice(wrapStart, wrapEnd);
  assert.match(wrapHtml, /id="network-map-filter-btn"[^>]*aria-haspopup="dialog"[^>]*aria-expanded="false"[^>]*aria-controls="network-map-filter-menu"/, '#network-map-filter-btn stays in map HUD wrap');
  assert.doesNotMatch(wrapHtml, /id="network-map-filter-menu"/, '#network-map-filter-menu is hoisted out of #network-map-filter-wrap');
  assert.doesNotMatch(wrapHtml, /id="network-map-filter-backdrop"/, '#network-map-filter-backdrop is hoisted out of #network-map-filter-wrap');

  const mainClose = indexHtml.indexOf('</main>');
  const filterModalIdx = indexHtml.indexOf('id="network-map-filter-modal"');
  const footerIdx = indexHtml.indexOf('<footer class="app-footer">');
  assert.ok(mainClose > 0 && filterModalIdx > mainClose && filterModalIdx < footerIdx, '#network-map-filter-modal is a top-level body sibling outside <main>');
  const filterModalHtml = indexHtml.slice(filterModalIdx, footerIdx);
  assert.match(filterModalHtml, /id="network-map-filter-backdrop"/, '#network-map-filter-modal contains backdrop');
  assert.match(filterModalHtml, /id="network-map-filter-menu"[^>]*role="dialog"[^>]*aria-modal="true"/, '#network-map-filter-modal contains dialog menu');
  assert.match(css, /\.network-map-filter-modal\[hidden\]/, 'base.css hides .network-map-filter-modal[hidden]');
  assert.doesNotMatch(css, /body\.network-map-filter-open\s+\.landing-network-map-section\s+\.landing-group-header/, 'base.css removes .landing-group-header z-index: 2500 workaround');
  ok('hoisted #network-map-filter-modal HTML structure and base.css cleanup verified');

  // Runtime assertions: Filter modal focus trap, inert landmarks, close paths, combobox Escape, and OverlayCoordinator
  const dom = createMockDOM();
  const docListeners = new Map();
  dom.document.addEventListener = (type, fn, capture = false) => {
    if (!docListeners.has(type)) docListeners.set(type, []);
    docListeners.get(type).push({ fn, capture: Boolean(capture) });
  };
  dom.document.removeEventListener = (type, fn, capture = false) => {
    const arr = docListeners.get(type);
    if (!arr) return;
    const idx = arr.findIndex(item => item.fn === fn && item.capture === Boolean(capture));
    if (idx !== -1) arr.splice(idx, 1);
  };
  dom.document.dispatchEvent = (type, event) => {
    const arr = [...(docListeners.get(type) || [])];
    // Run capture listeners first, then bubble listeners (matching DOM event flow)
    for (const item of arr.filter(x => x.capture)) item.fn(event);
    for (const item of arr.filter(x => !x.capture)) item.fn(event);
  };
  dom.document.listenerCount = (type) => (docListeners.get(type) || []).length;
  dom.document.captureListenerCount = (type) => (docListeners.get(type) || []).filter(x => x.capture).length;

  function makeInteractive(tag, id = '', extra = {}) {
    const node = dom.makeNode(tag, id, extra);
    const nodeListeners = new Map();
    node.dataset = {};
    node.addEventListener = (type, fn) => {
      if (!nodeListeners.has(type)) nodeListeners.set(type, []);
      nodeListeners.get(type).push(fn);
    };
    node.dispatch = (type, ev = {}) => {
      const event = {
        type,
        target: node,
        defaultPrevented: false,
        stopped: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this.stopped = true; },
        ...ev
      };
      for (const fn of [...(nodeListeners.get(type) || [])]) fn(event);
      return event;
    };
    node.hasChildNodes = () => node.children.length > 0;
    const origClassList = node.classList;
    node.classList = {
      add(...names) { names.forEach(n => origClassList.add(n)); },
      remove(...names) { names.forEach(n => origClassList.remove(n)); },
      contains(n) { return origClassList.contains(n); },
      toggle(n, force) {
        if (typeof force === 'boolean') {
          if (force) origClassList.add(n);
          else origClassList.remove(n);
          return force;
        }
        if (origClassList.contains(n)) { origClassList.remove(n); return false; }
        origClassList.add(n);
        return true;
      }
    };
    return node;
  }

  // Upgrade body classList for toggle/remove multi-arg
  const bodyClasses = new Set();
  dom.body.classList = {
    add(...names) { names.forEach(n => bodyClasses.add(n)); },
    remove(...names) { names.forEach(n => bodyClasses.delete(n)); },
    contains(n) { return bodyClasses.has(n); },
    toggle(n, force) {
      if (typeof force === 'boolean') {
        if (force) bodyClasses.add(n);
        else bodyClasses.delete(n);
        return force;
      }
      if (bodyClasses.has(n)) { bodyClasses.delete(n); return false; }
      bodyClasses.add(n);
      return true;
    }
  };

  // Build landmarks: header (with Settings popover), main (with Filter trigger + operator dropdown), hoisted Filter modal, footer
  const header = makeInteractive('HEADER');
  const settingsWrap = makeInteractive('DIV', 'header-settings-wrap');
  const settingsBtn = makeInteractive('BUTTON', 'btn-header-settings');
  settingsBtn.setAttribute('aria-expanded', 'false');
  const settingsMenu = makeInteractive('DIV', 'header-settings-menu');
  settingsMenu.hidden = true;
  settingsWrap.appendChild(settingsBtn);
  settingsWrap.appendChild(settingsMenu);
  header.appendChild(settingsWrap);

  const main = makeInteractive('MAIN', 'main-content');
  main.className = 'app-main';
  const filterWrap = makeInteractive('DIV', 'network-map-filter-wrap');
  const filterBtn = makeInteractive('BUTTON', 'network-map-filter-btn');
  filterBtn.setAttribute('aria-expanded', 'false');
  const filterCount = makeInteractive('SPAN', 'network-map-filter-count');
  filterWrap.appendChild(filterBtn);
  filterWrap.appendChild(filterCount);
  main.appendChild(filterWrap);

  const filterModal = makeInteractive('DIV', 'network-map-filter-modal');
  filterModal.hidden = true;
  const filterBackdrop = makeInteractive('DIV', 'network-map-filter-backdrop');
  filterBackdrop.hidden = true;
  const filterMenu = makeInteractive('DIV', 'network-map-filter-menu');
  filterMenu.hidden = true;
  const filterReset = makeInteractive('BUTTON', 'network-map-filter-reset');
  filterReset.hidden = true;
  const filterClose = makeInteractive('BUTTON', 'network-map-filter-close');
  const filterSearch = makeInteractive('INPUT', 'network-map-filter-search');
  const modesSec = makeInteractive('DIV', 'network-map-filter-modes-section');
  const modesEl = makeInteractive('DIV', 'network-map-filter-modes');
  const modeCheckbox = makeInteractive('INPUT', 'mode-bus-cb');
  modesEl.appendChild(modeCheckbox);
  modesSec.appendChild(modesEl);
  const opsSec = makeInteractive('DIV', 'network-map-filter-ops-section');
  const opsEl = makeInteractive('DIV', 'network-map-filter-ops');
  opsSec.appendChild(opsEl);
  const linesSec = makeInteractive('DIV', 'network-map-filter-lines-section');
  const linesEl = makeInteractive('DIV', 'network-map-filter-lines');
  linesSec.appendChild(linesEl);
  const emptyEl = makeInteractive('DIV', 'network-map-filter-empty');
  filterMenu.appendChild(filterReset);
  filterMenu.appendChild(filterClose);
  filterMenu.appendChild(filterSearch);
  filterMenu.appendChild(modesSec);
  filterMenu.appendChild(opsSec);
  filterMenu.appendChild(linesSec);
  filterMenu.appendChild(emptyEl);
  filterModal.appendChild(filterBackdrop);
  filterModal.appendChild(filterMenu);

  const footer = makeInteractive('FOOTER');
  for (const el of [header, main, filterModal, footer]) {
    dom.body.appendChild(el);
  }

  const frames = [];
  const sandbox = {
    window: null,
    document: dom.document,
    navigator: { onLine: true },
    AbortController,
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    addEventListener() {},
    removeEventListener() {},
    fetch: () => Promise.resolve({ json: () => Promise.resolve({ success: false }) }),
    requestAnimationFrame(fn) { frames.push(fn); return frames.length; },
    cancelAnimationFrame() {},
    setTimeout, clearTimeout, encodeURIComponent,
    console, Map, Set, Array, Object, String, Number, Boolean, RegExp, Math, Date, JSON, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const flush = () => {
    while (frames.length) frames.shift()();
  };

  const { ModalFocusManager, OverlayCoordinator, initHeaderSettingsMenu } = sandbox.TransitUtils;
  initHeaderSettingsMenu();

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.networkMapUserFilter = { hiddenModes: new Set(), hiddenOps: new Set(), onlyLines: new Set() };
  app.renderNetworkMapFilterBody = () => {};
  app.saveNetworkMapFilter = () => {};
  app.updateNetworkMapBadge = () => {};
  app.renderNetworkMapFilter();

  // Register simulated operator dropdown to verify mutual dismissal with Settings and Filter
  let opRowOpen = false;
  OverlayCoordinator.register('landing-op-row', {
    isOpen: () => opRowOpen,
    close: () => { opRowOpen = false; }
  });

  // 6a. Opening Settings then clicking Filter closes Settings and opens Filter via ModalFocusManager
  settingsBtn.dispatch('click');
  assert.equal(settingsMenu.hidden, false, 'Settings opens on button click');
  assert.equal(settingsBtn.getAttribute('aria-expanded'), 'true');
  assert.equal(OverlayCoordinator.hasOpen(), true, 'OverlayCoordinator reports open popover');

  filterBtn.focus();
  filterBtn.dispatch('click');
  flush();

  assert.equal(settingsMenu.hidden, true, 'opening Filter closes #header-settings-menu');
  assert.equal(settingsBtn.getAttribute('aria-expanded'), 'false', 'Settings aria-expanded resets');
  assert.equal(filterModal.hidden, false, '#network-map-filter-modal opens');
  assert.equal(filterMenu.hidden, false, '#network-map-filter-menu opens');
  assert.equal(filterBackdrop.hidden, false, '#network-map-filter-backdrop opens');
  assert.equal(dom.body.classList.contains('network-map-filter-open'), true, 'body.network-map-filter-open added');
  assert.equal(filterBtn.getAttribute('aria-expanded'), 'true', 'filter button aria-expanded="true"');
  assert.equal(ModalFocusManager.isOpen(), true, 'ModalFocusManager.isOpen() is true');
  assert.equal(ModalFocusManager.isOpen(filterModal), true, 'ModalFocusManager tracks #network-map-filter-modal');
  assert.equal(dom.document.captureListenerCount('keydown'), 1, 'ModalFocusManager attaches capture-phase keydown listener');
  assert.equal(header.inert, true, 'header is inert while Filter modal is open');
  assert.equal(main.inert, true, '.app-main is inert while Filter modal is open');
  assert.equal(footer.inert, true, 'footer is inert while Filter modal is open');
  assert.equal(filterModal.inert, false, '#network-map-filter-modal stays interactive');
  assert.equal(dom.document.activeElement, filterSearch, 'focus moves into #network-map-filter-search');

  // Tab and Shift+Tab wrap inside Filter modal
  filterClose.focus();
  const stFilter = keyEvent('Tab', { shiftKey: true });
  dom.document.dispatchEvent('keydown', stFilter);
  assert.equal(stFilter.defaultPrevented, true, 'Shift+Tab at first focusable prevents default');
  assert.equal(dom.document.activeElement, modeCheckbox, 'Shift+Tab wraps to last focusable inside Filter modal');

  const tFilter = keyEvent('Tab');
  dom.document.dispatchEvent('keydown', tFilter);
  assert.equal(tFilter.defaultPrevented, true, 'Tab at last focusable prevents default');
  assert.equal(dom.document.activeElement, filterClose, 'Tab wraps to first focusable inside Filter modal');

  // Expanded combobox inside a modal still receives first Escape before ModalFocusManager closes modal
  const fakeCombo = makeInteractive('INPUT', 'fake-combo');
  fakeCombo.setAttribute('role', 'combobox');
  fakeCombo.setAttribute('aria-expanded', 'true');
  const comboEsc = keyEvent('Escape', { target: fakeCombo });
  dom.document.dispatchEvent('keydown', comboEsc);
  assert.equal(comboEsc.defaultPrevented, false, 'capture-phase ModalFocusManager yields Escape to expanded combobox');
  assert.equal(ModalFocusManager.isOpen(filterModal), true, 'modal remains open on combobox Escape');

  // 6b. Close via #network-map-filter-close restores inert, classes, aria-expanded, and focus to #network-map-filter-btn
  filterClose.dispatch('click');
  assert.equal(filterModal.hidden, true);
  assert.equal(filterMenu.hidden, true);
  assert.equal(filterBackdrop.hidden, true);
  assert.equal(dom.body.classList.contains('network-map-filter-open'), false);
  assert.equal(filterBtn.getAttribute('aria-expanded'), 'false');
  assert.equal(ModalFocusManager.isOpen(), false);
  assert.equal(header.inert, false);
  assert.equal(main.inert, false);
  assert.equal(footer.inert, false);
  assert.equal(dom.document.activeElement, filterBtn, 'closing via close button returns focus to #network-map-filter-btn');

  // 6c. Close via #network-map-filter-backdrop restores focus to #network-map-filter-btn
  filterBtn.dispatch('click');
  flush();
  assert.equal(dom.document.activeElement, filterSearch);
  filterBackdrop.dispatch('click');
  assert.equal(ModalFocusManager.isOpen(), false);
  assert.equal(dom.body.classList.contains('network-map-filter-open'), false);
  assert.equal(filterBtn.getAttribute('aria-expanded'), 'false');
  assert.equal(dom.document.activeElement, filterBtn, 'closing via backdrop returns focus to #network-map-filter-btn');

  // 6d. Close via Escape restores focus to #network-map-filter-btn and prevents default + stops propagation
  filterBtn.dispatch('click');
  flush();
  const filterEsc = keyEvent('Escape');
  dom.document.dispatchEvent('keydown', filterEsc);
  assert.equal(filterEsc.defaultPrevented, true, 'Escape calls preventDefault');
  assert.equal(filterEsc.stopped, true, 'Escape calls stopPropagation');
  assert.equal(ModalFocusManager.isOpen(), false);
  assert.equal(dom.body.classList.contains('network-map-filter-open'), false);
  assert.equal(filterBtn.getAttribute('aria-expanded'), 'false');
  assert.equal(dom.document.activeElement, filterBtn, 'closing via Escape returns focus to #network-map-filter-btn');

  // 6e. Mutual dismissal between Settings and operator dropdown
  opRowOpen = true;
  assert.equal(OverlayCoordinator.hasOpen(), true);
  settingsBtn.dispatch('click');
  assert.equal(opRowOpen, false, 'opening Settings dismisses operator dropdown');
  assert.equal(settingsMenu.hidden, false, 'Settings is open');

  OverlayCoordinator.dismissAll('landing-op-row');
  opRowOpen = true;
  assert.equal(settingsMenu.hidden, true, 'opening operator dropdown dismisses Settings');
  assert.equal(settingsBtn.getAttribute('aria-expanded'), 'false');

  // Settings Escape calls preventDefault and stopPropagation
  settingsBtn.dispatch('click');
  assert.equal(settingsMenu.hidden, false);
  const settingsEsc = keyEvent('Escape');
  dom.document.dispatchEvent('keydown', settingsEsc);
  assert.equal(settingsEsc.defaultPrevented, true, 'Settings Escape calls preventDefault');
  assert.equal(settingsEsc.stopped, true, 'Settings Escape calls stopPropagation');
  assert.equal(settingsMenu.hidden, true, 'Settings closes on Escape');
  assert.equal(dom.document.activeElement, settingsBtn, 'Settings Escape restores focus to #btn-header-settings');
  ok('Filter modal ModalFocusManager lifecycle, capture-phase Escape, combobox coexistence, and OverlayCoordinator mutual dismissal verified');
}

// 7. ModalFocusManager.preserveFocus() unit tests (disconnected, hidden, body reset, modal fallback, no-steal, lightweight mocks)
{
  const dom = createMockDOM();
  const modal = dom.makeNode('DIV', 'pf-modal');
  const modalSearch = dom.makeNode('INPUT', 'pf-search');
  const container = dom.makeNode('DIV', 'pf-container');
  const btnA = dom.makeNode('BUTTON', 'pf-a');
  const btnB = dom.makeNode('BUTTON', 'pf-b');
  const outsideBtn = dom.makeNode('BUTTON', 'pf-outside');
  container.appendChild(btnA);
  container.appendChild(btnB);
  modal.appendChild(modalSearch);
  modal.appendChild(container);
  dom.body.appendChild(outsideBtn);
  dom.body.appendChild(modal);

  const { ModalFocusManager, flushFrames } = loadUtils(dom);
  assert.equal(typeof ModalFocusManager.preserveFocus, 'function', 'ModalFocusManager exposes preserveFocus');

  ModalFocusManager.open(modal, { initialFocus: btnA });
  flushFrames();
  assert.equal(dom.document.activeElement, btnA, 'initial focus placed on btnA');

  // 7a. Focus lost to document.body after node removal -> moves to function fallbackTarget
  const ret = ModalFocusManager.preserveFocus(
    container,
    () => {
      container.children.splice(container.children.indexOf(btnA), 1);
      btnA.isConnected = false;
      dom.document.activeElement = dom.body;
      return 'mutated';
    },
    () => btnB
  );
  assert.equal(ret, 'mutated', 'preserveFocus returns mutateFn result');
  assert.equal(dom.document.activeElement, btnB, 'preserveFocus moves focus to resolved fallbackTarget');

  // 7b. Focus stays intact when active element remains connected and visible inside container
  const focusCountBefore = btnB.focusCount;
  ModalFocusManager.preserveFocus(container, () => {}, () => modalSearch);
  assert.equal(dom.document.activeElement, btnB, 'preserveFocus leaves intact focus untouched');
  assert.equal(btnB.focusCount, focusCountBefore, 'preserveFocus does not redundantly refocus intact element');

  // 7c. Focus hidden via ancestor .hidden = true -> falls back to active modal's first visible focusable when fallbackTarget is omitted
  ModalFocusManager.preserveFocus(container, () => {
    container.hidden = true;
  });
  assert.equal(dom.document.activeElement, modalSearch, 'preserveFocus falls back to first visible focusable in active modal');

  // 7d. When active modal has no visible focusables, falls back to focusBackdropFallback(activeModal)
  container.hidden = false;
  btnB.focus();
  ModalFocusManager.preserveFocus(container, () => {
    container.hidden = true;
    modalSearch.hidden = true;
  });
  assert.equal(dom.document.activeElement, modal, 'preserveFocus uses focusBackdropFallback when modal has no focusable controls');
  assert.equal(modal.getAttribute('tabindex'), '-1', 'focusBackdropFallback sets tabindex="-1" on backdrop');

  // 7e. Does not steal focus when activeElement was outside container
  modalSearch.hidden = false;
  container.hidden = false;
  modalSearch.focus();
  ModalFocusManager.preserveFocus(container, () => {
    container.hidden = true;
  }, () => btnB);
  assert.equal(dom.document.activeElement, modalSearch, 'preserveFocus does not steal focus when activeElement was outside container');

  ModalFocusManager.close(modal);

  // 7f. Lightweight mock DOM without isConnected, contains, or getComputedStyle + array of containers
  const lightDoc = {
    body: { tagName: 'BODY' },
    documentElement: { tagName: 'HTML' },
    activeElement: null
  };
  const lightGroup1 = { tagName: 'DIV', hidden: false };
  const lightGroup2 = { tagName: 'DIV', hidden: false };
  const lightChild = {
    tagName: 'BUTTON',
    parentElement: lightGroup2,
    focus() { lightDoc.activeElement = this; }
  };
  const lightFallback = {
    tagName: 'BUTTON',
    focus() { lightDoc.activeElement = this; }
  };
  lightChild.focus();
  const lightSandbox = {
    window: null,
    document: lightDoc,
    navigator: { onLine: true },
    setTimeout, clearTimeout,
    console, Map, Set, Array, Object, String, Number, Boolean, RegExp, Math, Date, JSON, Promise, Error
  };
  lightSandbox.window = lightSandbox;
  lightSandbox.globalThis = lightSandbox;
  vm.createContext(lightSandbox);
  fl.loadSharedUtils(lightSandbox);
  lightSandbox.TransitUtils.ModalFocusManager.preserveFocus(
    [lightGroup1, lightGroup2],
    () => { lightGroup2.hidden = true; },
    lightFallback
  );
  assert.equal(lightDoc.activeElement, lightFallback, 'preserveFocus works with lightweight mocks and container arrays');
  ok('ModalFocusManager.preserveFocus verified across removal, hiding, modal fallback, no-steal, and lightweight mocks');
}

// 8. Pressing Escape on an expanded role="combobox" inside an open modal leaves landing operator row expanded
{
  const dom = createMockDOM();
  const docListeners = new Map();
  dom.document.addEventListener = (type, fn, capture = false) => {
    if (!docListeners.has(type)) docListeners.set(type, []);
    docListeners.get(type).push({ fn, capture: Boolean(capture) });
  };
  dom.document.removeEventListener = (type, fn, capture = false) => {
    const arr = docListeners.get(type);
    if (!arr) return;
    const idx = arr.findIndex(item => item.fn === fn && item.capture === Boolean(capture));
    if (idx !== -1) arr.splice(idx, 1);
  };
  dom.document.dispatchEvent = (type, event) => {
    const arr = [...(docListeners.get(type) || [])];
    for (const item of arr.filter(x => x.capture)) item.fn(event);
    for (const item of arr.filter(x => !x.capture)) item.fn(event);
  };

  const dock = dom.makeNode('DIV', 'landing-filter-tabs');
  const modal = dom.makeNode('DIV', 'combo-modal');
  const combo = dom.makeNode('INPUT', 'modal-combobox');
  combo.setAttribute('role', 'combobox');
  combo.setAttribute('aria-expanded', 'true');
  modal.appendChild(combo);
  dom.body.appendChild(dock);
  dom.body.appendChild(modal);

  const sandbox = {
    window: null,
    document: dom.document,
    navigator: { onLine: true },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    addEventListener() {},
    removeEventListener() {},
    requestAnimationFrame(fn) { fn(); return 1; },
    cancelAnimationFrame() {},
    setTimeout, clearTimeout, encodeURIComponent,
    console, Map, Set, Array, Object, String, Number, Boolean, RegExp, Math, Date, JSON, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  const app = Object.create(sandbox.__TransitApp.prototype);
  app.landingFilter = 'all';
  app.landingOpRowExpanded = true;
  app.landingOpLinesExpanded = false;
  app.landingOpLineQuery = '';
  app.esc = s => String(s ?? '');
  app.renderLandingOpLinePillsHtml = () => '';
  app.syncLandingOpRowOverflow = () => {};
  const ops = ['mataro', 'renfe_rodalies', 'fgc', 'moventis', 'amb', 'tram', 'tmb'];
  app.catalogOperators = () => ops.map(id => ({ id, name: id, shortName: id }));
  app.pickerLines = () => ops.map((id, i) => ({ id: `L${i}`, lineRef: `${id}:L${i}`, code: `L${i}`, agencyId: id, mode: 'bus' }));

  app.renderLandingFilterTabs();
  assert.equal(app.landingOpRowExpanded, true, 'landing operator row starts expanded');

  sandbox.TransitUtils.ModalFocusManager.open(modal, { initialFocus: combo });
  assert.equal(sandbox.TransitUtils.ModalFocusManager.isOpen(), true, 'modal is open via ModalFocusManager');
  // Re-expand landing op row (OverlayCoordinator dismissed it on modal open; simulate expanded state behind modal)
  app.landingOpRowExpanded = true;

  const comboEsc = keyEvent('Escape', { target: combo });
  dom.document.dispatchEvent('keydown', comboEsc);
  assert.equal(comboEsc.defaultPrevented, false, 'ModalFocusManager yields Escape to expanded combobox');
  assert.equal(sandbox.TransitUtils.ModalFocusManager.isOpen(modal), true, 'modal remains open');
  assert.equal(app.landingOpRowExpanded, true, 'landing filter Escape guard checks ModalFocusManager.isOpen() and leaves op row expanded');

  sandbox.TransitUtils.ModalFocusManager.close(modal);
  ok('Escape on expanded combobox inside open modal does not collapse landing operator row');
}

// 7. Hoisted Observatori drilldown modal (#stop-drilldown-modal-backdrop) on /dades.html
{
  const dadesHtml = read('public/dades.html');
  const obsHeatmapJs = read('public/js/screens/observatori/obs-heatmap.js');
  const obsBootJs = read('public/js/screens/observatori/obs-boot.js');

  // Structural assertions: hoisted directly under <body> between </main> and <footer class="app-footer">
  const mainClose = dadesHtml.indexOf('</main>');
  const modalIdx = dadesHtml.indexOf('id="stop-drilldown-modal-backdrop"');
  const footerIdx = dadesHtml.indexOf('<footer class="app-footer">');
  assert.ok(mainClose > 0 && modalIdx > mainClose && modalIdx < footerIdx, '#stop-drilldown-modal-backdrop is a top-level body sibling between </main> and <footer>');

  const modalRegion = dadesHtml.slice(mainClose, footerIdx);
  assert.match(
    modalRegion,
    /<div class="modal-backdrop" id="stop-drilldown-modal-backdrop" role="dialog" aria-modal="true" aria-labelledby="stop-drilldown-modal-title">/,
    '#stop-drilldown-modal-backdrop carries dialog ARIA attributes without inline style="display:none;"'
  );
  assert.doesNotMatch(modalRegion, /style="display:\s*none;?"/, 'hoisted #stop-drilldown-modal-backdrop omits inline style="display:none;"');
  assert.match(modalRegion, /<div class="modal-card stop-drilldown-modal" id="stop-drilldown-modal-content"><\/div>/, '#stop-drilldown-modal-content sits inside the hoisted backdrop');

  // obs-heatmap.js delegates to ModalFocusManager and drops inline modal markup + custom tab trap
  assert.doesNotMatch(obsHeatmapJs, /<div class="modal-backdrop" id="stop-drilldown-modal-backdrop"/, 'obs-heatmap.js no longer renders #stop-drilldown-modal-backdrop inside <main>');
  assert.doesNotMatch(obsHeatmapJs, /_handleModalTabTrap/, 'obs-heatmap.js removes custom _handleModalTabTrap');
  assert.doesNotMatch(obsHeatmapJs, /_modalTriggerEl/, 'obs-heatmap.js removes manual _modalTriggerEl tracking');
  assert.doesNotMatch(obsHeatmapJs, /backdrop\.style\.display\s*=/, 'obs-heatmap.js does not toggle inline display on #stop-drilldown-modal-backdrop');
  assert.match(obsHeatmapJs, /ModalFocusManager/, 'obs-heatmap.js delegates drilldown modal lifecycle to ModalFocusManager');

  // obs-boot.js delegates modal clicks on #stop-drilldown-modal-backdrop and removes custom Tab/modal-Escape
  assert.doesNotMatch(obsBootJs, /_handleModalTabTrap/, 'obs-boot.js removes custom Tab trap dispatch');
  assert.match(obsBootJs, /getElementById\('stop-drilldown-modal-backdrop'\)[\s\S]*?addEventListener\('click'/, 'obs-boot.js binds click delegation directly on #stop-drilldown-modal-backdrop');
  assert.match(obsBootJs, /incident-drilldown-panel[\s\S]*?closeIncidentDrilldown/, 'obs-boot.js keeps inline #incident-drilldown-panel Escape handling intact');
  ok('hoisted #stop-drilldown-modal-backdrop markup, obs-heatmap.js delegation, and obs-boot.js click/keydown wiring verified');

  // Runtime assertions: stop & hour drilldown open, inert landmarks, initial focus, Tab wrap,
  // in-modal switching preserving original trigger, Escape/close restoration, and fallbackFocus
  const dom = createMockDOM();
  const docListeners = new Map();
  dom.document.addEventListener = (type, fn, capture = false) => {
    if (!docListeners.has(type)) docListeners.set(type, []);
    docListeners.get(type).push({ fn, capture: Boolean(capture) });
  };
  dom.document.removeEventListener = (type, fn, capture = false) => {
    const arr = docListeners.get(type);
    if (!arr) return;
    const idx = arr.findIndex(item => item.fn === fn && item.capture === Boolean(capture));
    if (idx !== -1) arr.splice(idx, 1);
  };
  dom.document.dispatchEvent = (type, event) => {
    const arr = [...(docListeners.get(type) || [])];
    for (const item of arr.filter(x => x.capture)) item.fn(event);
    for (const item of arr.filter(x => !x.capture)) item.fn(event);
  };
  dom.document.querySelectorAll = (sel) => {
    if (sel === '#dades-view-tabs button') return [activeTabBtn];
    return [];
  };

  function makeInteractive(tag, id = '', extra = {}) {
    const node = dom.makeNode(tag, id, extra);
    const nodeListeners = new Map();
    node.dataset = {};
    node.style = {};
    node.addEventListener = (type, fn) => {
      if (!nodeListeners.has(type)) nodeListeners.set(type, []);
      nodeListeners.get(type).push(fn);
    };
    node.dispatch = (type, ev = {}) => {
      const event = {
        type,
        target: node,
        defaultPrevented: false,
        stopped: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this.stopped = true; },
        ...ev
      };
      for (const fn of [...(nodeListeners.get(type) || [])]) fn(event);
      return event;
    };
    return node;
  }

  dom.body.style = {};
  dom.body.dataset = {};
  const header = makeInteractive('HEADER');
  const main = makeInteractive('MAIN', 'main-content');
  main.className = 'observatori-page-container';
  const tabsWrap = makeInteractive('DIV', 'dades-view-tabs');
  const activeTabBtn = makeInteractive('BUTTON', 'tab-dades-overview');
  activeTabBtn.setAttribute('role', 'tab');
  activeTabBtn.setAttribute('aria-selected', 'true');
  tabsWrap.appendChild(activeTabBtn);
  const heatTrigger = makeInteractive('BUTTON', 'heat-cell-trigger');
  const hourTrigger = makeInteractive('BUTTON', 'heat-hour-trigger');
  main.appendChild(tabsWrap);
  main.appendChild(heatTrigger);
  main.appendChild(hourTrigger);

  const drilldownBackdrop = makeInteractive('DIV', 'stop-drilldown-modal-backdrop');
  const drilldownContent = makeInteractive('DIV', 'stop-drilldown-modal-content');
  drilldownBackdrop.appendChild(drilldownContent);
  const footer = makeInteractive('FOOTER');

  for (const el of [header, main, drilldownBackdrop, footer]) {
    dom.body.appendChild(el);
  }

  // Intercept innerHTML updates on #stop-drilldown-modal-content to materialize real mock buttons
  let closeBtn = null;
  let innerHourBtn = null;
  let innerStopBtn = null;
  let modalHtml = '';
  Object.defineProperty(drilldownContent, 'innerHTML', {
    get() { return modalHtml; },
    set(val) {
      modalHtml = String(val);
      drilldownContent.children.length = 0;
      closeBtn = makeInteractive('BUTTON', 'stop-drilldown-close-btn');
      closeBtn.closest = (sel) => (sel === '#stop-drilldown-close-btn' ? closeBtn : null);
      drilldownContent.appendChild(closeBtn);
      const hourMatch = modalHtml.match(/data-select-drilldown-hour="(\d+)"/);
      if (hourMatch) {
        innerHourBtn = makeInteractive('BUTTON', 'inner-hour-btn');
        innerHourBtn.dataset.selectDrilldownHour = hourMatch[1];
        innerHourBtn.closest = (sel) => (sel === 'button[data-select-drilldown-hour]' ? innerHourBtn : null);
        drilldownContent.appendChild(innerHourBtn);
      } else {
        innerHourBtn = null;
      }
      const stopMatch = modalHtml.match(/data-switch-stop-idx="(\d+)" data-switch-hour="(\d+)"/);
      if (stopMatch) {
        innerStopBtn = makeInteractive('BUTTON', 'inner-stop-btn');
        innerStopBtn.dataset.switchStopIdx = stopMatch[1];
        innerStopBtn.dataset.switchHour = stopMatch[2];
        innerStopBtn.closest = (sel) => (sel === 'button[data-switch-stop-idx]' ? innerStopBtn : null);
        drilldownContent.appendChild(innerStopBtn);
      } else {
        innerStopBtn = null;
      }
    }
  });

  // Support document.querySelector for .observatori-page-container and active tab fallback
  const baseQuerySelector = dom.document.querySelector.bind(dom.document);
  dom.document.querySelector = (sel) => {
    if (sel === '.observatori-page-container') return main;
    if (sel === '#dades-view-tabs [role="tab"][aria-selected="true"]') return activeTabBtn;
    return baseQuerySelector(sel);
  };

  const frames = [];
  const sandbox = {
    window: null,
    document: dom.document,
    navigator: { onLine: true },
    location: { search: '' },
    AbortController,
    URLSearchParams,
    CustomEvent: function CustomEvent(type, opts) { this.type = type; this.detail = opts?.detail; },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    addEventListener() {},
    removeEventListener() {},
    scrollTo() {},
    fetch: () => Promise.resolve({ ok: false, json: () => Promise.resolve(null) }),
    requestAnimationFrame(fn) { frames.push(fn); return frames.length; },
    cancelAnimationFrame() {},
    setTimeout, clearTimeout,
    setInterval: () => 0, clearInterval() {},
    encodeURIComponent,
    console, Intl, Map, Set, Array, Object, String, Number, Boolean, RegExp, Math, Date, JSON, Promise, Error, isNaN, parseInt, parseFloat
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  fl.loadObservatori(sandbox, { includeBoot: true });

  const flush = () => {
    while (frames.length) frames.shift()();
  };

  const { ModalFocusManager } = sandbox.TransitUtils;
  const app = Object.create(sandbox.ObservatoriApp.prototype);
  app.availableLines = [];
  app.initObservatoriTableScrolls = () => {};
  app._heatmapStops = [{
    stopName: 'Pl. Tereses', lineCode: 'L1', agencyId: 'mataro', arrivalCount: 10, avgDelay: 4, maxDelay: 8,
    hourly: Array.from({ length: 24 }, (_, h) => ({ hour: String(h).padStart(2, '0'), sampleCount: 5, avgDelay: 4, maxDelay: 8, severeLatePct: 10 }))
  }];
  app._heatmapVisibleHours = [8, 9];
  app.bindEvents();

  // 7a. Open stop drilldown: synchronous .active, inert landmarks, rAF focus on #stop-drilldown-close-btn
  heatTrigger.focus();
  app.openStopHourlyDrilldown(0, 8);
  assert.equal(drilldownBackdrop.classList.contains('active'), true, 'stop drilldown adds .active synchronously');
  assert.equal(ModalFocusManager.isOpen(drilldownBackdrop), true, 'ModalFocusManager tracks #stop-drilldown-modal-backdrop');
  assert.equal(dom.body.style.overflow, 'hidden', 'body overflow locked while drilldown modal is open');
  assert.equal(header.inert, true, '<header> is inert while drilldown modal is open');
  assert.equal(main.inert, true, '<main> is inert while drilldown modal is open');
  assert.equal(footer.inert, true, '<footer> is inert while drilldown modal is open');
  assert.equal(drilldownBackdrop.inert, false, '#stop-drilldown-modal-backdrop remains interactive');

  flush();
  assert.equal(dom.document.activeElement, closeBtn, 'initial focus moves to #stop-drilldown-close-btn');

  // 7b. Tab and Shift+Tab wrap inside drilldown modal
  const stEv = keyEvent('Tab', { shiftKey: true });
  dom.document.dispatchEvent('keydown', stEv);
  assert.equal(stEv.defaultPrevented, true, 'Shift+Tab at close button prevents default');
  assert.equal(dom.document.activeElement, innerHourBtn, 'Shift+Tab wraps to last focusable inside drilldown modal');

  const tabEv = keyEvent('Tab');
  dom.document.dispatchEvent('keydown', tabEv);
  assert.equal(tabEv.defaultPrevented, true, 'Tab at last focusable prevents default');
  assert.equal(dom.document.activeElement, closeBtn, 'Tab wraps back to #stop-drilldown-close-btn');

  // 7c. Clicking an hour button inside the hoisted modal switches hour while preserving original trigger
  innerHourBtn.focus();
  drilldownBackdrop.dispatch('click', { target: innerHourBtn });
  flush();
  assert.equal(app._activeModal.type, 'stop', 'modal remains stop drilldown after in-modal hour click');
  assert.equal(dom.document.activeElement, closeBtn, 'focus moves to new #stop-drilldown-close-btn after hour switch');

  // 7d. Escape closes modal, clears inert/overflow, and restores focus to original heatmap trigger
  const escEv = keyEvent('Escape');
  dom.document.dispatchEvent('keydown', escEv);
  assert.equal(escEv.defaultPrevented, true, 'Escape prevents default');
  assert.equal(app._activeModal, null, 'Escape clears _activeModal');
  assert.equal(ModalFocusManager.isOpen(drilldownBackdrop), false, 'ModalFocusManager closes drilldown modal on Escape');
  assert.equal(drilldownBackdrop.classList.contains('active'), false, '.active removed on Escape');
  assert.equal(dom.body.style.overflow, '', 'body overflow restored on Escape');
  assert.equal(header.inert, false, '<header> inert cleared on Escape');
  assert.equal(main.inert, false, '<main> inert cleared on Escape');
  assert.equal(footer.inert, false, '<footer> inert cleared on Escape');
  assert.equal(dom.document.activeElement, heatTrigger, 'Escape restores focus to original heatmap trigger');

  // 7e. Open hour summary -> click stop button inside hoisted backdrop -> close via close button restores hourTrigger
  hourTrigger.focus();
  app.openHourSummaryDrilldown(8);
  flush();
  assert.equal(app._activeModal.type, 'hour', 'hour summary drilldown opens');
  assert.equal(dom.document.activeElement, closeBtn, 'hour summary focuses #stop-drilldown-close-btn');

  innerStopBtn.focus();
  drilldownBackdrop.dispatch('click', { target: innerStopBtn });
  flush();
  assert.equal(app._activeModal.type, 'stop', 'clicking stop in hour summary switches to stop drilldown via hoisted backdrop listener');
  assert.equal(dom.document.activeElement, closeBtn, 'switching to stop drilldown re-focuses #stop-drilldown-close-btn');

  drilldownBackdrop.dispatch('click', { target: closeBtn });
  assert.equal(ModalFocusManager.isOpen(drilldownBackdrop), false, 'close button click closes drilldown modal');
  assert.equal(dom.document.activeElement, hourTrigger, 'close button restores focus to original hour summary trigger');

  // 7f. Disconnected trigger (e.g. language switch re-rendering <main>) uses fallbackFocus to active Observatory tab
  const detachedTrigger = makeInteractive('BUTTON', 'detached-heat-btn');
  detachedTrigger.focus();
  app.openStopHourlyDrilldown(0, 8);
  flush();
  detachedTrigger.isConnected = false;
  drilldownBackdrop.dispatch('click', { target: drilldownBackdrop });
  assert.equal(ModalFocusManager.isOpen(drilldownBackdrop), false, 'backdrop click closes drilldown modal');
  assert.equal(dom.document.activeElement, activeTabBtn, 'disconnected trigger falls back to active Observatory tab via fallbackFocus');
  ok('Observatori drilldown modal runtime inert isolation, rAF focus, Tab wrap, in-modal switching, Escape/close restore, and fallbackFocus verified');
}

console.log('🎉 ALL MODAL FOCUS MANAGER ASSERTIONS PASSED!');
