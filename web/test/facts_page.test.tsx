/** The pages of stops and towns: what the server wrote, and what is left of it without signal. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import FactsPage, { namespaces } from '../src/pages/facts/Page';
import { clearSharedCache } from '../src/shared/api/client';
import { initI18n, LANG_EVENT, setLang, t } from '../src/shared/i18n/runtime';
import { initSettings } from '../src/shared/settings';
import { savePage } from '../src/shared/savedPages';
import { parsePage } from '../src/shared/api/pages';
import { type CacheStub, htmlReply, stopHtml, stubCaches } from './pageStubs';
import { reply } from './helpers';

const PATH = '/parada/mataro/estacio';
const NOW = Date.parse('2026-12-24T08:10:00+01:00');
const BOARD = {
  lines: [{ code: 'R1', color: '#123456', ink: '#ffffff', page: 'rodalies/r1' }],
  departures: [{ line: 0, destination: 'Blanes', departureTime: '08:32', minutesAway: 22, isRealTime: true, delayMins: 2 }],
  sources: ['Renfe'],
};

let dispose: (() => void) | undefined;
let kept: CacheStub;
let online = true;
let asked: string[] = [];
let missing = false;
let board: object = BOARD;
const text = () => document.body.textContent ?? '';
const count = (part: string) => text().split(part).length - 1;
/** Timers and promises, one after another. */
async function pass(ms = 0) {
  await vi.advanceTimersByTimeAsync(ms);
  flush();
  await vi.advanceTimersByTimeAsync(0);
  flush();
}

beforeEach(async () => {
  vi.useFakeTimers({ now: NOW });
  localStorage.clear();
  document.body.innerHTML = '';
  clearSharedCache();
  kept = stubCaches();
  online = true;
  missing = false;
  board = BOARD;
  asked = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    asked.push(url);
    if (!online) throw new TypeError('Failed to fetch');
    if (url.startsWith('/api/stop/')) return reply(board);
    if (missing) return { ...htmlReply('<h1>404</h1>', url), ok: false, status: 404 };
    return htmlReply(stopHtml(), url);
  }));
  window.history.replaceState(null, '', PATH);
  await setLang('ca');
  initSettings();
  await initI18n(namespaces);
});
afterEach(() => {
  dispose?.();
  dispose = undefined;
  vi.useRealTimers();
  vi.unstubAllGlobals();
  window.history.replaceState(null, '', '/');
});
const open = async () => {
  dispose = render(() => <FactsPage />, document.body);
  await pass();
};

describe('a stop’s page without signal', () => {
  it('shows the timetable it kept, says so once and when it was saved, and nothing as live', async () => {
    await savePage(PATH, parsePage(stopHtml())!, NOW - 60_000);
    online = false;
    await open();
    await pass(100);
    expect(count('només horari')).toBe(2);
    expect(document.querySelector('.facts-saved')!.textContent).toContain('08:09');
    expect(document.querySelector('.facts-saved ~ .facts .facts-no-answer')).not.toBeNull();
    const rows = [...document.querySelectorAll('.facts-board li')].map((li) => li.textContent);
    expect(rows).toHaveLength(2);
    expect(rows[0]).toContain('08:30');
    expect(rows.join()).not.toContain('08:00');
    expect(document.querySelectorAll('.facts-board .dep-delay-pill')[0]!.textContent).toBe('Programat');
  });

  it('says that an operator does not answer, instead of no more departures', async () => {
    board = { ...BOARD, sourceDown: true };
    await open();
    await pass(100);
    expect(text()).toContain('22 min');
    expect(text()).toContain('aquí poden faltar els seus autobusos');
    dispose!();
    document.body.innerHTML = '';
    board = { ...BOARD, departures: [], sourceDown: true };
    await open();
    await pass(100);
    expect(text()).toContain('Això no vol dir que no en passi cap');
    expect(text()).not.toContain(t('facts.none'));
  });

  it('says when the next ones are after the last of the day', async () => {
    const next = { line: 0, destination: 'Blanes', departureTime: '06:05', minutesAway: 1300, isRealTime: false, isToday: false, isFirstOfDay: true, date: '2026-12-25' };
    board = { ...BOARD, departures: [], laterDepartures: [next, { ...next, departureTime: '07:05', isFirstOfDay: false }] };
    await open();
    await pass(100);
    expect(text()).toContain(t('facts.none'));
    expect(text()).toContain(t('later.title'));
    expect([...document.querySelectorAll('.facts-board-at strong')].map((e) => e.textContent)).toEqual(['🌅 Demà 06:05', 'Demà 07:05']);
  });

  it('puts the page of the server in its place when the signal is back, without loading again', async () => {
    await savePage(PATH, parsePage(stopHtml())!, NOW - 60_000);
    online = false;
    await open();
    await pass(100);
    online = true;
    await pass(10_000);
    await pass(100);
    expect(document.querySelector('.facts-saved')).toBeNull();
    expect(document.querySelectorAll('.facts-board li')).toHaveLength(1);
    expect(text()).toContain('22 min');
    const pages = () => asked.filter((url) => url === PATH).length;
    const before = pages();
    await pass(60_000);
    expect(pages()).toBe(before);
  });

  it('says that a page it never opened is not here, until it can be read', async () => {
    online = false;
    await open();
    expect(document.querySelector('.facts-missing h1')).not.toBeNull();
    expect(document.querySelector('.facts-board')).toBeNull();
    online = true;
    await pass(10_000);
    await pass(100);
    expect(document.querySelector('.facts-missing')).toBeNull();
    expect(document.querySelector('h1')!.textContent).toBe('Mataró');
    expect(kept.store.has(PATH)).toBe(true);
  });

  it('does not show yesterday’s hours as today’s', async () => {
    await savePage(PATH, parsePage(stopHtml({ day: '2026-12-22' }))!, NOW - 2 * 86400_000);
    online = false;
    await open();
    await pass(100);
    expect(document.querySelectorAll('.facts-board li')).toHaveLength(0);
    expect(document.querySelector('.facts-saved')!.textContent).toMatch(/dimarts, 22/);
  });
});

describe('a stop’s page', () => {
  it('stops asking when it is hidden, and asks at once when it is seen again', async () => {
    await open();
    await pass(100);
    const boards = () => asked.filter((url) => url.startsWith('/api/stop/')).length;
    expect(boards()).toBeGreaterThan(0);
    const hidden = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    document.dispatchEvent(new Event('visibilitychange'));
    const before = boards();
    await pass(120_000);
    expect(boards()).toBe(before);
    hidden.mockReturnValue('visible');
    document.dispatchEvent(new Event('visibilitychange'));
    await pass(10);
    expect(boards()).toBe(before + 1);
    hidden.mockRestore();
  });

  it('stays where it is when the texts of its language arrive, and changes page with the language', async () => {
    const go = vi.fn();
    vi.stubGlobal('location', { ...window.location, pathname: '/es/parada/mataro/estacio', replace: go });
    await setLang('es');
    await open();
    document.dispatchEvent(new CustomEvent(LANG_EVENT, { detail: { lang: 'es' } }));
    expect(go).not.toHaveBeenCalled();
    await setLang('en');
    expect(go).toHaveBeenCalledExactlyOnceWith('/en/stop/mataro/estacio');
  });

  it('says so when it does not exist, and does not ask again', async () => {
    missing = true;
    await open();
    await pass(100);
    expect(document.querySelector('.facts-missing')!.textContent).toContain('no existeix');
    expect(document.querySelector('.facts-missing button')).toBeNull();
    await pass(60_000);
    expect(asked.filter((url) => url === PATH)).toHaveLength(1);
  });

  it('left open overnight, takes the timetable of the new day', async () => {
    await open();
    await pass(100);
    const pages = () => asked.filter((url) => url === PATH).length;
    const before = pages();
    document.dispatchEvent(new Event('visibilitychange'));
    await pass(100);
    expect(pages()).toBe(before);
    vi.setSystemTime(NOW + 86400_000);
    document.dispatchEvent(new Event('visibilitychange'));
    await pass(100);
    expect(pages()).toBe(before + 1);
  });

  it('is all in its language when the texts of it come after the page', async () => {
    window.history.replaceState(null, '', '/en/stop/mataro/estacio');
    board = { ...BOARD, sources: ['Moventis (previsions del seu web, font no oficial) · Recorreguts i horaris: Generalitat de Catalunya'] };
    await open();
    await pass(100);
    const button = document.querySelector('.facts-save')!;
    expect(button.textContent).toBe('☆ Desa');
    const changed = setLang('en');
    await vi.waitFor(async () => { await pass(10); expect(t('facts.save')).toBe('Save'); });
    await changed;
    await pass();
    expect(button.textContent).toBe('☆ Save');
    expect(document.querySelector('.facts-credit')!.textContent)
      .toBe('Moventis (predictions from its website, unofficial source) · Routes and timetables: Generalitat de Catalunya');
  });

  it('is saved with its lines and its address', async () => {
    await open();
    await pass(100);
    const button = document.querySelector<HTMLButtonElement>('.facts-save')!;
    expect(button.getAttribute('aria-pressed')).toBe('false');
    button.click();
    await pass();
    expect(button.getAttribute('aria-pressed')).toBe('true');
    const [saved] = JSON.parse(localStorage.getItem('arribo_mataro_fav_stops')!) as { id: string; page: string; lines: { lineRef: string }[] }[];
    expect([saved!.id, saved!.page, saved!.lines.map((l) => l.lineRef)]).toEqual(['p:mataro/estacio', 'mataro/estacio', ['renfe_rodalies:R1']]);
  });
});
