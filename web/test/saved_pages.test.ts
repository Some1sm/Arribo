/** The timetables kept for when there is no signal, and what they say on another day or hour. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { parsePage, type PageFacts } from '../src/shared/api/pages';
import { coversDay, markNext, nextFromTimetable, showDay } from '../src/shared/factsDay';
import { setLang } from '../src/shared/i18n/runtime';
import { SAVED_MAX, SAVED_MS, savedAt, savedPage, savePage } from '../src/shared/savedPages';
import { keepFavorites, stopPage } from '../src/shared/stopPages';
import type { FavoriteStop } from '../src/shared/stops/favorites';
import { type CacheStub, htmlReply, lineHtml, stopHtml, stubCaches } from './pageStubs';

const page = (html: string): PageFacts => parsePage(html)!;
/** 24 December 2026 is a Thursday; Catalonia is one hour ahead of UTC. */
const at = (clock: string, day = '2026-12-24') => Date.parse(`${day}T${clock}:00+01:00`);

let kept: CacheStub;
beforeEach(async () => {
  kept = stubCaches();
  localStorage.clear();
  await setLang('ca');
});
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });

describe('saved pages', () => {
  it('gives back what the server wrote, and when it was saved', async () => {
    await savePage('/parada/mataro/estacio', page(stopHtml()), 1000);
    const found = (await savedPage('/parada/mataro/estacio', 2000))!;
    expect([found.title, found.savedAt, found.article.dataset.slug]).toEqual(['Mataró: horari', 1000, 'mataro/estacio']);
    expect(await savedAt('/parada/mataro/estacio')).toBe(1000);
    expect(await savedPage('/parada/mataro/altra', 2000)).toBeNull();
  });

  it('finds the timetable in another language when it is not kept in this one', async () => {
    await savePage('/parada/mataro/estacio', page(stopHtml()), 1000);
    expect((await savedPage('/en/stop/mataro/estacio', 2000))?.article.dataset.lang).toBe('ca');
    expect(await savedAt('/en/stop/mataro/estacio')).toBe(0);
  });

  it('keeps the newest pages and none older than a week', async () => {
    await savePage('/linia/a/vella', page(lineHtml()), 1000);
    for (let i = 0; i < SAVED_MAX + 3; i++) await savePage(`/linia/a/${i}`, page(lineHtml()), 2000 + i);
    expect(kept.store.size).toBe(SAVED_MAX);
    expect(kept.store.has('/linia/a/vella')).toBe(false);
    expect(await savedPage(`/linia/a/${SAVED_MAX}`, 2000 + SAVED_MAX + SAVED_MS)).toBeNull();
    await savePage('/linia/a/nova', page(lineHtml()), 3000 + SAVED_MS);
    expect([...kept.store.keys()]).toEqual(['/linia/a/nova']);
  });

  it('does without a cache', async () => {
    vi.stubGlobal('caches', { open: async () => { throw new Error('off'); } });
    await savePage('/linia/a/b', page(lineHtml()));
    expect(await savedPage('/linia/a/b')).toBeNull();
  });
});

describe('a saved timetable on another day', () => {
  it('puts today’s kind of day first and drops what it said of the other day', () => {
    const { article } = page(lineHtml());
    expect(showDay(article, '2026-12-26')).toBe(true);
    const days = [...article.querySelectorAll<HTMLElement>('.facts-day')];
    expect(days.map((d) => [d.dataset.day, d.classList.contains('is-today'), Boolean(d.querySelector('.facts-today'))])).toEqual([['saturday', true, true], ['weekday', false, false]]);
    expect(article.querySelector('.facts-note, .facts-short')).toBeNull();
  });

  it('says it does not cover a day the server did not write', () => {
    const { article } = page(lineHtml());
    expect(showDay(article, '2027-02-01')).toBe(false);
    expect(coversDay(article, '2027-02-01')).toBe(false);
  });

  it('marks the next departure of today only', () => {
    const { article } = page(lineHtml());
    markNext(article, at('08:10'));
    expect([...article.querySelectorAll('mark')].map((m) => m.textContent)).toEqual(['08:30']);
    markNext(article, at('08:45'));
    expect([...article.querySelectorAll('mark')].map((m) => m.textContent)).toEqual(['09:00']);
    markNext(article, at('22:00'));
    expect(article.querySelector('mark')).toBeNull();
  });
});

describe('the next departures of a stop from its saved page', () => {
  it('leaves out those that have gone', () => {
    const next = nextFromTimetable(page(stopHtml()).article, at('08:15'));
    expect(next.map((d) => [d.code, d.toward, d.at])).toEqual([['R1', 'Blanes', 8.5 * 3600], ['R1', 'Blanes', 23 * 3600 + 50 * 60]]);
  });

  it('after midnight goes on with the night of the day before, and by day shows nothing of it', () => {
    const { article } = page(stopHtml({ times: '08:00 23:50 00:20' }));
    expect(nextFromTimetable(article, at('00:05', '2026-12-25')).map((d) => d.at)).toEqual([86400 + 20 * 60]);
    expect(nextFromTimetable(article, at('08:00', '2026-12-25'))).toEqual([]);
  });
});

describe('a page written after midnight', () => {
  it('has the last buses of the day before without signal, apart from today’s', () => {
    const { article } = page(stopHtml().replace('data-toward="Blanes"', 'data-toward="Blanes" data-night="00:20 00:50"'));
    expect(nextFromTimetable(article, at('00:30')).map((d) => d.at)).toEqual([50 * 60, 8 * 3600, 8.5 * 3600, 23 * 3600 + 50 * 60]);
    expect(nextFromTimetable(article, at('00:30', '2026-12-25'))).toEqual([]);
  });
});

describe('the timetables of the favourites', () => {
  const starred = { id: '1200', name: 'Estació', lines: [{ lineRef: 'moventis:C-10' }] } as unknown as FavoriteStop;

  it('are read once a day, and the page of a stop is remembered', async () => {
    vi.useFakeTimers({ now: at('08:00'), toFake: ['Date'] });
    const asked: string[] = [];
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      asked.push(url);
      return url.includes('/parada/') ? htmlReply(stopHtml(), '/parada/mataro/estacio') : htmlReply(lineHtml(), url);
    }));
    await keepFavorites(['moventis/c-10'], [starred]);
    expect(asked).toEqual(['/linia/moventis/c-10', '/parada/id/moventis%3AC-10~1200']);
    expect([...kept.store.keys()]).toEqual(['/linia/moventis/c-10', '/parada/mataro/estacio']);
    expect(stopPage(starred)).toBe('mataro/estacio');
    await keepFavorites(['moventis/c-10'], [starred]);
    expect(asked).toHaveLength(2);
    vi.setSystemTime(at('08:00', '2026-12-25'));
    await keepFavorites(['moventis/c-10'], [starred]);
    expect(asked.slice(2)).toEqual(['/linia/moventis/c-10', '/parada/mataro/estacio']);
  });

  it('two operators can give their stops the same number', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => htmlReply(stopHtml(), '/parada/mataro/estacio')));
    await keepFavorites([], [starred]);
    expect(stopPage({ ...starred, lines: [{ lineRef: 'sagales:603' }] } as unknown as FavoriteStop)).toBeUndefined();
  });

  it('goes on when one of them does not answer', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.includes('/linia/')) throw new TypeError('Failed to fetch');
      return htmlReply(stopHtml(), '/parada/mataro/estacio');
    }));
    await keepFavorites(['moventis/c-10'], [starred]);
    expect([...kept.store.keys()]).toEqual(['/parada/mataro/estacio']);
  });
});
