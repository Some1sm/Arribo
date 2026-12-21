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
    removeAttribute(k) { attrs.delete(k); },
    classList: { toggle() {}, add() {}, remove() {}, contains() { return false; } },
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

function testLocaleClockAndIntFormatters() {
  const env = createSharedUtilsEnv();
  const { resolveLocale, formatCataloniaClock, formatInt } = env.TransitUtils;

  // resolveLocale maps ca/es/en -> ca-ES/es-ES/en-GB and respects ArriboI18n.lang
  assert.equal(resolveLocale('ca'), 'ca-ES');
  assert.equal(resolveLocale('es'), 'es-ES');
  assert.equal(resolveLocale('en'), 'en-GB');
  assert.equal(resolveLocale('fr'), 'ca-ES');
  env.i18n.lang = 'en';
  assert.equal(resolveLocale(), 'en-GB');
  env.i18n.lang = 'es';
  assert.equal(resolveLocale(), 'es-ES');
  env.i18n.lang = 'ca';
  assert.equal(resolveLocale(), 'ca-ES');

  // formatCataloniaClock: always Europe/Madrid 24h HH:MM regardless of host TZ
  // Summer CEST (UTC+2): 2026-06-15T12:05:00Z -> 14:05; 2026-06-15T22:00:00Z -> 00:00
  // Winter CET (UTC+1): 2026-01-15T12:05:00Z -> 13:05
  const summerIso = '2026-06-15T12:05:00Z';
  const summerMs = Date.parse(summerIso);
  const midnightIso = '2026-06-15T22:00:00Z';
  const winterIso = '2026-01-15T12:05:00Z';
  for (const lang of ['ca', 'es', 'en']) {
    env.i18n.lang = lang;
    assert.equal(formatCataloniaClock(summerIso), '14:05', `${lang} ISO summer CEST`);
    assert.equal(formatCataloniaClock(summerMs), '14:05', `${lang} epoch ms summer CEST`);
    assert.equal(formatCataloniaClock(String(summerMs)), '14:05', `${lang} numeric string epoch ms`);
    assert.equal(formatCataloniaClock(new Date(summerMs)), '14:05', `${lang} Date object`);
    assert.equal(formatCataloniaClock(midnightIso), '00:00', `${lang} midnight h23`);
    assert.equal(formatCataloniaClock(winterIso), '13:05', `${lang} winter CET`);
  }

  // Sentinel and invalid dates
  assert.equal(formatCataloniaClock(null), '--:--');
  assert.equal(formatCataloniaClock(undefined), '--:--');
  assert.equal(formatCataloniaClock(''), '--:--');
  assert.equal(formatCataloniaClock(false), '--:--');
  assert.equal(formatCataloniaClock(0), '--:--');
  assert.equal(formatCataloniaClock(-1000), '--:--');
  assert.equal(formatCataloniaClock(NaN), '--:--');
  assert.equal(formatCataloniaClock('0001-01-01T00:00:00Z'), '--:--');
  assert.equal(formatCataloniaClock('1970-01-01T00:00:00Z'), '--:--');
  assert.equal(formatCataloniaClock('1970-06-15T12:00:00Z'), '--:--');
  assert.equal(formatCataloniaClock('not-a-date'), '--:--');
  assert.equal(formatCataloniaClock('0001-01-01T00:00:00Z', { empty: '' }), '');
  assert.equal(formatCataloniaClock(null, { empty: null }), null);

  // formatInt: locale thousands separators, rounding, -0, and missing fallbacks
  assert.equal(formatInt(12345, { lang: 'ca' }), (12345).toLocaleString('ca-ES'));
  assert.equal(formatInt(12345, { lang: 'es' }), (12345).toLocaleString('es-ES'));
  assert.equal(formatInt(12345, { lang: 'en' }), (12345).toLocaleString('en-GB'));
  assert.equal(formatInt(1234, { lang: 'en' }), '1,234');
  assert.equal(formatInt(0, { lang: 'ca' }), '0');
  assert.equal(formatInt(-0, { lang: 'ca' }), '0');
  assert.equal(formatInt(1234.6, { lang: 'en' }), '1,235');
  assert.equal(formatInt(null), '—');
  assert.equal(formatInt(undefined), '—');
  assert.equal(formatInt(''), '—');
  assert.equal(formatInt(false), '—');
  assert.equal(formatInt(NaN), '—');
  assert.equal(formatInt(Infinity), '—');
  assert.equal(formatInt(null, { empty: '--' }), '--');
  assert.equal(formatInt(undefined, { empty: '0' }), '0');

  env.i18n.lang = 'en';
  assert.equal(formatInt(2500), '2,500');
  env.i18n.lang = 'ca';
  assert.equal(formatInt(2500), (2500).toLocaleString('ca-ES'));

  ok('TransitUtils.resolveLocale, formatCataloniaClock, and formatInt handle Europe/Madrid, sentinels, and ca/es/en locales');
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

    // obs-drilldown _clockOf delegates to TransitUtils.formatCataloniaClock (Europe/Madrid)
    assert.equal(app._clockOf(Date.parse('2026-06-15T12:05:00Z')), '14:05');
    assert.equal(app._clockOf(Date.parse('2026-06-15T22:00:00Z')), '00:00');
    assert.equal(app._clockOf(0), '');
    assert.equal(app._clockOf(null), '');

    // obs-monthly renderMonthlyReport uses localized percentages, signed delays with min, and formatted integers
    const monthlyEl = makeEl('journalism-monthly-container');
    env.elements.set('journalism-monthly-container', monthlyEl);
    app.initObservatoriTableScrolls = () => {};
    app.renderAccessibleTable = ({ rowsHtml }) => `<table><tbody>${rowsHtml}</tbody></table>`;
    const sampleMonthly = {
      month: '2026-09',
      summary: { totalVisits: 12345, onTimePct: 84.5, earlyPct: 3.2, latePct: 12.3, severeLatePct: null },
      dataCoverage: { coveragePct: 98.1, activeFeedHours: 400, scheduledServiceHours: 408 },
      linesPunctuality: [{ lineCode: 'L1', visitCount: 2500, onTimePct: 86.4, earlyPct: 2.1, latePct: 11.5, severeLatePct: 1.8, avgDelayMins: 1.4, maxDelayMins: 12.5 }],
      hourlyPunctuality: [{ hourLabel: '08:00', visitCount: 1500, onTimePct: 79.2, earlyPct: 1.5, latePct: 19.3, severeLatePct: 3.4, avgDelayMins: -0.3 }],
      worstStops: [{ stopName: 'Pl. Tereses', linesServed: 'L1', visitCount: 1250, onTimePct: 72.6, latePct: 27.4, severeLatePct: 5.1, avgDelayMins: 2.7 }]
    };
    env.i18n.lang = 'ca';
    app.renderMonthlyReport(sampleMonthly);
    assert.ok(monthlyEl.innerHTML.includes((12345).toLocaleString('ca-ES')), 'ca monthly totalVisits formatted');
    assert.ok(monthlyEl.innerHTML.includes('84,5%'), 'ca monthly KPI pct uses comma decimal');
    assert.ok(monthlyEl.innerHTML.includes('+1,4 min'), 'ca monthly avgDelay uses comma decimal and min');
    assert.ok(monthlyEl.innerHTML.includes('+12,5 min'), 'ca monthly maxDelay uses comma decimal and min');
    assert.ok(monthlyEl.innerHTML.includes('-0,3 min'), 'ca monthly negative delay uses comma decimal and min');
    assert.ok(!monthlyEl.innerHTML.includes('12.5 m<'), 'monthly delays never use bare m unit');
    assert.ok(monthlyEl.innerHTML.includes('<div class="kpi-val is-severe">--</div>'), 'missing KPI pct renders -- without %');

    env.i18n.lang = 'en';
    app.renderMonthlyReport(sampleMonthly);
    assert.ok(monthlyEl.innerHTML.includes('12,345'), 'en monthly totalVisits uses comma thousands');
    assert.ok(monthlyEl.innerHTML.includes('84.5%'), 'en monthly KPI pct uses dot decimal');
    assert.ok(monthlyEl.innerHTML.includes('+1.4 min'), 'en monthly avgDelay uses dot decimal and min');
    assert.ok(monthlyEl.innerHTML.includes('+12.5 min'), 'en monthly maxDelay uses dot decimal and min');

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

async function testOperatorsPlannerAndZoneRadiusFormatting() {
  // 1. planner-core.js fmtClock delegates to TransitUtils.formatCataloniaClock
  {
    const env = createSharedUtilsEnv({
      location: { search: '', pathname: '/plan' },
      history: { replaceState() {}, pushState() {} },
      localStorage: { getItem() { return null; }, setItem() {} },
      URLSearchParams,
      Intl,
      setInterval() { return 0; },
      clearInterval() {}
    });
    fl.loadPlanner(env.sandbox);
    vm.runInContext('this.__PlannerPageApp = PlannerPageApp;', env.sandbox);
    const planner = Object.create(env.sandbox.__PlannerPageApp.prototype);
    for (const lang of ['ca', 'es', 'en']) {
      env.i18n.lang = lang;
      assert.equal(planner.fmtClock('2026-06-15T12:05:00Z'), '14:05', `planner fmtClock ${lang} CEST`);
      assert.equal(planner.fmtClock('2026-01-15T12:05:00Z'), '13:05', `planner fmtClock ${lang} CET`);
      assert.equal(planner.fmtClock('2026-06-15T22:00:00Z'), '00:00', `planner fmtClock ${lang} midnight`);
      assert.equal(planner.fmtClock('0001-01-01T00:00:00Z'), '--:--', `planner fmtClock ${lang} sentinel`);
    }
  }

  // 2. stopFeatures.js zone radius readout updates across ca/es/en
  {
    const env = createSharedUtilsEnv();
    fl.runFilesInContext([fl.STOP_FEATURES_FILE], env.sandbox);
    const valEl = makeEl('zone-radius-value');
    const pillEl = makeEl('zone-preview-pill');
    env.elements.set('zone-radius-value', valEl);
    env.elements.set('zone-preview-pill', pillEl);
    const host = { _zonePickerState: { radius: 1500 }, _zonePreviewState: { status: 'empty', radius: 1500 } };

    env.i18n.lang = 'ca';
    env.sandbox.TransitStopFeatures.renderZonePreviewPill.call(host);
    assert.equal(valEl.textContent, '1,5 km');

    env.i18n.lang = 'en';
    env.sandbox.TransitStopFeatures.renderZonePreviewPill.call(host);
    assert.equal(valEl.textContent, '1.5 km');

    env.i18n.lang = 'es';
    env.sandbox.TransitStopFeatures.renderZonePreviewPill.call(host);
    assert.equal(valEl.textContent, '1,5 km');
  }

  // 3. observatori/operators.js formats visits, trips, and cancelled counts with active locale thousands separators
  {
    const docListeners = new Map();
    const env = createSharedUtilsEnv({
      setTimeout,
      clearTimeout,
      setInterval: () => 0,
      clearInterval: () => {},
      location: { search: '', pathname: '/dades' },
      history: { replaceState() {}, pushState() {} },
      URLSearchParams,
      AbortController,
      Intl,
      CustomEvent: class CustomEvent { constructor(type, init) { this.type = type; this.detail = init?.detail; } },
      dispatchEvent() {},
      fetch: async (url) => {
        if (String(url).includes('/api/analytics/operators/line')) {
          return {
            ok: true,
            json: async () => ({
              success: true,
              agencyId: 'rodalies',
              line: 'R1',
              visits: 12345,
              byHour: [],
              stations: [{ station: 'Mataró', avgDelay: 3.2, onTimePct: 82.5, maxDelay: 14, visits: 4321 }]
            })
          };
        }
        if (String(url).includes('/api/analytics/operators')) {
          return {
            ok: true,
            json: async () => ({
              success: true,
              generatedAt: Date.parse('2026-06-15T12:05:00Z'),
              operators: [{
                id: 'rodalies',
                name: 'Rodalies',
                mode: 'rail',
                tier: 'measured',
                hasHistory: false,
                onTimeMaxMins: 5,
                onTimePct: 81.4,
                avgDelay: 2.3,
                maxDelay: 18,
                visits: 23456,
                trips: 1234,
                cancelled: 1050,
                lines: [{ line: 'R1', avgDelay: 2.3, onTimePct: 81.4, maxDelay: 18, visits: 15432, cancelled: 1020 }],
                worstStations: [{ station: 'Mataró', avgDelay: 4.1, visits: 3456 }]
              }]
            })
          };
        }
        return { ok: true, json: async () => ({ success: true, lines: [], operators: [] }) };
      }
    });
    env.documentObj.body.dataset = {};
    env.documentObj.querySelectorAll = () => [];
    env.documentObj.addEventListener = (ev, fn) => {
      if (!docListeners.has(ev)) docListeners.set(ev, []);
      docListeners.get(ev).push(fn);
    };
    env.documentObj.dispatchEvent = (ev) => {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    };
    const section = makeEl('operators-section');
    const body = makeEl('operators-body');
    const updated = makeEl('operators-updated');
    const lineDetail = makeEl('op-line-detail-rodalies');
    env.elements.set('operators-section', section);
    env.elements.set('operators-body', body);
    env.elements.set('operators-updated', updated);
    env.elements.set('op-line-detail-rodalies', lineDetail);

    fl.runFilesInContext(['public/js/shared/requests.js', fl.OPERATORS_FILE], env.sandbox);
    await new Promise(r => setTimeout(r, 20));

    // Default Catalan formatting
    assert.ok(body.innerHTML.includes((23456).toLocaleString('ca-ES')), 'ca operator card visits formatted');
    assert.ok(body.innerHTML.includes((1234).toLocaleString('ca-ES')), 'ca operator card trips formatted');
    assert.ok(body.innerHTML.includes((1050).toLocaleString('ca-ES')), 'ca operator card cancelled formatted');
    assert.ok(body.innerHTML.includes((15432).toLocaleString('ca-ES')), 'ca linesTable visits formatted');
    assert.ok(body.innerHTML.includes((1020).toLocaleString('ca-ES')), 'ca linesTable cancelled formatted');
    assert.ok(body.innerHTML.includes(`n=${(3456).toLocaleString('ca-ES')}`), 'ca stationsList visits formatted');

    // Switch to English and re-render
    env.i18n.lang = 'en';
    env.documentObj.dispatchEvent({ type: 'arribo:lang' });
    assert.ok(body.innerHTML.includes('23,456'), 'en operator card visits formatted');
    assert.ok(body.innerHTML.includes('1,234'), 'en operator card trips formatted');
    assert.ok(body.innerHTML.includes('1,050'), 'en operator card cancelled formatted');
    assert.ok(body.innerHTML.includes('15,432'), 'en linesTable visits formatted');
    assert.ok(body.innerHTML.includes('1,020'), 'en linesTable cancelled formatted');
    assert.ok(body.innerHTML.includes('n=3,456'), 'en stationsList visits formatted');

    // Open line detail to verify lineDetailHtml formatting
    const lineBtn = makeEl('line-btn', { dataset: { opAgency: 'rodalies', opLine: 'R1' } });
    body.dispatch('click', { target: { closest: (sel) => (sel === '[data-op-line]' ? lineBtn : null) } });
    await new Promise(r => setTimeout(r, 20));
    assert.ok(lineDetail.innerHTML.includes('n=12,345'), 'en lineDetailHtml header visits formatted');
    assert.ok(lineDetail.innerHTML.includes('<td>4,321</td>'), 'en lineDetailHtml station visits formatted');
  }

  ok('planner-core fmtClock, stopFeatures zone radius, and observatori/operators.js integer formatting work across ca/es/en');
}

(async () => {
  console.log('🧪 Testing shared clipboard and formatter utilities...');
  await testCopyTextWithFeedbackClipboardApi();
  await testCopyTextWithFeedbackExecCommandFallback();
  await testCopyTextWithFeedbackPromptFallback();
  await testCopyTextWithFeedbackWeakMapDeduplication();
  testFormatSignedDelayAndFormatPct();
  testLocaleClockAndIntFormatters();
  await testScreenDelegations();
  await testOperatorsPlannerAndZoneRadiusFormatting();
  console.log('🎉 ALL SHARED CLIPBOARD & FORMATTER TESTS PASSED!');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
