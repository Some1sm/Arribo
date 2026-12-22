import { beforeEach, describe, expect, it, vi } from 'vitest';
import { commonNs } from '../src/shared/i18n/ns/common';
import { dadesNs } from '../src/shared/i18n/ns/dades';
import { mainNs } from '../src/shared/i18n/ns/main';
import { planNs } from '../src/shared/i18n/ns/plan';
import { staticNs } from '../src/shared/i18n/ns/static';
import { fill, initialLang, initI18n, isKey, LANG_EVENT, LANG_STORAGE_KEY, lang, list, locale, setLang, t } from '../src/shared/i18n/runtime';

const namespaces = [commonNs, mainNs, dadesNs, planNs, staticNs];
const placeholders = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort().join();

beforeEach(async () => {
  localStorage.clear();
  await initI18n(namespaces);
  await setLang('ca');
});

describe('dictionaries', () => {
  it.each(namespaces.map((ns) => [ns.name, ns] as const))('%s: es and en have the keys and placeholders of ca', async (_, ns) => {
    for (const code of ['es', 'en'] as const) {
      const other = (await ns.load[code]()).default;
      expect(Object.keys(other).sort()).toEqual(Object.keys(ns.ca).sort());
      for (const [key, value] of Object.entries(ns.ca)) expect([key, placeholders(other[key]!)]).toEqual([key, placeholders(value)]);
    }
  });

  it('no key is defined by two namespaces with different text', () => {
    const seen = new Map<string, string>();
    for (const ns of namespaces) {
      for (const [key, value] of Object.entries(ns.ca)) {
        if (seen.has(key)) expect([key, value]).toEqual([key, seen.get(key)]);
        seen.set(key, value);
      }
    }
  });
});

describe('runtime', () => {
  it('fills placeholders and leaves unknown ones', () => {
    expect(fill('{a} i {b}', { a: 1 })).toBe('1 i {b}');
    expect(t('landing.linesMany', { n: 3 })).toContain('3');
    expect(isKey('nope.nope')).toBe(false);
    expect(isKey('landing.linesOne')).toBe(true);
  });

  it('switches language, saves it and tells the document', async () => {
    const heard = vi.fn();
    document.addEventListener(LANG_EVENT, heard);
    expect(await setLang('en')).toBe(true);
    expect([lang(), locale(), document.documentElement.lang, localStorage.getItem(LANG_STORAGE_KEY)]).toEqual(['en', 'en-GB', 'en', 'en']);
    expect(list(['a', null, 'b', 'c'])).toBe('a, b and c');
    expect(heard).toHaveBeenCalledTimes(1);
    expect(await setLang('xx' as never)).toBe(false);
    document.removeEventListener(LANG_EVENT, heard);
  });

  it('the last of two quick switches wins', async () => {
    const first = setLang('es');
    const second = setLang('en');
    await Promise.all([first, second]);
    expect(lang()).toBe('en');
  });

  it('starts from the saved language, else the browser', () => {
    localStorage.setItem(LANG_STORAGE_KEY, 'es');
    expect(initialLang()).toBe('es');
    localStorage.clear();
    vi.spyOn(navigator, 'languages', 'get').mockReturnValue(['fr-FR', 'en-US']);
    expect(initialLang()).toBe('en');
    vi.spyOn(navigator, 'languages', 'get').mockReturnValue(['fr']);
    expect(initialLang()).toBe('ca');
  });
});
