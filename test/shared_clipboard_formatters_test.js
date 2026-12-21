'use strict';

/**
 * test/shared_clipboard_formatters_test.js
 *
 * Unit & integration tests for:
 *  - TransitUtils.copyTextWithFeedback (Clipboard API, execCommand fallback,
 *    prompt/onFallback fallback, selector resolution, WeakMap timer deduplication)
 *  - TransitUtils.formatSignedDelay and TransitUtils.formatPct
 *  - Screen delegations in stops-browser.js, obs-core.js, obs-incidents-export.js,
 *    and obs-termometre.js
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function createFakeTimers() {
  let nextId = 1;
  const timers = new Map();
  return {
    timers,
    setTimeout(fn, ms) {
      const id = nextId++;
      timers.set(id, { id, fn, ms, cleared: false });
      return id;
    },
    clearTimeout(id) {
      timers.delete(id);
    },
    fireAll() {
      const pending = Array.from(timers.values());
      timers.clear();
      for (const t of pending) t.fn();
    }
  };
}

function makeEl(id, extra = {}) {
  const attrs = new Map();
  const listeners = new Map();
  return {
    id,
    textContent: '',
    innerHTML: '',
    value: '',
    style: {},
    dataset: {},
    selected: 0,
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    select() { this.selected++; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(ev, fn) {
      if (!listeners.has(ev)) listeners.set(ev, []);
      listeners.get(ev).push(fn);
    },
    dispatch(ev, evtObj) {
      for (const fn of listeners.get(ev) || []) fn(evtObj);
    },
    ...extra
  };
}

function createSharedUtilsEnv(overrides = {}) {
  const fakeTimers = createFakeTimers();
  const elements = new Map();
  const bodyChildren = [];
  const prompts = [];
  const createdElements = [];

  const documentObj = {
    body: {
      appendChild(el) { bodyChildren.push(el); },
      removeChild(el) {
        const idx = bodyChildren.indexOf(el);
        if (idx >= 0) bodyChildren.splice(idx, 1);
      }
    },
    getElementById(id) { return elements.get(id) || null; },
    querySelector(sel) {
      if (sel.startsWith('#')) return elements.get(sel.slice(1)) || null;
      return elements.get(sel) || null;
    },
    createElement(tag) {
      const el = makeEl(`created-${tag}-${createdElements.length}`);
      el.tagName = tag.toUpperCase();
      createdElements.push(el);
      return el;
    },
    execCommand() { return false; }
  };

  const i18n = {
    lang: 'ca',
    t(k, vars) {
      if (!vars) return k;
      return `${k}:${Object.entries(vars).map(([a, b]) => `${a}=${b}`).join(',')}`;
    }
  };

  const sandbox = {
    console,
    setTimeout: fakeTimers.setTimeout,
    clearTimeout: fakeTimers.clearTimeout,
    Map, Set, WeakMap, Date, Math, JSON, Array, Object, String, Number, Boolean, Promise, RegExp, Error,
    encodeURIComponent,
    navigator: {},
    document: documentObj,
    isSecureContext: true,
    ArriboI18n: i18n,
    prompt(msg, val) { prompts.push({ msg, val }); },
    addEventListener() {},
    ...overrides
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);

  return {
    sandbox,
    TransitUtils: sandbox.TransitUtils,
    fakeTimers,
    elements,
    bodyChildren,
    prompts,
    createdElements,
    documentObj,
    i18n
  };
}

async function testCopyTextWithFeedbackClipboardApi() {
  const writes = [];
  const env = createSharedUtilsEnv({
    navigator: {
      clipboard: {
        async writeText(str) { writes.push(str); }
      }
    }
  });

  // Text feedback via #id selector + onSuccess + restore after durationMs
  const btn = makeEl('btn-copy', { textContent: 'Copiar' });
  env.elements.set('btn-copy', btn);
  let onSuccessCalls = 0;

  const copied = await env.TransitUtils.copyTextWithFeedback('hello world', '#btn-copy', {
    feedbackText: 'Copiat!',
    durationMs: 2500,
    onSuccess: () => { onSuccessCalls++; }
  });

  assert.equal(copied, true);
  assert.deepEqual(writes, ['hello world']);
  assert.equal(onSuccessCalls, 1);
  assert.equal(btn.textContent, 'Copiat!');
  assert.equal(env.fakeTimers.timers.size, 1);
  const [timerEntry] = env.fakeTimers.timers.values();
  assert.equal(timerEntry.ms, 2500);

  env.fakeTimers.fireAll();
  assert.equal(btn.textContent, 'Copiar');
  assert.equal(env.prompts.length, 0);

  // HTML feedback via direct element reference
  const htmlBtn = makeEl('btn-html', { innerHTML: '<span>Copiar informe</span>' });
  const copiedHtml = await env.TransitUtils.copyTextWithFeedback('report body', htmlBtn, {
    feedbackHtml: '<span>Copiat!</span>',
    durationMs: 3000
  });
  assert.equal(copiedHtml, true);
  assert.equal(htmlBtn.innerHTML, '<span>Copiat!</span>');
  const [htmlTimer] = env.fakeTimers.timers.values();
  assert.equal(htmlTimer.ms, 3000);
  env.fakeTimers.fireAll();
  assert.equal(htmlBtn.innerHTML, '<span>Copiar informe</span>');

  // Null button still succeeds and fires onSuccess
  let nullBtnSuccess = 0;
  const copiedNullBtn = await env.TransitUtils.copyTextWithFeedback('link', null, {
    onSuccess: () => { nullBtnSuccess++; }
  });
  assert.equal(copiedNullBtn, true);
  assert.equal(nullBtnSuccess, 1);
  assert.equal(env.fakeTimers.timers.size, 0);

  ok('copyTextWithFeedback handles Clipboard API, #id/element/null targets, text/HTML feedback, and onSuccess');
}

async function testCopyTextWithFeedbackExecCommandFallback() {
  // 1. navigator.clipboard.writeText rejects -> falls back to execCommand('copy')
  const env = createSharedUtilsEnv({
    navigator: {
      clipboard: {
        async writeText() { throw new Error('NotAllowedError'); }
      }
    }
  });
  let execCalls = 0;
  env.documentObj.execCommand = (cmd) => {
    execCalls++;
    assert.equal(cmd, 'copy');
    assert.equal(env.bodyChildren.length, 1, 'textarea is attached during execCommand');
    assert.equal(env.bodyChildren[0].value, 'fallback-text');
    assert.equal(env.bodyChildren[0].getAttribute('readonly'), '');
    assert.equal(env.bodyChildren[0].selected, 1);
    return true;
  };

  const btn = makeEl('btn-fb', { textContent: 'Share' });
  let onSuccessCalls = 0;
  const okRes = await env.TransitUtils.copyTextWithFeedback('fallback-text', btn, {
    feedbackText: 'Done',
    durationMs: 1800,
    onSuccess: () => { onSuccessCalls++; }
  });

  assert.equal(okRes, true);
  assert.equal(execCalls, 1);
  assert.equal(env.bodyChildren.length, 0, 'textarea is removed in finally');
  assert.equal(onSuccessCalls, 1);
  assert.equal(btn.textContent, 'Done');
  assert.equal(env.prompts.length, 0);
  env.fakeTimers.fireAll();
  assert.equal(btn.textContent, 'Share');

  // 2. isSecureContext === false skips navigator.clipboard and uses execCommand
  let writeCalledInInsecure = false;
  const envInsecure = createSharedUtilsEnv({
    isSecureContext: false,
    navigator: {
      clipboard: {
        async writeText() { writeCalledInInsecure = true; }
      }
    }
  });
  envInsecure.documentObj.execCommand = () => true;
  const insecureRes = await envInsecure.TransitUtils.copyTextWithFeedback('insecure-ctx');
  assert.equal(insecureRes, true);
  assert.equal(writeCalledInInsecure, false, 'clipboard API skipped when isSecureContext is false');

  ok('copyTextWithFeedback falls back to execCommand on rejection or insecure context and cleans up textarea');
}

async function testCopyTextWithFeedbackPromptFallback() {
  const env = createSharedUtilsEnv({
    navigator: {
      clipboard: {
        async writeText() { throw new Error('denied'); }
      }
    }
  });
  env.documentObj.execCommand = () => false;

  const btn = makeEl('btn-prompt', { textContent: 'Original' });
  let onSuccessCalls = 0;

  const res = await env.TransitUtils.copyTextWithFeedback('copy-me', btn, {
    feedbackText: 'Copied',
    promptLabel: 'Manual copy:',
    onSuccess: () => { onSuccessCalls++; }
  });

  assert.equal(res, false);
  assert.equal(onSuccessCalls, 0);
  assert.equal(btn.textContent, 'Original', 'button label unchanged on fallback');
  assert.equal(env.fakeTimers.timers.size, 0);
  assert.deepEqual(env.prompts, [{ msg: 'Manual copy:', val: 'copy-me' }]);

  // Custom onFallback overrides prompt
  const fallbackValues = [];
  const resCustom = await env.TransitUtils.copyTextWithFeedback('copy-custom', btn, {
    useExecCommand: false,
    onFallback: (val) => fallbackValues.push(val)
  });
  assert.equal(resCustom, false);
  assert.deepEqual(fallbackValues, ['copy-custom']);
  assert.equal(env.prompts.length, 1);

  ok('copyTextWithFeedback falls back to prompt / onFallback when clipboard and execCommand fail');
}

async function testCopyTextWithFeedbackWeakMapDeduplication() {
  const env = createSharedUtilsEnv({
    navigator: {
      clipboard: {
        async writeText() {}
      }
    }
  });

  // Rapid clicks on text button must preserve ORIGINAL text, not temporary feedbackText
  const btn = makeEl('btn-rapid', { textContent: 'Copiar taula' });
  await env.TransitUtils.copyTextWithFeedback('first', btn, { feedbackText: 'Copiat!', durationMs: 2500 });
  assert.equal(btn.textContent, 'Copiat!');
  assert.equal(env.fakeTimers.timers.size, 1);
  const firstTimerId = Array.from(env.fakeTimers.timers.keys())[0];

  // Second click before first timer fires
  await env.TransitUtils.copyTextWithFeedback('second', btn, { feedbackText: 'Copiat!', durationMs: 2500 });
  assert.equal(btn.textContent, 'Copiat!');
  assert.equal(env.fakeTimers.timers.size, 1, 'previous timer cleared on rapid second click');
  const secondTimerId = Array.from(env.fakeTimers.timers.keys())[0];
  assert.notEqual(secondTimerId, firstTimerId, 'a fresh timer replaced the previous one');

  env.fakeTimers.fireAll();
  assert.equal(btn.textContent, 'Copiar taula', 'restores true original label after rapid clicks');

  // Rapid clicks on HTML button must preserve ORIGINAL innerHTML
  const htmlBtn = makeEl('btn-rapid-html', { innerHTML: '<span>Copiar</span>' });
  await env.TransitUtils.copyTextWithFeedback('a', htmlBtn, { feedbackHtml: '<span>✓</span>', durationMs: 3000 });
  await env.TransitUtils.copyTextWithFeedback('b', htmlBtn, { feedbackHtml: '<span>✓</span>', durationMs: 3000 });
  assert.equal(env.fakeTimers.timers.size, 1);
  env.fakeTimers.fireAll();
  assert.equal(htmlBtn.innerHTML, '<span>Copiar</span>');

  ok('copyTextWithFeedback deduplicates rapid clicks via WeakMap without clobbering original label/HTML');
}

function testFormatSignedDelayAndFormatPct() {
  const env = createSharedUtilsEnv();
  const { formatSignedDelay, formatPct } = env.TransitUtils;

  // formatSignedDelay core cases
  assert.equal(formatSignedDelay(-8), '-8 min');
  assert.equal(formatSignedDelay(-0.3), '-0.3 min');
  assert.equal(formatSignedDelay(0), '0 min');
  assert.equal(formatSignedDelay(-0), '0 min');
  assert.equal(formatSignedDelay(2.5), '+2.5 min');
  assert.equal(formatSignedDelay(null), '—');
  assert.equal(formatSignedDelay(undefined), '—');
  assert.equal(formatSignedDelay(''), '—');
  assert.equal(formatSignedDelay(NaN), '—');
  assert.equal(formatSignedDelay(Infinity), '—');
  assert.equal(formatSignedDelay(-Infinity), '—');
  assert.equal(formatSignedDelay(null, ' min', { empty: '--' }), '--');
  assert.equal(formatSignedDelay(-0.3, 'm'), '-0.3m');
  assert.equal(formatSignedDelay(2.5, 'm'), '+2.5m');
  assert.equal(formatSignedDelay(0, 'm'), '0m');
  assert.equal(formatSignedDelay(-0.01, ' min', { fixed: 1 }), '0.0 min');
  assert.equal(formatSignedDelay(-0.3, ' min', { dec: true }), '-0,3 min');
  assert.equal(formatSignedDelay(-0.3, ' min', { dec: true, lang: 'en' }), '-0.3 min');
  assert.equal(formatSignedDelay(1.25, ' min', { fixed: 1, dec: true, lang: 'es' }), '+1,3 min');

  // formatPct core cases
  assert.equal(formatPct(92.4), '92.4%');
  assert.equal(formatPct(0), '0%');
  assert.equal(formatPct(-0), '0%');
  assert.equal(formatPct(-0.01, { fixed: 1 }), '0.0%');
  assert.equal(formatPct(92.4, { fixed: 1, dec: true }), '92,4%');
  assert.equal(formatPct(92.4, { fixed: 1, dec: true, lang: 'en' }), '92.4%');
  assert.equal(formatPct(88, { suffix: ' %' }), '88 %');
  assert.equal(formatPct(null), '—');
  assert.equal(formatPct(undefined), '—');
  assert.equal(formatPct(''), '—');
  assert.equal(formatPct(NaN), '—');
  assert.equal(formatPct(Infinity), '—');
  assert.equal(formatPct(null, { empty: '--' }), '--');

  // Respects ArriboI18n.lang when opts.lang is omitted
  env.i18n.lang = 'en';
  assert.equal(formatSignedDelay(-0.3, ' min', { dec: true }), '-0.3 min');
  assert.equal(formatPct(92.4, { dec: true }), '92.4%');

  ok('TransitUtils.formatSignedDelay and TransitUtils.formatPct handle rounding, -0, locale decimals, and fallbacks');
}

async function testScreenDelegations() {
  // 1. Main app stops-browser.js: copyToClipboard delegates to TransitUtils.copyTextWithFeedback & fallbackCopyText removed
  {
    const writes = [];
    const env = createSharedUtilsEnv({
      navigator: {
        language: 'ca',
        clipboard: { async writeText(str) { writes.push(str); } }
      },
      localStorage: { getItem() { return null; }, setItem() {} },
      history: { replaceState() {}, pushState() {} },
      location: { hash: '', search: '', pathname: '/', origin: 'http://localhost' },
      matchMedia: () => ({ matches: false, addEventListener() {} }),
      setInterval() { return 0; },
      clearInterval() {}
    });
    fl.runFilesInContext([fl.STOP_FEATURES_FILE], env.sandbox);
    fl.loadMainApp(env.sandbox);
    vm.runInContext('this.__TransitApp = TransitApp;', env.sandbox);

    assert.equal(env.sandbox.__TransitApp.prototype.fallbackCopyText, undefined, 'fallbackCopyText must be deleted');
    const app = Object.create(env.sandbox.__TransitApp.prototype);
    const toasts = [];
    app.showToast = (msg) => toasts.push(msg);

    await app.copyToClipboard('https://arribo.cat/#l1', 'Enllaç copiat');
    assert.deepEqual(writes, ['https://arribo.cat/#l1']);
    assert.deepEqual(toasts, ['Enllaç copiat']);

    // Default success message when omitted
    await app.copyToClipboard('https://arribo.cat/#l2');
    assert.deepEqual(toasts, ['Enllaç copiat', 'app.shareCopied']);

    // Prompt fallback when clipboard & execCommand fail
    env.sandbox.navigator.clipboard.writeText = async () => { throw new Error('fail'); };
    env.documentObj.execCommand = () => false;
    await app.copyToClipboard('https://arribo.cat/#l3');
    assert.deepEqual(env.prompts, [{ msg: 'app.sharePrompt', val: 'https://arribo.cat/#l3' }]);
  }

  // 2. Observatori: obs-core.js, obs-incidents-export.js, obs-termometre.js
  {
    const writes = [];
    const env = createSharedUtilsEnv({
      navigator: {
        clipboard: { async writeText(str) { writes.push(str); } }
      },
      location: { search: '' },
      AbortController,
      URLSearchParams,
      Intl,
      requestAnimationFrame: fn => fn(),
      setInterval() { return 0; },
      clearInterval() {}
    });
    fl.loadObservatori(env.sandbox);
    const app = Object.create(env.sandbox.ObservatoriApp.prototype);

    // formatSignedDelay delegates to TransitUtils and respects this.lang() & opts.lang
    env.i18n.lang = 'ca';
    assert.equal(app.formatSignedDelay(-0.3, ' min', { dec: true }), '-0,3 min');
    assert.equal(app.formatSignedDelay(-0.3, ' min', { dec: true, lang: 'en' }), '-0.3 min');
    env.i18n.lang = 'en';
    assert.equal(app.formatSignedDelay(-0.3, ' min', { dec: true }), '-0.3 min');

    // copyEdgeCases / copyAnomaliesReport / copyInvestigationReport
    const ecBtn = makeEl('btn-copy-edge-cases', { textContent: 'Copiar taula' });
    const anomBtn = makeEl('btn-copy-anomalies-report', { innerHTML: '<span>Copiar anom</span>' });
    const invBtn = makeEl('btn-copy-investigation-report', { innerHTML: '<span>Copiar inv</span>' });
    env.elements.set('btn-copy-edge-cases', ecBtn);
    env.elements.set('btn-copy-anomalies-report', anomBtn);
    env.elements.set('btn-copy-investigation-report', invBtn);

    app._currentIncidentLine = 'L1';
    app._currentIncidentHours = 48;
    app.lastIncidentData = {
      snapshotRetentionHours: 6,
      edgeCases: [{
        kind: 'trip_relink', lineCode: 'L1', vehicleId: '2675', fromTs: 1700000000000, toTs: 1700000300000,
        fromStop: 'Stop A', toStop: 'Stop B', delayBefore: 20, delayAfter: 0, gpsPoints: 2, signal: 'kept'
      }],
      telemetryAnomalies: [{
        lineCode: 'L1', formattedDate: '2026-10-01 10:00', stopName: 'Stop A', delayMins: 40,
        anomalyType: 'trip_relink', vehicleId: '2675', isRealTime: true
      }],
      investigationIncidents: [{
        lineCode: 'L1', formattedDate: '2026-10-01 10:00', stopName: 'Stop B', delayMins: 30,
        vehicleId: '2675', isRealTime: true
      }]
    };

    await app.copyEdgeCases();
    assert.equal(ecBtn.textContent, 'dades.copied');
    assert.equal(Array.from(env.fakeTimers.timers.values()).pop().ms, 2500);
    env.fakeTimers.fireAll();
    assert.equal(ecBtn.textContent, 'Copiar taula');

    await app.copyAnomaliesReport();
    assert.equal(anomBtn.innerHTML, '<span>dades.copiedClip</span>');
    assert.equal(Array.from(env.fakeTimers.timers.values()).pop().ms, 3000);
    env.fakeTimers.fireAll();
    assert.equal(anomBtn.innerHTML, '<span>Copiar anom</span>');

    await app.copyInvestigationReport();
    assert.equal(invBtn.innerHTML, '<span>dades.copiedClip</span>');
    assert.equal(Array.from(env.fakeTimers.timers.values()).pop().ms, 3000);
    env.fakeTimers.fireAll();
    assert.equal(invBtn.innerHTML, '<span>Copiar inv</span>');
    assert.equal(writes.length, 3);
  }

  ok('screen clipboard and formatSignedDelay delegations work with zero regressions');
}

function testEuropeMadridFormattersAndThemeGuard() {
  const storageMap = new Map();
  const env = createSharedUtilsEnv({
    localStorage: {
      getItem: (k) => (storageMap.has(k) ? storageMap.get(k) : null),
      setItem: (k, v) => { storageMap.set(String(k), String(v)); },
      removeItem: (k) => { storageMap.delete(String(k)); }
    }
  });
  const { TransitUtils } = env;

  // 1. formatClock always renders Europe/Madrid regardless of host timezone
  // Winter CET (UTC+1): 2026-01-15T23:30:45Z -> 00:30 (24h h23, never 24:30)
  const winterUtc = '2026-01-15T23:30:45Z';
  assert.equal(TransitUtils.formatClock(winterUtc), '00:30');
  assert.equal(TransitUtils.formatClock(winterUtc, { seconds: true }), '00:30:45');
  // Summer CEST (UTC+2): 2026-07-15T07:05:09Z -> 09:05
  const summerUtc = '2026-07-15T07:05:09Z';
  assert.equal(TransitUtils.formatClock(summerUtc), '09:05');
  assert.equal(TransitUtils.formatClock(summerUtc, { seconds: true }), '09:05:09');
  assert.equal(TransitUtils.formatClock(null), '--:--');
  assert.equal(TransitUtils.formatClock('invalid', { fallback: '' }), '');

  // 2. formatDateTime renders Europe/Madrid in full, compact, and short styles
  const compact = TransitUtils.formatDateTime(Date.parse('2026-10-02T16:23:00Z'), { locale: 'ca-ES', style: 'compact' });
  assert.match(compact, /^02\/10 18:23$/);
  const full = TransitUtils.formatDateTime(Date.parse('2026-07-15T07:05:09Z'), { locale: 'ca-ES' });
  assert.ok(full.includes('09:05:09'), `expected 09:05:09 Madrid time in "${full}"`);
  const shortDt = TransitUtils.formatDateTime(Date.parse('2026-07-15T07:05:09Z'), { locale: 'en-GB', style: 'short' });
  assert.ok(shortDt.includes('09:05'), `expected 09:05 Madrid time in "${shortDt}"`);
  assert.equal(TransitUtils.formatDateTime(null), '—');
  assert.equal(TransitUtils.formatDateTime('bad', { fallback: '--' }), '--');

  // 3. formatShortDate renders Europe/Madrid short and ISO dates
  assert.equal(TransitUtils.formatShortDate(Date.parse('2026-01-15T23:30:00Z'), { style: 'iso' }), '2026-01-16');
  assert.equal(TransitUtils.formatShortDate(Date.parse('2026-07-15T07:05:00Z'), { style: 'iso' }), '2026-07-15');
  const shortDay = TransitUtils.formatShortDate('2026-05-15', { locale: 'en-GB' });
  assert.ok(shortDay.includes('15') && /May/i.test(shortDay), `unexpected short date "${shortDay}"`);
  assert.equal(TransitUtils.formatShortDate('', { fallback: '' }), '');

  // 4. formatHourLabel and formatHourWindow
  assert.equal(TransitUtils.formatHourLabel(7), '07');
  assert.equal(TransitUtils.formatHourLabel(7, { suffix: 'h' }), '07h');
  assert.equal(TransitUtils.formatHourLabel(23), '23');
  assert.equal(TransitUtils.formatHourLabel(null), '--');
  assert.equal(TransitUtils.formatHourWindow(8), '08:00 - 09:00');
  assert.equal(TransitUtils.formatHourWindow(23), '23:00 - 00:00');
  assert.equal(TransitUtils.formatHourWindow(8, { inclusiveEnd: true }), '08:00 - 08:59');
  assert.equal(TransitUtils.formatHourWindow('bad'), '--');

  // 5. hasStoredTheme checks primary and legacy keys safely
  assert.equal(TransitUtils.hasStoredTheme(), false);
  storageMap.set('arribo_theme', 'sepia');
  assert.equal(TransitUtils.hasStoredTheme(), false);
  storageMap.set('bad_amb_theme', 'light');
  assert.equal(TransitUtils.hasStoredTheme(), true);
  storageMap.clear();
  storageMap.set('transit-theme', 'dark');
  assert.equal(TransitUtils.hasStoredTheme(), true);
  storageMap.clear();
  storageMap.set('arribo_theme', 'dark');
  assert.equal(TransitUtils.hasStoredTheme(), true);

  // Disabled localStorage in hasStoredTheme never throws
  const disabledEnv = createSharedUtilsEnv({
    localStorage: {
      getItem() { throw new Error('SecurityError'); }
    }
  });
  assert.equal(disabledEnv.TransitUtils.hasStoredTheme(), false);

  // 6. All 9 previously timezone-omitted screen calls now use TransitUtils.formatClock / formatDateTime
  const migratedScreens = [
    'public/js/screens/main/departures.js',
    'public/js/screens/observatori/obs-incidents-export.js',
    'public/js/screens/observatori/obs-report-render.js',
    'public/js/screens/observatori/operators.js',
    'public/js/screens/observatori/obs-health.js'
  ];
  for (const rel of migratedScreens) {
    const src = fl.read(rel);
    assert.doesNotMatch(src, /\.toLocaleTimeString\s*\(/, `${rel} must not call toLocaleTimeString directly`);
    assert.doesNotMatch(src, /new Date\([^)]*\)\.toLocaleString\s*\(/, `${rel} must not call Date.toLocaleString directly`);
  }

  // 7. Zero direct localStorage references remain in public/js/screens/ or public/js/features/
  for (const rel of fl.listJsFiles()) {
    if (!rel.startsWith('public/js/screens/') && !rel.startsWith('public/js/features/')) continue;
    const src = fl.read(rel);
    assert.doesNotMatch(src, /\blocalStorage\b/, `${rel} must not access localStorage directly`);
  }

  ok('Europe/Madrid formatters, hasStoredTheme, and screen localStorage/timezone migrations verified');
}

(async () => {
  console.log('🧪 Testing shared clipboard and formatter utilities...');
  await testCopyTextWithFeedbackClipboardApi();
  await testCopyTextWithFeedbackExecCommandFallback();
  await testCopyTextWithFeedbackPromptFallback();
  await testCopyTextWithFeedbackWeakMapDeduplication();
  testFormatSignedDelayAndFormatPct();
  await testScreenDelegations();
  testEuropeMadridFormattersAndThemeGuard();
  console.log('🎉 ALL SHARED CLIPBOARD & FORMATTER TESTS PASSED!');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
