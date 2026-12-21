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

function testClassifyDepartureProvenance() {
  const env = createSharedUtilsEnv();
  const { classifyDepartureProvenance } = env.TransitUtils;

  // 1. Strict priority: isCancelled overrides delayDiscarded, regulating, estimated, and live delay
  const cancelled = classifyDepartureProvenance({
    isCancelled: true,
    delayDiscarded: true,
    isRegulating: true,
    isEstimated: true,
    isRealTime: true,
    delayMins: 5
  }, { mode: 'compact' });
  assert.equal(cancelled.kind, 'cancelled');
  assert.equal(cancelled.tone, 'cancelled');
  assert.equal(cancelled.label, 'dep.cancelled');
  assert.equal(cancelled.pillClass, 'cancelled');

  // 2. delayDiscarded overrides regulating, estimated, and live
  const discarded = classifyDepartureProvenance({
    delayDiscarded: true,
    isRegulating: true,
    isEstimated: true,
    isRealTime: false,
    delayMins: 0
  }, { mode: 'compact' });
  assert.equal(discarded.kind, 'delay_discarded');
  assert.equal(discarded.label, 'trainPopup.delayDiscarded');
  assert.equal(discarded.fullLabel, 'trainPopup.delayDiscarded');

  // 3. Regulating via delayStatus, isRegulating, isTerminalLayover, arrivalTime, or badge text
  for (const regDep of [
    { delayStatus: 'regulating', isRealTime: true },
    { isRegulating: true, isRealTime: true },
    { isTerminalLayover: true, isRealTime: true },
    { arrivalTime: '12:00', isRealTime: true },
    { delayBadgeText: '⏱️ En regulació', isRealTime: true }
  ]) {
    const resCompact = classifyDepartureProvenance(regDep, { mode: 'compact' });
    assert.equal(resCompact.kind, 'regulating');
    assert.equal(resCompact.label, 'fav.regulation');
    const resFull = classifyDepartureProvenance(regDep, { mode: 'full' });
    assert.equal(resFull.kind, 'regulating');
    assert.equal(resFull.pillClass, 'regulating');
  }

  // 4. Estimated (en-route and upstream_propagated)
  const estEnRoute = classifyDepartureProvenance({ isEstimated: true, isRealTime: false }, { mode: 'compact' });
  assert.equal(estEnRoute.kind, 'estimated');
  assert.equal(estEnRoute.label, 'dep.enRoute');
  assert.equal(estEnRoute.fullLabel, '⚡ dep.enRoute');

  const estUpstream = classifyDepartureProvenance({
    isEstimated: true,
    isRealTime: false,
    delaySource: 'upstream_propagated',
    delayMins: 3
  }, { mode: 'compact' });
  assert.equal(estUpstream.kind, 'estimated');
  assert.equal(estUpstream.label, 'dep.estUpstreamTag');
  assert.equal(estUpstream.fullLabel, 'dep.late:n=3');

  // 5. Live delay bands: delayed, early, verified on-time (numeric 0), minor positive delay
  const delayedCompact = classifyDepartureProvenance({ isRealTime: true, delayMinutes: 5 }, { mode: 'compact' });
  assert.equal(delayedCompact.kind, 'delayed');
  assert.equal(delayedCompact.label, '+5m');
  assert.equal(delayedCompact.fullLabel, 'dep.late:n=5');

  const minorCompact = classifyDepartureProvenance({ isRealTime: true, delayMinutes: 2 }, { mode: 'compact' });
  assert.equal(minorCompact.kind, 'on_time');
  assert.equal(minorCompact.label, '+2m');

  const earlyCompact = classifyDepartureProvenance({ isRealTime: true, delayMinutes: -2 }, { mode: 'compact' });
  assert.equal(earlyCompact.kind, 'early');
  assert.equal(earlyCompact.label, 'dep.early:n=2');
  assert.equal(earlyCompact.pillClass, 'early');

  const earlyByStatus = classifyDepartureProvenance({ isRealTime: true, delayStatus: 'early', delayMinutes: null }, { mode: 'compact' });
  assert.equal(earlyByStatus.kind, 'early');
  assert.equal(earlyByStatus.label, 'dep.early:n=0');

  const verifiedOnTime = classifyDepartureProvenance({ isRealTime: true, delayMinutes: 0 }, { mode: 'compact' });
  assert.equal(verifiedOnTime.kind, 'on_time');
  assert.equal(verifiedOnTime.label, 'dep.onTime');
  assert.equal(verifiedOnTime.fullLabel, 'dep.onTime');

  // 6. Null-delay live (TMB, Sagalés, Girona, Reus, Lleida, Moventis NAP) never claims on-time
  const nullDelayLive = classifyDepartureProvenance({
    isRealTime: true,
    delayMinutes: null,
    delayMins: null,
    delayStatus: 'live',
    delayBadgeText: 'Temps real'
  }, { mode: 'compact' });
  assert.equal(nullDelayLive.kind, 'live_no_delay');
  assert.equal(nullDelayLive.tone, 'live');
  assert.equal(nullDelayLive.label, 'dep.realtime');
  assert.equal(nullDelayLive.fullLabel, 'trainPopup.noDelay');
  assert.notEqual(nullDelayLive.label, 'dep.onTime');

  // 7. Scheduled (including scheduled with backend delayMins: 0)
  const sched = classifyDepartureProvenance({ isRealTime: false, delayMins: 0, delayStatus: 'scheduled' }, { mode: 'compact' });
  assert.equal(sched.kind, 'scheduled');
  assert.equal(sched.label, 'fav.scheduled');
  assert.equal(sched.fullLabel, 'dep.scheduled');

  const firstSvc = classifyDepartureProvenance({ isRealTime: false }, { mode: 'full', isFirstService: true });
  assert.equal(firstSvc.kind, 'scheduled');
  assert.equal(firstSvc.label, 'stop.firstService');

  ok('TransitUtils.classifyDepartureProvenance enforces strict priority order across full and compact modes');
}

function testReageCachedDepartures() {
  const env = createSharedUtilsEnv();
  const { reageDepartureMinutes, reageCachedDepartures } = env.TransitUtils;

  const t0 = Date.UTC(2026, 5, 1, 12, 0, 0);
  const tPlus3m = t0 + 3 * 60000;
  const tPlus5m = t0 + 5 * 60000;

  // expectedIso takes precedence over raw minutesAway
  const isoDep = {
    expectedIso: new Date(t0 + 6 * 60000).toISOString(),
    minutesAway: 6
  };
  assert.deepEqual(
    { ...reageDepartureMinutes(isoDep, { nowMs: tPlus3m, fetchedAt: t0 }) },
    { minutesAway: 3, departed: false, source: 'expectedIso' }
  );

  // Sentinel and invalid ISO fall back to fetchedAt elapsed minutes
  const sentinelDep = { expectedIso: '0001-01-01T00:00:00Z', minutesAway: 8 };
  assert.deepEqual(
    { ...reageDepartureMinutes(sentinelDep, { nowMs: tPlus3m, fetchedAt: t0 }) },
    { minutesAway: 5, departed: false, source: 'fetchedAt' }
  );
  const invalidIsoDep = { expectedIso: 'not-a-date', minutesAway: 2 };
  assert.deepEqual(
    { ...reageDepartureMinutes(invalidIsoDep, { nowMs: tPlus3m, fetchedAt: t0 }) },
    { minutesAway: -1, departed: true, source: 'fetchedAt' }
  );

  // Missing both expectedIso and minutesAway preserves null without dropping
  assert.deepEqual(
    { ...reageDepartureMinutes({ departureTime: '14:30' }, { nowMs: tPlus3m, fetchedAt: t0 }) },
    { minutesAway: null, departed: false, source: 'none' }
  );

  // reageCachedDepartures drops departed non-cancelled entries, keeps cancelled, and does not mutate input
  const cachedList = [
    { id: 'gone', expectedIso: new Date(t0 + 2 * 60000).toISOString(), minutesAway: 2 },
    { id: 'cancelled-past', expectedIso: new Date(t0 + 1 * 60000).toISOString(), minutesAway: 1, isCancelled: true },
    { id: 'future-iso', expectedIso: new Date(t0 + 6 * 60000).toISOString(), minutesAway: 6 },
    { id: 'fallback', minutesAway: 9 }
  ];

  const aged1 = reageCachedDepartures(cachedList, { nowMs: tPlus3m, fetchedAt: t0 });
  assert.deepEqual(Array.from(aged1, d => [d.id, d.minutesAway]), [
    ['cancelled-past', -2],
    ['future-iso', 3],
    ['fallback', 6]
  ]);
  // Re-running later at t+5m does not double-subtract because cachedList was never mutated
  const aged2 = reageCachedDepartures(cachedList, { nowMs: tPlus5m, fetchedAt: t0 });
  assert.deepEqual(Array.from(aged2, d => [d.id, d.minutesAway]), [
    ['cancelled-past', -4],
    ['future-iso', 1],
    ['fallback', 4]
  ]);
  assert.equal(cachedList[3].minutesAway, 9, 'original cached departure object must remain unmutated');

  ok('TransitUtils.reageDepartureMinutes and reageCachedDepartures recompute from expectedIso/fetchedAt without mutating cache');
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

(async () => {
  console.log('🧪 Testing shared clipboard and formatter utilities...');
  await testCopyTextWithFeedbackClipboardApi();
  await testCopyTextWithFeedbackExecCommandFallback();
  await testCopyTextWithFeedbackPromptFallback();
  await testCopyTextWithFeedbackWeakMapDeduplication();
  testFormatSignedDelayAndFormatPct();
  testClassifyDepartureProvenance();
  testReageCachedDepartures();
  await testScreenDelegations();
  console.log('🎉 ALL SHARED CLIPBOARD & FORMATTER TESTS PASSED!');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
