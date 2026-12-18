'use strict';

/**
 * test/gtfs_cutover_ui_test.js
 *
 * Verifies that renderLineSchedule() in public/js/screens/main/departures.js renders localized
 * cutover staleness notices in Catalan, Spanish, and English inside .sched-note,
 * links safely to the official operator reference URL, and preserves the existing
 * calendarExpired fallback when no cutoverWarning is present.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

function extractMethod(src, name) {
  const start = src.indexOf(`  ${name}(`);
  assert.ok(start >= 0, `Could not find method ${name} in public/js/screens/main/`);
  let i = src.indexOf('{', start);
  let depth = 0;
  for (; i < src.length; i++) {
    if (src[i] === '{') depth++;
    else if (src[i] === '}') {
      depth--;
      if (depth === 0) return src.slice(start, i + 1);
    }
  }
  throw new Error(`Unclosed method ${name}`);
}

const appSrc = fl.readConcat(fl.MAIN_APP_CORE_FILES);
const renderMethod = extractMethod(appSrc, 'renderLineSchedule');
const cutoversJson = JSON.parse(fl.read('src/data/gtfs_cutovers.json'));
const emtCutover = cutoversJson.cutovers.find(c => c.agencyId === 'emt_tarragona');
assert.ok(emtCutover, 'src/data/gtfs_cutovers.json must contain emt_tarragona cutover');

function loadLocaleDict(lang) {
  const captured = {};
  const sandbox = {
    window: {
      ArriboI18n: {
        _register(code, dict) {
          if (code === lang) Object.assign(captured, dict);
        }
      }
    }
  };
  for (const localeFile of fl.I18N_LOCALE_FILES(lang, ['common', 'main', 'main-line'])) {
    vm.runInNewContext(fl.read(localeFile), sandbox, { filename: localeFile });
  }
  assert.ok(Object.keys(captured).length > 0, `Failed to load i18n namespaces for ${lang}`);
  return captured;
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
    window: {
      ArriboI18n: { getLang: () => lang, t: translate },
      TransitUtils: {
        t: (k, v, fb) => (translate ? translate(k, v) : (fb ?? k)),
        safeUrl(u) { return String(u || '').replace(/"/g, '&quot;'); }
      }
    },
    document: {
      getElementById(id) { return id === 'line-schedule-content' ? box : null; }
    },
    t: translate,
    Date,
    Math,
    Map,
    Array,
    Number,
    String
  };
  const wrapper = `({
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
    safeUrl(u) { return window.TransitUtils.safeUrl(u); },
    getActiveScheduleContainer() { return box; },
    localizeDirName(s) { return s; },
    isMapWidthExpanded() { return false; },
    ${renderMethod}
  })`;
  ctx.scheduleData = scheduleData;
  const obj = vm.runInNewContext(wrapper, ctx);
  obj.renderLineSchedule();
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
