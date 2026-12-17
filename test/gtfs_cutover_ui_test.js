'use strict';

/**
 * test/gtfs_cutover_ui_test.js
 *
 * Verifies that renderLineSchedule() in public/js/app.js renders localized
 * cutover staleness notices in Catalan, Spanish, and English inside .sched-note,
 * links safely to the official operator reference URL, and preserves the existing
 * calendarExpired fallback when no cutoverWarning is present.
 */

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const cutoversJson = JSON.parse(fl.read('src/data/gtfs_cutovers.json'));
const emtCutover = cutoversJson.cutovers.find(c => c.agencyId === 'emt_tarragona');
assert.ok(emtCutover, 'src/data/gtfs_cutovers.json must contain emt_tarragona cutover');

function loadLocaleDict(lang) {
  const localeFile = fl.I18N_LOCALE_FILE(lang);
  const ctx = fl.runFilesInContext([localeFile], {});
  assert.ok(ctx.dict, `Failed to load i18n-${lang}.js`);
  return ctx.dict;
}

const DICTS = {
  ca: loadLocaleDict('ca'),
  es: loadLocaleDict('es'),
  en: loadLocaleDict('en')
};

function renderWithLang(lang, scheduleData) {
  const dict = DICTS[lang];
  const box = {
    innerHTML: '',
    querySelectorAll() { return []; },
    querySelector() { return null; }
  };
  const translate = (key, vars) => {
    let s = dict[key] || DICTS.ca[key] || key;
    if (vars) {
      for (const [k, v] of Object.entries(vars)) {
        s = s.replaceAll(`{${k}}`, String(v));
      }
    }
    return s;
  };
  const ctx = {
    box,
    ArriboI18n: { getLang: () => lang, t: translate },
    TransitUtils: {
      safeUrl(u) { return String(u || '').replace(/"/g, '&quot;'); }
    },
    document: {
      getElementById(id) { return id === 'line-schedule-content' ? box : null; }
    },
    Date,
    Math,
    Map,
    Array,
    Number,
    String
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  fl.runFilesInContext(['public/js/screens/main/line-schedule.js'], ctx);
  const obj = {
    _scheduleData: scheduleData,
    _scheduleDir: '0',
    _scheduleDayType: 'weekday',
    esc(s) {
      return String(s ?? '')
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;');
    },
    safeUrl(u) { return ctx.TransitUtils.safeUrl(u); },
    getActiveScheduleContainer() { return box; },
    localizeDirName(s) { return s; },
    isMapWidthExpanded() { return false; }
  };
  ctx.lineScheduleMethods.renderLineSchedule.call(obj);
  return box.innerHTML;
}

const baseSchedule = {
  lineId: 'emt_tarragona:21',
  code: '21',
  name: 'Line 21',
  agency: 'EMT Tarragona',
  source: 'gtfs_timetable',
  todayDayType: 'weekday',
  calendarExpired: true,
  directions: [
    {
      direction: '0',
      name: 'Centre',
      selectedStop: { id: 'ST1', name: 'Stop 1' },
      stops: [{ id: 'ST1', name: 'Stop 1' }],
      days: {
        weekday: { first: '07:00', last: '22:00', count: 1, avgHeadwayMin: 30, times: ['07:00'] },
        saturday: { first: null, last: null, count: 0, avgHeadwayMin: null, times: [] },
        sunday: { first: null, last: null, count: 0, avgHeadwayMin: null, times: [] }
      }
    }
  ]
};

// 1. Localized cutover notice in ca, es, en with official reference link.
for (const lang of ['ca', 'es', 'en']) {
  const html = renderWithLang(lang, {
    ...baseSchedule,
    cutoverWarning: {
      id: emtCutover.id,
      agencyId: emtCutover.agencyId,
      effectiveDate: emtCutover.effectiveDate,
      feedLabel: emtCutover.feedLabel,
      referenceUrl: emtCutover.referenceUrl,
      noticeKey: emtCutover.noticeKey,
      notices: emtCutover.notices
    }
  });
  assert.ok(html.includes('class="sched-note sched-note-cutover"'), `${lang}: renders .sched-note container`);
  assert.ok(html.includes(emtCutover.notices[lang]), `${lang}: includes localized cutover notice`);
  assert.ok(html.includes(`href="${emtCutover.referenceUrl}"`), `${lang}: includes official referenceUrl`);
  assert.ok(html.includes(DICTS[lang]['schedule.cutoverOfficialLink']), `${lang}: includes localized official link label`);
  assert.ok(!html.includes(DICTS[lang]['schedule.expiredNote']), `${lang}: replaces generic expiredNote when cutoverWarning present`);
  console.log(`  ✓ renderLineSchedule cutoverWarning (${lang})`);
}

// 2. Fallback to i18n template when notices object is absent, and reject non-http(s) URLs.
for (const lang of ['ca', 'es', 'en']) {
  const html = renderWithLang(lang, {
    ...baseSchedule,
    cutoverWarning: {
      effectiveDate: '2026-12-22',
      feedLabel: 'NAP 1694',
      referenceUrl: 'javascript:alert(1)'
    }
  });
  assert.ok(html.includes('EMT Tarragona') && html.includes('2026-12-22') && html.includes('NAP 1694'), `${lang}: interpolates schedule.cutoverNote`);
  assert.ok(!html.includes('javascript:'), `${lang}: rejects unsafe javascript: referenceUrl`);
}
console.log('  ✓ renderLineSchedule cutoverWarning i18n fallback & URL safety');

// 3. Regular calendarExpired without cutoverWarning keeps existing schedule.expiredNote.
const expiredOnlyHtml = renderWithLang('ca', { ...baseSchedule });
assert.ok(expiredOnlyHtml.includes(DICTS.ca['schedule.expiredNote']), 'keeps schedule.expiredNote when no cutoverWarning');
assert.ok(!expiredOnlyHtml.includes('sched-note-cutover'), 'does not mark regular expired notice as cutover');
console.log('  ✓ renderLineSchedule preserves regular calendarExpired notice');
