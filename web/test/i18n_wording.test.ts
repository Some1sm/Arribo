/** What the old i18n_plan suite held about wording and the three languages, over every namespace. */
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { commonNs } from '../src/shared/i18n/ns/common';
import { dadesNs } from '../src/shared/i18n/ns/dades';
import { mainNs } from '../src/shared/i18n/ns/main';
import { planNs } from '../src/shared/i18n/ns/plan';
import { staticNs } from '../src/shared/i18n/ns/static';
import { initI18n, setLang, t } from '../src/shared/i18n/runtime';
import { seasonProvenance } from '../src/shared/season';
import { freshness } from '../src/shared/vehicles';

const namespaces = [commonNs, mainNs, dadesNs, planNs, staticNs];
const langs = ['ca', 'es', 'en'] as const;
const strings: Record<string, Record<string, string>> = {};

beforeAll(async () => {
  await initI18n(namespaces);
  strings.ca = Object.assign({}, ...namespaces.map((ns) => ns.ca));
  for (const code of ['es', 'en'] as const) {
    strings[code] = Object.assign({}, ...(await Promise.all(namespaces.map((ns) => ns.load[code]()))).map((m) => m.default));
  }
});

describe('copy style, all namespaces', () => {
  it('has no doubled punctuation, pleonasms or US spelling', () => {
    const banned = { ca: /Arribo!\.|Estimaci[oó]\s+per\s+estima/i, es: /Arribo!\.|Estimaci[oó]n\s+por\s+estima/i, en: /Arribo!\.|\bfavorites?\b/i };
    for (const code of langs) {
      expect(Object.entries(strings[code]!).filter(([, value]) => banned[code].test(value))).toEqual([]);
    }
  });

  it('claims nothing the site cannot know', () => {
    const claims = [
      /100 ?%[^.]*(gps|flot|fleet)/i, // some buses send none
      /exact(e|es|a|as|o|os)?\b[^.]*(espera|wait)|(espera|wait)[^.]*exact/i,
      /(xarxa|red|network) SAE/i, // we only know what reaches us
      /(dades|datos) oficials?\b|(dades|datos) oficiales|official (real-time )?data/i,
      /(ajuntament de mataró|ayuntamiento de mataró|mataró city council) •/i, // not the council's report
      /congesti/i, // a delay is not its cause
    ];
    for (const code of langs) {
      for (const [key, text] of Object.entries(strings[code]!)) {
        for (const claim of claims) expect(claim.test(String(text)), `${code} ${key}: ${text}`).toBe(false);
      }
    }
  });

  it('keeps "how real time works" about every operator', () => {
    expect(strings.en!['about.howRtDesc']).toContain('published by the operator');
    expect(strings.en!['about.howRtDesc']).not.toMatch(/\btrain\b/i);
  });

  it('localises the /sobre mail subjects', () => {
    for (const key of ['about.supportMailto', 'about.generalMailto']) {
      expect(new Set(langs.map((code) => strings[code]![key])).size).toBe(3);
      for (const code of langs) expect(strings[code]![key]).toMatch(/^mailto:\w+@arribo\.cat\?subject=\S+$/);
    }
  });
});

describe('data age and season in the three languages', () => {
  const now = 1_760_000_000_000;
  const labels = () => [
    freshness({ isRealTime: true, freshness: { fetchedAt: now - 12000 } }, now, false),
    freshness({ isEstimated: true, freshness: { fetchedAt: now - 15000 } }, now, false),
    freshness({}, now, false),
    freshness({ isRealTime: true, freshness: { fetchedAt: now - 180000 } }, now, false),
    freshness({ isRealTime: true, freshness: { fetchedAt: now - 12000 } }, now, true),
  ].map((f) => f.label);

  it.each([
    ['ca', ['En directe · fa 12 s', 'Estimació de posició · fa 15 s', 'Horari programat', 'Última previsió coneguda · fa 3 min', 'Sense connexió · Última previsió coneguda · fa 12 s']],
    ['es', ['En directo · hace 12 s', 'Estimación de posición · hace 15 s', 'Horario programado', 'Última previsión conocida · hace 3 min', 'Sin conexión · Última previsión conocida · hace 12 s']],
    ['en', ['Live · 12 s ago', 'Estimated position · 15 s ago', 'Scheduled timetable', 'Last known forecast · 3 min ago', 'Offline · Last known forecast · 12 s ago']],
  ] as const)('%s: how old a time is', async (code, expected) => {
    await setLang(code);
    expect(labels()).toEqual(expected);
  });

  it('words each source of the season in the current language, and keeps an unknown one as sent', async () => {
    const fetch = vi.fn();
    vi.stubGlobal('fetch', fetch);
    const source = (seasonSource: string) => seasonProvenance({ season: 'summer', seasonSource })!.source;
    for (const code of langs) {
      await setLang(code);
      expect([
        source('calendar'), source('default (no summer window covers this date)'), source('notice (horari especial)'),
        source('summer window 2026'), source('custom-unknown-source'),
      ]).toEqual([
        t('util.season.srcCalendar'), t('util.season.srcDefaultNoSummer'), t('util.season.srcNoticeDetail', { detail: 'horari especial' }),
        t('util.season.srcWindowDetail', { detail: '2026' }), 'custom-unknown-source',
      ]);
    }
    expect(fetch).not.toHaveBeenCalled();
  });
});
