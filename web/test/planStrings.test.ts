/** Wording the planner has to keep, in all three languages. */
import { describe, expect, it } from 'vitest';
import commonCa from '../src/shared/i18n/dict/common/ca';
import commonEn from '../src/shared/i18n/dict/common/en';
import commonEs from '../src/shared/i18n/dict/common/es';
import planCa from '../src/shared/i18n/dict/plan/ca';
import planEn from '../src/shared/i18n/dict/plan/en';
import planEs from '../src/shared/i18n/dict/plan/es';

const strings: Record<'ca' | 'es' | 'en', Record<string, string>> = {
  ca: { ...commonCa, ...planCa },
  es: { ...commonEs, ...planEs },
  en: { ...commonEn, ...planEn },
};
const langs = ['ca', 'es', 'en'] as const;

describe('planner strings', () => {
  it('never calls a timetable time estimated', () => {
    for (const key of ['util.fresh.timetable', 'map.popup.speedTimetable', 'plan.statusScheduled', 'plan.theoretical',
      'plan.officialSched', 'plan.legTimetable', 'plan.guideSourceOfficial']) {
      for (const lang of langs) expect(strings[lang][key], `${lang}.${key}`).not.toMatch(/\b(estimat|estimada|estimado|estimated)\b/i);
    }
  });

  it('keeps approximate walks marked as approximate', () => {
    for (const key of ['map.itin.walkOriginApprox', 'map.itin.walkTransferApprox', 'map.itin.walkDestApprox',
      'map.itin.walkPinMetaApprox', 'plan.approxWalkPrefix', 'plan.walkMetaApprox', 'plan.transferWalkToApprox',
      'plan.guideWalkFirstDetailsApprox', 'plan.guideTransferDescApprox', 'plan.guideDestDescApprox']) {
      for (const lang of langs) expect(strings[lang][key], `${lang}.${key}`).toMatch(/aprox|approx/i);
    }
  });

  it('has the labels the map popups and directions share', () => {
    const keys = ['map.popup.noGpsToggleExpand', 'map.popup.noGpsToggleCollapse', 'timeline.dir1', 'timeline.dir2'];
    expect(keys.map((key) => strings.ca[key])).toEqual([
      "Mostrar explicació de l'horari teòric sense GPS", "Amagar explicació de l'horari teòric sense GPS", 'Sentit 1', 'Sentit 2']);
    expect(keys.map((key) => strings.es[key])).toEqual([
      'Mostrar explicación del horario teórico sin GPS', 'Ocultar explicación del horario teórico sin GPS', 'Sentido 1', 'Sentido 2']);
    expect(keys.map((key) => strings.en[key])).toEqual([
      'Show no-GPS timetable explanation', 'Hide no-GPS timetable explanation', 'Direction 1', 'Direction 2']);
  });

  it('uses the same placeholders in every language and keeps the copy style', () => {
    const placeholders = (text: string) => (text.match(/\{\w+\}/g) ?? []).sort();
    for (const [key, text] of Object.entries(strings.ca)) {
      for (const lang of langs) {
        const value = strings[lang][key]!;
        expect(placeholders(value), `${lang}.${key}`).toEqual(placeholders(text));
        expect(value, `${lang}.${key}`).not.toContain('Arribo!.');
      }
      expect(strings.en[key], `en.${key}`).not.toMatch(/\bfavorites?\b/i);
      expect(strings.ca[key], `ca.${key}`).not.toMatch(/Estimaci[oó]\s+per\s+estima/i);
      expect(strings.es[key], `es.${key}`).not.toMatch(/Estimaci[oó]n\s+por\s+estima/i);
    }
  });
});
