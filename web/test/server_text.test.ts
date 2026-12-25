// The server writes some texts in Catalan only. The pages translate them by their wording, so
// every one the Go sources hold has to be in the Catalan dictionary, letter for letter.
import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { dadesNs } from '../src/shared/i18n/ns/dades';
import { planNs } from '../src/shared/i18n/ns/plan';
import { commonNs } from '../src/shared/i18n/ns/common';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { creditText } from '../src/shared/i18n/serverText';

const app = resolve(__dirname, '../../app');
const go = readdirSync(app)
  // calendar.go has a `Source` of its own, in English and never shown.
  .filter((f) => f.endsWith('.go') && !f.endsWith('_test.go') && f !== 'calendar.go')
  .map((f) => readFileSync(resolve(app, f), 'utf8'))
  .join('\n');
const found = (pattern: RegExp) => [...go.matchAll(pattern)].map((m) => m[1]!);
const known = (ns: { ca: Readonly<Record<string, string>> }, prefix: string) =>
  Object.entries(ns.ca).filter(([k]) => k.startsWith(prefix)).map(([, v]) => v);

describe('texts the server sends in Catalan', () => {
  it('knows every operator source and attribution', () => {
    const sources = found(/\bSource(?::| =)\s*"((?:[^"\\\n]|\\.)*)"/g);
    const attributions = found(/[aA]ttribution\s*=\s*"((?:[^"\\\n]|\\.)*)"/g).filter((s) => /font|dades|Dades/.test(s));
    // What some credits have behind their name.
    const added = found(/[aA]ttribution\w*\s*\+\s*" · ([^"\n]+)"/g);
    expect(added).toHaveLength(4);
    expect(sources.length).toBeGreaterThan(20);
    expect(attributions.length).toBeGreaterThan(15);
    for (const text of sources) expect(known(dadesNs, 'dades.server.'), text).toContain(text);
    for (const text of [...attributions, ...added.map((s) => s.trim())]) expect(known(commonNs, 'sources.server.'), text).toContain(text);
  });

  it('knows the planner messages', () => {
    for (const text of known(planNs, 'plan.server.')) expect(go, text).toContain(`"${text}"`);
    expect(known(planNs, 'plan.server.')).toHaveLength(12);
  });

  it('translates a joined text and leaves an unknown one alone', async () => {
    await initI18n([commonNs]);
    await setLang('en');
    expect(creditText('TMG Girona · Previsions en temps real (font no oficial) · Sagalés (font no oficial)'))
      .toBe('TMG Girona · Real-time predictions (unofficial source) · Sagalés (unofficial source)');
    expect(creditText('Powered by TRAM Barcelona · Actualitzat 2026-12-25')).toBe('Powered by TRAM Barcelona · Updated 2026-12-25');
    expect(creditText('Moventis (previsions del seu web, font no oficial) · Recorreguts i horaris: Generalitat de Catalunya'))
      .toBe('Moventis (predictions from its website, unofficial source) · Routes and timetables: Generalitat de Catalunya');
    expect(creditText('Powered by TRAM Barcelona')).toBe('Powered by TRAM Barcelona');
    await setLang('ca');
  });
});
