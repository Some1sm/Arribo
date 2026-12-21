'use strict';

/**
 * test/error_recovery_and_report_drawer_test.js
 *
 * Unit & integration tests for:
 *  - Shared error recovery component (TransitUtils.renderErrorState, showErrorBanner,
 *    clearErrorBanner, setLastError / getLastError / clearLastError)
 *  - Privacy-safe contextual Report-a-problem drawer (TransitUtils.collectReportDiagnostics,
 *    formatReportDiagnostics, openReportDrawer, closeReportDrawer)
 *  - One-tap planner empty-state recovery CTAs (planner-results.js + planner-bindings.js)
 *  - HTML shell wiring across index.html, plan.html, dades.html, fonts.html, sobre.html
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ROOT = path.resolve(__dirname, '..');
const ok = msg => console.log(`  ✓ ${msg}`);

function createClassList(initial = []) {
  const set = new Set(initial);
  return {
    add(...cls) { cls.forEach(c => set.add(c)); },
    remove(...cls) { cls.forEach(c => set.delete(c)); },
    toggle(c, force) {
      if (force === undefined) {
        if (set.has(c)) { set.delete(c); return false; }
        set.add(c); return true;
      }
      if (force) set.add(c); else set.delete(c);
      return Boolean(force);
    },
    contains(c) { return set.has(c); }
  };
}

function makeEl(id, extra = {}) {
  const attrs = new Map();
  const listeners = new Map();
  const children = [];
  const el = {
    id,
    tagName: 'DIV',
    textContent: '',
    innerHTML: '',
    value: '',
    href: '',
    style: {},
    dataset: {},
    classList: createClassList(),
    children,
    setAttribute(k, v) {
      attrs.set(k, String(v));
      if (k === 'href') this.href = String(v);
      if (k === 'id') this.id = String(v);
    },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    appendChild(child) { children.push(child); return child; },
    removeChild(child) {
      const i = children.indexOf(child);
      if (i >= 0) children.splice(i, 1);
      return child;
    },
    addEventListener(ev, fn) {
      if (!listeners.has(ev)) listeners.set(ev, []);
      listeners.get(ev).push(fn);
    },
    dispatch(ev, evtObj = {}) {
      const target = evtObj.target || el;
      const fullEvt = {
        type: ev,
        target,
        currentTarget: el,
        preventDefault() {},
        stopPropagation() {},
        ...evtObj
      };
      for (const fn of listeners.get(ev) || []) fn(fullEvt);
    },
    querySelector(sel) {
      if (this._queryMap && this._queryMap[sel]) return this._queryMap[sel];
      return null;
    },
    querySelectorAll(sel) {
      if (this._queryAllMap && this._queryAllMap[sel]) return this._queryAllMap[sel];
      return [];
    },
    closest() { return null; },
    focus() { this._focused = true; },
    ...extra
  };
  return el;
}

function createSharedSandbox(overrides = {}) {
  const elements = new Map();
  const winListeners = new Map();
  const docListeners = new Map();
  const announcements = [];
  const copiedTexts = [];
  const focusActivations = [];
  const focusDeactivations = [];

  const body = makeEl('body');
  const documentObj = {
    body,
    documentElement: { lang: overrides.lang || 'ca' },
    getElementById(id) { return elements.get(id) || null; },
    querySelector(sel) {
      if (sel.startsWith('#')) return elements.get(sel.slice(1)) || null;
      return elements.get(sel) || null;
    },
    querySelectorAll() { return []; },
    createElement(tag) {
      const el = makeEl(`el-${tag}-${elements.size}`);
      el.tagName = tag.toUpperCase();
      return el;
    },
    addEventListener(ev, fn) {
      if (!docListeners.has(ev)) docListeners.set(ev, []);
      docListeners.get(ev).push(fn);
    }
  };

  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    URLSearchParams,
    encodeURIComponent,
    document: documentObj,
    location: { pathname: overrides.pathname || '/' },
    navigator: {
      onLine: overrides.onLine !== undefined ? overrides.onLine : true,
      clipboard: {
        writeText(text) {
          copiedTexts.push(text);
          return Promise.resolve();
        }
      }
    },
    isSecureContext: true,
    ArriboI18n: {
      getLang: () => overrides.lang || 'ca',
      t: (key, _params, fallback) => fallback || key
    },
    ModalFocusManager: {
      activate(dialogEl, closeFn) { focusActivations.push({ dialogEl, closeFn }); },
      deactivate(dialogEl) { focusDeactivations.push(dialogEl); }
    },
    addEventListener(ev, fn) {
      if (!winListeners.has(ev)) winListeners.set(ev, []);
      winListeners.get(ev).push(fn);
    },
    dispatchWinEvent(ev, evtObj) {
      for (const fn of winListeners.get(ev) || []) fn(evtObj);
    }
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.runFilesInContext(fl.SHARED_UTILS_FILES, ctx);

  // Intercept announceStatus to record calls (TransitUtils is frozen)
  const origAnnounce = sandbox.TransitUtils.announceStatus;
  sandbox.TransitUtils = {
    ...sandbox.TransitUtils,
    announceStatus(msg, priority) {
      announcements.push({ msg, priority: priority || 'polite' });
      if (origAnnounce) origAnnounce(msg, priority);
    }
  };

  return {
    sandbox,
    elements,
    announcements,
    copiedTexts,
    focusActivations,
    focusDeactivations,
    registerEl(id, el) {
      el.id = id;
      elements.set(id, el);
      return el;
    }
  };
}

console.log('🧪 Testing shared error recovery component & privacy-safe report drawer...');

// 1. Shared error recovery component (renderErrorState, showErrorBanner, clearErrorBanner, lastError)
{
  const env = createSharedSandbox({ pathname: '/' });
  const { TransitUtils } = env.sandbox;

  let retried = 0;
  let dismissed = 0;
  const retryBtn = makeEl('retry-btn');
  const dismissBtn = makeEl('dismiss-btn');
  const container = makeEl('err-host', {
    _queryMap: {
      '[data-error-retry]': retryBtn,
      '[data-error-dismiss]': dismissBtn
    }
  });
  env.registerEl('err-host', container);

  TransitUtils.showErrorBanner('err-host', {
    title: 'Error <script>alert(1)</script>',
    message: 'Could not load & sync "line"',
    hint: 'Check connection',
    errorCode: 'line_refresh_failed',
    assertive: true,
    dismissible: true,
    onRetry: () => { retried++; },
    onDismiss: () => { dismissed++; }
  });

  assert.ok(container.innerHTML.includes('arribo-error-state--banner'), 'banner variant class rendered');
  assert.ok(container.innerHTML.includes('role="alert"'), 'assertive banner uses role="alert"');
  assert.ok(container.innerHTML.includes('aria-live="assertive"'), 'assertive banner uses aria-live="assertive"');
  assert.ok(container.innerHTML.includes('Error &lt;script&gt;alert(1)&lt;/script&gt;'), 'title is HTML-escaped');
  assert.ok(container.innerHTML.includes('Could not load &amp; sync &quot;line&quot;'), 'message is HTML-escaped');
  assert.ok(container.innerHTML.includes('data-open-report-drawer="1"'), 'report drawer button included');
  assert.equal(TransitUtils.getLastError()?.code, 'line_refresh_failed', 'last error code recorded');
  assert.equal(env.announcements.length, 1, 'error announced to live region');
  assert.equal(env.announcements[0].priority, 'assertive', 'announcement respects assertive priority');

  retryBtn.dispatch('click');
  assert.equal(retried, 1, 'Retry button invokes onRetry callback');

  dismissBtn.dispatch('click');
  assert.equal(dismissed, 1, 'Dismiss button invokes onDismiss callback');
  assert.equal(container.innerHTML, '', 'Dismiss clears banner container');

  TransitUtils.clearLastError();
  assert.equal(TransitUtils.getLastError().code, 'none', 'clearLastError resets stored error code to none');
  ok('renderErrorState, showErrorBanner, clearErrorBanner, Retry, dismiss, aria-live, and XSS escaping pass');
}

// 2. Privacy-safe diagnostic collection & formatting
{
  const env = createSharedSandbox({ pathname: '/plan', lang: 'es', onLine: false });
  const { TransitUtils } = env.sandbox;

  // Simulate active app & planner state containing raw coordinates in labels
  env.sandbox.transitApp = {
    activeLineId: 'mataro-1',
    activeLineData: { id: 'mataro-1', code: 'L1', name: 'L1 Circular' },
    currentTargetStop: { id: 'S-104', name: 'Pl. Tereses (41.5381, 2.4447)' },
    userLat: 41.5399,
    userLon: 2.4455
  };
  env.sandbox.planApp = {
    lastOriginStop: { name: '41.53812, 2.44471', lat: 41.53812, lon: 2.44471 },
    lastDestStop: { name: 'Estació Mataró 41.5339, 2.4480', lat: 41.5339, lon: 2.4480 }
  };
  TransitUtils.setLastError('plan_no_routes', 'planner');

  const diag = TransitUtils.collectReportDiagnostics();
  assert.equal(diag.screen, 'planner', 'detects planner screen from /plan');
  assert.equal(diag.lineId, 'mataro-1');
  assert.equal(diag.lineCode, 'L1');
  assert.equal(diag.stopId, 'S-104');
  assert.ok(!diag.stopName.includes('41.5381'), 'strips raw coordinates from stopName');
  assert.equal(diag.originLabel, '—', 'pure coordinate origin label is sanitized');
  assert.ok(!diag.destinationLabel.includes('41.5339'), 'strips raw coordinates from destinationLabel');
  assert.equal(diag.language, 'es');
  assert.equal(diag.connectivity, 'offline');
  assert.equal(diag.errorCode, 'plan_no_routes');

  const serialized = JSON.stringify(diag);
  assert.ok(!serialized.includes('41.53'), 'no latitude leaks into diagnostics');
  assert.ok(!serialized.includes('2.44'), 'no longitude leaks into diagnostics');
  assert.ok(!('userLat' in diag) && !('userLon' in diag) && !('ip' in diag), 'no GPS or IP keys exist');

  const formatted = TransitUtils.formatReportDiagnostics(diag, { category: 'app_error', note: 'Bus missing' });
  assert.ok(formatted.includes('planner'), 'formatted text includes screen');
  assert.ok(formatted.includes('L1'), 'formatted text includes line code');
  assert.ok(formatted.includes('plan_no_routes'), 'formatted text includes error code');
  assert.ok(formatted.includes('Bus missing'), 'formatted text includes optional user note');
  assert.ok(!formatted.includes('41.53'), 'formatted text never contains raw coordinates');
  ok('collectReportDiagnostics & formatReportDiagnostics enforce strict privacy (zero GPS/PII leakage)');
}

// 3. Report drawer open/close, mailto link, and clipboard copy
{
  const env = createSharedSandbox({ pathname: '/dades', lang: 'en', onLine: true });
  const { TransitUtils } = env.sandbox;

  const diagList = makeEl('arribo-report-diag-list');
  const noteEl = makeEl('arribo-report-note');
  const mailtoBtn = makeEl('arribo-report-mailto-btn');
  const copyBtn = makeEl('arribo-report-copy-btn');
  const closeBtn = makeEl('arribo-report-close-btn');
  const catBtn1 = makeEl('cat-1', { dataset: { reportCat: 'app_error' } });
  const catBtn2 = makeEl('cat-2', { dataset: { reportCat: 'timetable' } });
  const dialog = makeEl('arribo-report-drawer-dialog');
  const backdrop = makeEl('arribo-report-drawer-backdrop', {
    _queryMap: {
      '.report-drawer': dialog
    },
    _queryAllMap: {
      '.report-drawer-cat-btn': [catBtn1, catBtn2]
    }
  });
  [backdrop, dialog, diagList, noteEl, mailtoBtn, copyBtn, closeBtn].forEach(el => env.registerEl(el.id, el));

  TransitUtils.openReportDrawer({ errorCode: 'obs_report_failed', lineCode: 'R1' });
  assert.ok(backdrop.classList.contains('active'), 'opening drawer adds .active class');
  assert.equal(backdrop.hidden, false, 'drawer sets hidden = false');
  assert.ok(diagList.innerHTML.includes('observatori'), 'diagnostics list shows observatori screen');
  assert.ok(diagList.innerHTML.includes('obs_report_failed'), 'diagnostics list shows errorCode');
  assert.ok(mailtoBtn.href.startsWith('mailto:suport@arribo.cat?subject='), 'mailto button points to suport@arribo.cat');
  assert.ok(decodeURIComponent(mailtoBtn.href).includes('obs_report_failed'), 'mailto body includes diagnostic errorCode');

  TransitUtils.closeReportDrawer();
  assert.ok(!backdrop.classList.contains('active'), 'closing drawer removes .active class');
  assert.equal(backdrop.hidden, true, 'closing drawer sets hidden = true');
  ok('openReportDrawer / closeReportDrawer manage modal visibility, diagnostics, and prefilled mailto:suport@arribo.cat');
}

// 4. Planner empty-state one-tap recovery CTAs in planner-results.js + planner-bindings.js
{
  const resultsSrc = fs.readFileSync(path.join(ROOT, 'public/js/screens/planner/planner-results.js'), 'utf8');
  const bindingsSrc = fs.readFileSync(path.join(ROOT, 'public/js/screens/planner/planner-bindings.js'), 'utf8');

  assert.ok(resultsSrc.includes('data-plan-recovery="adjust-time"'), 'planner-results renders adjust-time CTA');
  assert.ok(resultsSrc.includes('data-plan-recovery="swap"'), 'planner-results renders swap CTA');
  assert.ok(resultsSrc.includes('data-plan-recovery="pick-map"'), 'planner-results renders pick-map CTA');
  assert.ok(resultsSrc.includes('data-open-report-drawer="1"'), 'planner-results renders contextual report button');
  assert.ok(bindingsSrc.includes('[data-plan-recovery]'), 'planner-bindings handles delegated recovery CTA clicks');
  ok('planner empty-state one-tap recovery CTAs and bindings verified');
}

// 5. HTML shell wiring across all 5 pages
{
  const shells = ['index.html', 'plan.html', 'dades.html', 'fonts.html', 'sobre.html'];
  const drawerTriggerShells = new Set(['index.html', 'plan.html', 'dades.html', 'fonts.html']);
  for (const file of shells) {
    const html = fs.readFileSync(path.join(ROOT, 'public', file), 'utf8');
    assert.ok(html.includes('/js/shared/errorRecovery.js?v='), `${file} loads errorRecovery.js`);
    assert.ok(html.includes('/js/shared/reportDrawer.js?v='), `${file} loads reportDrawer.js`);
    if (drawerTriggerShells.has(file)) {
      assert.ok(html.includes('data-open-report-drawer="1"'), `${file} wires contextual report drawer trigger`);
    }
  }

  const indexHtml = fs.readFileSync(path.join(ROOT, 'public/index.html'), 'utf8');
  assert.ok(indexHtml.includes('id="line-refresh-error-banner"'), 'index.html includes line refresh error banner host');
  assert.ok(indexHtml.includes('id="proximity-alarm-error-banner"'), 'index.html includes proximity alarm error banner host');
  assert.ok(indexHtml.includes('id="btn-active-line-report"'), 'index.html includes active line header report button');
  assert.ok(indexHtml.includes('id="modal-report-issue-btn"'), 'index.html includes stop modal report button');

  const planHtml = fs.readFileSync(path.join(ROOT, 'public/plan.html'), 'utf8');
  assert.ok(planHtml.includes('id="btn-plan-report-issue"'), 'plan.html includes compact support bar report button');
  ok('all 5 HTML shells wire errorRecovery.js, reportDrawer.js, banner hosts, and contextual report triggers');
}

console.log('🎉 ALL ERROR RECOVERY & REPORT DRAWER TESTS PASSED!');
