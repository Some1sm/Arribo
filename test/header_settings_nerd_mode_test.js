/**
 * test/header_settings_nerd_mode_test.js
 *
 * Verifies the shared header Settings popover and Nerd mode ("Mode Frikibus")
 * contracts across Arribo:
 *  1. All five HTML pages render #header-settings-wrap, #btn-header-settings
 *     with dialog ARIA attributes, #header-settings-menu with role="dialog"
 *     and hidden, and [data-nerd-toggle] with aria-pressed="false".
 *  2. public/css/base.css hides .nerd-only unless :root[data-nerd-mode="on"].
 *  3. public/js/shared/ restores persisted Nerd mode on load, toggles state
 *     and localStorage on [data-nerd-toggle] click, syncs .active, aria-pressed,
 *     and localized labels on arribo:lang, and falls back safely when
 *     localStorage throws.
 *  4. initHeaderSettingsMenu toggles #header-settings-menu on button click,
 *     stops propagation on button and menu clicks, retains open state on
 *     inside clicks, closes on outside clicks and Escape (with focus restore),
 *     ignores Escape while closed, and enforces btn.dataset.settingsBound
 *     idempotency.
 */

'use strict';

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const read = f => fl.read(f).replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

const baseCss = fl.bundleCss('public/css/base.css');

console.log('🧪 Testing header Settings popover, Nerd mode lifecycle, and HTML/CSS contracts...');

// 1. HTML contracts across all five pages and CSS .nerd-only gating.
{
  const pages = fl.HTML_PAGE_FILES;

  for (const page of pages) {
    const html = read(page);

    const wrapIdx = html.indexOf('id="header-settings-wrap"');
    assert.ok(wrapIdx >= 0, `${page} renders #header-settings-wrap`);

    const btnTagMatch = /<button\b[^>]*id="btn-header-settings"[^>]*>/.exec(html);
    assert.ok(btnTagMatch, `${page} renders <button id="btn-header-settings">`);
    const btnTag = btnTagMatch[0];
    assert.ok(btnTag.includes('aria-haspopup="dialog"'), `${page} #btn-header-settings has aria-haspopup="dialog"`);
    assert.ok(btnTag.includes('aria-expanded="false"'), `${page} #btn-header-settings initializes aria-expanded="false"`);
    assert.ok(btnTag.includes('aria-controls="header-settings-menu"'), `${page} #btn-header-settings controls #header-settings-menu`);

    const menuTagMatch = /<div\b[^>]*id="header-settings-menu"[^>]*>/.exec(html);
    assert.ok(menuTagMatch, `${page} renders <div id="header-settings-menu">`);
    const menuTag = menuTagMatch[0];
    assert.ok(menuTag.includes('role="dialog"'), `${page} #header-settings-menu has role="dialog"`);
    assert.ok(/\bhidden\b/.test(menuTag), `${page} #header-settings-menu starts hidden`);

    const nerdBtnMatch = /<button\b[^>]*data-nerd-toggle[^>]*>/.exec(html);
    assert.ok(nerdBtnMatch, `${page} renders a <button> with data-nerd-toggle`);
    const nerdBtnTag = nerdBtnMatch[0];
    assert.ok(nerdBtnTag.includes('aria-pressed="false"'), `${page} [data-nerd-toggle] initializes aria-pressed="false"`);

    assert.ok(btnTagMatch.index > wrapIdx, `${page} places #btn-header-settings inside #header-settings-wrap`);
    assert.ok(menuTagMatch.index > btnTagMatch.index, `${page} places #header-settings-menu after #btn-header-settings`);
    assert.ok(nerdBtnMatch.index > menuTagMatch.index, `${page} places [data-nerd-toggle] inside #header-settings-menu`);
  }

  assert.ok(
    /:root:not\(\[data-nerd-mode="on"\]\)\s+\.nerd-only\s*\{[^}]*display:\s*none\s*!important\s*;/s.test(baseCss),
    'base.css hides .nerd-only unless :root[data-nerd-mode="on"] is set'
  );

  // .header-settings-menu must cap height to the remaining viewport and scroll vertically.
  const menuRuleMatch = /(?:^|\n)\.header-settings-menu\s*\{([^}]*)\}/s.exec(baseCss);
  assert.ok(menuRuleMatch, 'base.css defines .header-settings-menu rule');
  const menuRuleBody = menuRuleMatch[1];
  assert.ok(
    /max-height:\s*calc\(100vh\s*-\s*var\(--header-height,\s*56px\)\s*-\s*1rem\)\s*;/s.test(menuRuleBody),
    'base.css .header-settings-menu defines 100vh fallback max-height using --header-height'
  );
  assert.ok(
    /max-height:\s*calc\(100dvh\s*-\s*var\(--header-height,\s*56px\)\s*-\s*1rem\)\s*;/s.test(menuRuleBody),
    'base.css .header-settings-menu defines 100dvh max-height using --header-height'
  );
  assert.ok(
    /overflow-x:\s*hidden\s*;/s.test(menuRuleBody),
    'base.css .header-settings-menu sets overflow-x: hidden'
  );
  assert.ok(
    /overflow-y:\s*auto\s*;/s.test(menuRuleBody),
    'base.css .header-settings-menu enables vertical scrolling via overflow-y: auto'
  );
  assert.ok(
    /overscroll-behavior:\s*contain\s*;/s.test(menuRuleBody),
    'base.css .header-settings-menu contains scroll chaining via overscroll-behavior: contain'
  );
  assert.ok(
    !/(?:^|[;\s])overflow:\s*hidden\s*;/s.test(menuRuleBody),
    'base.css .header-settings-menu must not set overflow: hidden'
  );

  for (const childSel of ['.header-settings-head', '.header-settings-row', '.header-settings-links']) {
    const escaped = childSel.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const childMatch = new RegExp(`(?:^|\\n)${escaped}\\s*\\{([^}]*)\\}`, 's').exec(baseCss);
    assert.ok(childMatch, `base.css defines ${childSel} rule`);
    assert.ok(
      /flex-shrink:\s*0\s*;/s.test(childMatch[1]),
      `base.css ${childSel} sets flex-shrink: 0 to prevent compression while scrolling`
    );
  }

  assert.ok(
    /@media\s*\(max-height:\s*500px\)\s*\{[^@]*\.header-settings-head[^@]*\.header-settings-row[^@]*\.header-settings-links/s.test(baseCss),
    'base.css tightens vertical padding on short viewports via @media (max-height: 500px)'
  );

  const dadesHtml = read('public/dades.html');
  const telemetryBeaconMatch = /<div\b[^>]*class="[^"]*\btelemetry-beacon\b[^"]*"[^>]*>/.exec(dadesHtml);
  assert.ok(telemetryBeaconMatch, 'public/dades.html renders .telemetry-beacon');
  assert.ok(
    /class="[^"]*\bnerd-only\b[^"]*"/.test(telemetryBeaconMatch[0]),
    'public/dades.html .telemetry-beacon includes nerd-only class'
  );

  const dataHealthMatch = /<section\b[^>]*id="data-health-container"[^>]*>/.exec(dadesHtml);
  assert.ok(dataHealthMatch, 'public/dades.html renders #data-health-container');
  assert.ok(
    /class="[^"]*\bnerd-only\b[^"]*"/.test(dataHealthMatch[0]),
    'public/dades.html #data-health-container includes nerd-only class'
  );

  ok('all five HTML pages, Observatori .nerd-only gates, and base.css satisfy Settings popover and .nerd-only contracts');
}

function createClassList() {
  const classes = new Set();
  return {
    add(...items) {
      for (const c of items) if (c) classes.add(c);
    },
    remove(...items) {
      for (const c of items) classes.delete(c);
    },
    toggle(c, force) {
      if (force === undefined) {
        if (classes.has(c)) {
          classes.delete(c);
          return false;
        }
        classes.add(c);
        return true;
      }
      if (force) {
        classes.add(c);
        return true;
      }
      classes.delete(c);
      return false;
    },
    contains(c) {
      return classes.has(c);
    }
  };
}

function createStubElement(id = '', { initialAttrs = {}, hidden = false } = {}) {
  const attrs = new Map(Object.entries(initialAttrs));
  const listeners = new Map();
  let focusCalls = 0;

  return {
    id,
    hidden,
    textContent: '',
    dataset: {},
    classList: createClassList(),
    setAttribute(k, v) {
      attrs.set(k, String(v));
    },
    getAttribute(k) {
      return attrs.has(k) ? attrs.get(k) : null;
    },
    removeAttribute(k) {
      attrs.delete(k);
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatch(type, ev = {}) {
      let stopped = false;
      const eventObj = {
        type,
        target: this,
        stopPropagation() { stopped = true; },
        ...ev
      };
      for (const fn of listeners.get(type) || []) fn(eventObj);
      return { stopped, event: eventObj };
    },
    click(ev = {}) {
      return this.dispatch('click', ev);
    },
    focus() {
      focusCalls += 1;
    },
    getFocusCalls() {
      return focusCalls;
    },
    getListenerCount(type) {
      return (listeners.get(type) || []).length;
    }
  };
}

function runUtilsSandbox({
  initialStorage = {},
  throwStorage = false,
  omitStorage = false,
  i18n = null,
  includeSettings = true,
  nerdButtonCount = 1,
  autoDomContentLoaded = true
} = {}) {
  const rootAttrs = new Map();
  const docListeners = new Map();
  const storageMap = new Map(Object.entries(initialStorage));

  const nerdButtons = Array.from({ length: nerdButtonCount }, (_, i) =>
    createStubElement(`btn-nerd-toggle-${i}`, { initialAttrs: { 'aria-pressed': 'false' } })
  );

  const settingsBtn = includeSettings
    ? createStubElement('btn-header-settings', {
        initialAttrs: {
          'aria-haspopup': 'dialog',
          'aria-expanded': 'false',
          'aria-controls': 'header-settings-menu'
        }
      })
    : null;
  const settingsMenu = includeSettings
    ? createStubElement('header-settings-menu', { hidden: true })
    : null;
  const insideChild = createStubElement('inside-settings-child');
  const outsideNode = createStubElement('outside-node');
  const settingsWrap = includeSettings
    ? {
        id: 'header-settings-wrap',
        contains(target) {
          return target === settingsWrap || target === settingsBtn || target === settingsMenu || target === insideChild;
        }
      }
    : null;

  const elementsById = new Map();
  if (includeSettings) {
    elementsById.set('header-settings-wrap', settingsWrap);
    elementsById.set('btn-header-settings', settingsBtn);
    elementsById.set('header-settings-menu', settingsMenu);
  }

  const documentObj = {
    documentElement: {
      setAttribute(k, v) { rootAttrs.set(k, String(v)); },
      getAttribute(k) { return rootAttrs.has(k) ? rootAttrs.get(k) : null; },
      removeAttribute(k) { rootAttrs.delete(k); }
    },
    getElementById(id) {
      return elementsById.get(id) || null;
    },
    querySelectorAll(sel) {
      if (sel === '[data-nerd-toggle]') return nerdButtons;
      return [];
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    }
  };

  function dispatchDocumentEvent(type, ev = {}) {
    for (const fn of docListeners.get(type) || []) fn({ type, ...ev });
  }

  let localStorageStub;
  if (omitStorage) {
    localStorageStub = undefined;
  } else if (throwStorage) {
    localStorageStub = {
      getItem() { throw new Error('storage blocked'); },
      setItem() { throw new Error('storage blocked'); },
      removeItem() { throw new Error('storage blocked'); }
    };
  } else {
    localStorageStub = {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); },
      removeItem(k) { storageMap.delete(k); }
    };
  }

  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Map,
    Set,
    RegExp,
    document: documentObj,
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    localStorage: localStorageStub
  };
  if (i18n) sandbox.ArriboI18n = i18n;
  sandbox.window = sandbox;
  sandbox.self = sandbox;

  fl.loadSharedUtils(sandbox);

  if (autoDomContentLoaded) {
    dispatchDocumentEvent('DOMContentLoaded');
  }

  return {
    sandbox,
    rootAttrs,
    storageMap,
    nerdButtons,
    nerdBtn: nerdButtons[0],
    settingsWrap,
    settingsBtn,
    settingsMenu,
    insideChild,
    outsideNode,
    dispatchDocumentEvent,
    getDocListenerCount(type) {
      return (docListeners.get(type) || []).length;
    }
  };
}

// 2. Nerd mode lifecycle: default off, startup restore, click toggling, arribo:lang sync, storage errors.
{
  // Default off state without ArriboI18n.
  const s1 = runUtilsSandbox({ nerdButtonCount: 2 });
  assert.equal(s1.rootAttrs.get('data-nerd-mode'), undefined, 'default state leaves data-nerd-mode unset');
  assert.equal(s1.storageMap.has('arribo_nerd_mode'), false, 'default state does not write arribo_nerd_mode');
  for (const btn of s1.nerdButtons) {
    assert.equal(btn.getAttribute('aria-pressed'), 'false');
    assert.equal(btn.classList.contains('active'), false);
    assert.equal(btn.textContent, 'Inactiu');
  }

  // Click toggles Nerd mode ON and syncs all [data-nerd-toggle] buttons + localStorage.
  s1.nerdBtn.click();
  assert.equal(s1.rootAttrs.get('data-nerd-mode'), 'on');
  assert.equal(s1.storageMap.get('arribo_nerd_mode'), 'on');
  for (const btn of s1.nerdButtons) {
    assert.equal(btn.getAttribute('aria-pressed'), 'true');
    assert.equal(btn.classList.contains('active'), true);
    assert.equal(btn.textContent, 'Actiu');
  }

  // arribo:lang without ArriboI18n keeps fallback labels intact.
  s1.dispatchDocumentEvent('arribo:lang');
  assert.equal(s1.nerdBtn.textContent, 'Actiu');

  // Click again toggles Nerd mode OFF and removes storage key.
  s1.nerdButtons[1].click();
  assert.equal(s1.rootAttrs.get('data-nerd-mode'), undefined);
  assert.equal(s1.storageMap.has('arribo_nerd_mode'), false);
  for (const btn of s1.nerdButtons) {
    assert.equal(btn.getAttribute('aria-pressed'), 'false');
    assert.equal(btn.classList.contains('active'), false);
    assert.equal(btn.textContent, 'Inactiu');
  }

  s1.dispatchDocumentEvent('arribo:lang');
  assert.equal(s1.nerdBtn.textContent, 'Inactiu');

  // Startup restore from localStorage applies data-nerd-mode="on" immediately on script load.
  const s2 = runUtilsSandbox({
    initialStorage: { arribo_nerd_mode: 'on' },
    autoDomContentLoaded: false
  });
  assert.equal(s2.rootAttrs.get('data-nerd-mode'), 'on', 'persisted Nerd mode applies before DOMContentLoaded');
  s2.dispatchDocumentEvent('DOMContentLoaded');
  assert.equal(s2.nerdBtn.getAttribute('aria-pressed'), 'true');
  assert.equal(s2.nerdBtn.classList.contains('active'), true);
  assert.equal(s2.nerdBtn.textContent, 'Actiu');

  // Non-'on' stored values stay off.
  const sOther = runUtilsSandbox({ initialStorage: { arribo_nerd_mode: 'off' } });
  assert.equal(sOther.rootAttrs.get('data-nerd-mode'), undefined);
  assert.equal(sOther.nerdBtn.getAttribute('aria-pressed'), 'false');

  // arribo:lang label refresh with ArriboI18n.t present.
  const translations = {
    en: { 'settings.on': 'On', 'settings.off': 'Off' },
    es: { 'settings.on': 'Activo', 'settings.off': 'Inactivo' }
  };
  let lang = 'en';
  const i18nStub = {
    t(key) {
      return translations[lang][key] || key;
    }
  };
  const s3 = runUtilsSandbox({ i18n: i18nStub });
  assert.equal(s3.nerdBtn.textContent, 'Off');

  lang = 'es';
  s3.dispatchDocumentEvent('arribo:lang');
  assert.equal(s3.nerdBtn.textContent, 'Inactivo', 'arribo:lang refreshes off label via ArriboI18n.t');

  s3.nerdBtn.click();
  assert.equal(s3.nerdBtn.textContent, 'Activo');

  lang = 'en';
  s3.dispatchDocumentEvent('arribo:lang');
  assert.equal(s3.nerdBtn.textContent, 'On', 'arribo:lang refreshes on label via ArriboI18n.t');

  // Safe fallback when localStorage throws on getItem/setItem/removeItem.
  const s4 = runUtilsSandbox({ throwStorage: true });
  assert.equal(s4.rootAttrs.get('data-nerd-mode'), undefined, 'storage error falls back to off on startup');
  assert.equal(s4.nerdBtn.getAttribute('aria-pressed'), 'false');
  s4.nerdBtn.click();
  assert.equal(s4.rootAttrs.get('data-nerd-mode'), 'on', 'toggle on succeeds even when localStorage.setItem throws');
  assert.equal(s4.nerdBtn.getAttribute('aria-pressed'), 'true');
  assert.equal(s4.nerdBtn.classList.contains('active'), true);
  s4.nerdBtn.click();
  assert.equal(s4.rootAttrs.get('data-nerd-mode'), undefined, 'toggle off succeeds even when localStorage.removeItem throws');
  assert.equal(s4.nerdBtn.getAttribute('aria-pressed'), 'false');
  assert.equal(s4.nerdBtn.classList.contains('active'), false);

  // Safe fallback when localStorage is unavailable.
  const s5 = runUtilsSandbox({ omitStorage: true });
  assert.equal(s5.rootAttrs.get('data-nerd-mode'), undefined);
  s5.nerdBtn.click();
  assert.equal(s5.rootAttrs.get('data-nerd-mode'), 'on');

  ok('Nerd mode restores on startup, toggles cleanly, syncs arribo:lang labels, and survives storage errors');
}

// 3. initHeaderSettingsMenu: open/close, stopPropagation, inside/outside click, Escape + focus restore, idempotency.
{
  const s = runUtilsSandbox();

  assert.equal(s.settingsBtn.dataset.settingsBound, '1', 'DOMContentLoaded binds settings button once');
  assert.equal(s.settingsMenu.hidden, true);
  assert.equal(s.settingsBtn.getAttribute('aria-expanded'), 'false');

  // Clicking settings button opens menu and stops propagation.
  const openClick = s.settingsBtn.click();
  assert.equal(openClick.stopped, true, 'button click must call stopPropagation()');
  assert.equal(s.settingsMenu.hidden, false);
  assert.equal(s.settingsBtn.getAttribute('aria-expanded'), 'true');

  // Clicking inside the menu calls stopPropagation() and keeps menu open.
  const menuClick = s.settingsMenu.click();
  assert.equal(menuClick.stopped, true, 'menu click must call stopPropagation()');
  assert.equal(s.settingsMenu.hidden, false);
  assert.equal(s.settingsBtn.getAttribute('aria-expanded'), 'true');

  // Document click whose target is inside #header-settings-wrap does not close the menu.
  s.dispatchDocumentEvent('click', { target: s.insideChild });
  assert.equal(s.settingsMenu.hidden, false, 'click inside wrap must retain open menu');
  assert.equal(s.settingsBtn.getAttribute('aria-expanded'), 'true');

  // Non-Escape keydown leaves menu open and does not focus button.
  s.dispatchDocumentEvent('keydown', { key: 'Enter' });
  assert.equal(s.settingsMenu.hidden, false);
  assert.equal(s.settingsBtn.getFocusCalls(), 0);

  // Document click outside #header-settings-wrap closes the menu.
  s.dispatchDocumentEvent('click', { target: s.outsideNode });
  assert.equal(s.settingsMenu.hidden, true, 'outside click must dismiss menu');
  assert.equal(s.settingsBtn.getAttribute('aria-expanded'), 'false');

  // Escape while closed is a no-op and does not call btn.focus().
  s.dispatchDocumentEvent('keydown', { key: 'Escape' });
  assert.equal(s.settingsMenu.hidden, true);
  assert.equal(s.settingsBtn.getFocusCalls(), 0, 'Escape while closed must not call btn.focus()');

  // Re-open via button click, then close via button click.
  s.settingsBtn.click();
  assert.equal(s.settingsMenu.hidden, false);
  const closeClick = s.settingsBtn.click();
  assert.equal(closeClick.stopped, true);
  assert.equal(s.settingsMenu.hidden, true);
  assert.equal(s.settingsBtn.getAttribute('aria-expanded'), 'false');

  // Re-open via button click, then dismiss with Escape and verify focus restoration.
  s.settingsBtn.click();
  assert.equal(s.settingsMenu.hidden, false);
  s.dispatchDocumentEvent('keydown', { key: 'Escape' });
  assert.equal(s.settingsMenu.hidden, true, 'Escape while open must close menu');
  assert.equal(s.settingsBtn.getAttribute('aria-expanded'), 'false');
  assert.equal(s.settingsBtn.getFocusCalls(), 1, 'Escape dismissal must restore focus to #btn-header-settings');

  // Idempotency: firing DOMContentLoaded again must not attach duplicate settings listeners.
  const btnClicksBefore = s.settingsBtn.getListenerCount('click');
  const menuClicksBefore = s.settingsMenu.getListenerCount('click');
  const docClicksBefore = s.getDocListenerCount('click');
  const docKeydownsBefore = s.getDocListenerCount('keydown');

  s.dispatchDocumentEvent('DOMContentLoaded');
  assert.equal(s.settingsBtn.getListenerCount('click'), btnClicksBefore, 'settingsBound prevents duplicate button click listener');
  assert.equal(s.settingsMenu.getListenerCount('click'), menuClicksBefore, 'settingsBound prevents duplicate menu click listener');
  assert.equal(s.getDocListenerCount('click'), docClicksBefore, 'settingsBound prevents duplicate document click listener');
  assert.equal(s.getDocListenerCount('keydown'), docKeydownsBefore, 'settingsBound prevents duplicate document keydown listener');

  // Single button click still opens cleanly (would toggle open+closed if double-bound).
  s.settingsBtn.click();
  assert.equal(s.settingsMenu.hidden, false);
  s.dispatchDocumentEvent('keydown', { key: 'Escape' });
  assert.equal(s.settingsMenu.hidden, true);
  assert.equal(s.settingsBtn.getFocusCalls(), 2, 'single Escape still restores focus exactly once');

  // Missing settings elements exit cleanly without throwing.
  const sMissing = runUtilsSandbox({ includeSettings: false });
  assert.equal(sMissing.settingsBtn, null);

  ok('initHeaderSettingsMenu handles toggle, stopPropagation, outside click, Escape focus restore, and settingsBound idempotency');
}

console.log('🎉 ALL HEADER SETTINGS & NERD MODE ASSERTIONS PASSED!');
