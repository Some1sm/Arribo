/** The page of a starred stop, and the timetables of the favourites kept for when there is no signal. */
import { pagePath, parsePagePath } from './address';
import { fetchPage } from './api/pages';
import { catalanDay } from './factsDay';
import { lang } from './i18n/runtime';
import { savedAt, savePage } from './savedPages';
import type { FavoriteStop } from './stops/favorites';

/** localStorage: the page of each stop starred by its operator's number, by line and number. */
const PAGES_KEY = 'arribo_stop_pages';
const WARM_MAX = 12;

function pages(): Record<string, string> {
  try {
    return JSON.parse(localStorage.getItem(PAGES_KEY) || '{}') as Record<string, string> | null ?? {};
  } catch {
    return {};
  }
}

/** Two operators can give two stops the same number. */
const keyOf = (stop: FavoriteStop): string => `${firstLine(stop)}~${stop.id}`;

/** "mataro/estacio", when it is known. */
export const stopPage = (stop: FavoriteStop): string | undefined => stop.page || pages()[keyOf(stop)];

/** The address that leads to the page of a stop known by one of its lines and its number there. */
export const stopLink = (line: string, id: string): string => pagePath('stop', `id/${encodeURIComponent(line)}~${encodeURIComponent(id)}`, lang());

function firstLine(stop: FavoriteStop): string {
  for (const l of stop.lines ?? []) {
    const known = typeof l === 'object' && l !== null ? l as { lineRef?: string; id?: string } : null;
    const ref = String(known ? known.lineRef || known.id || '' : l ?? '').trim();
    if (ref) return ref;
  }
  return '';
}

/**
 * Reads the pages of the favourites that were not read today, one after another: they are of
 * our own server, and no operator is asked for anything.
 */
export async function keepFavorites(linePages: readonly string[], stops: readonly FavoriteStop[]): Promise<void> {
  const wanted = [
    ...linePages.map((page) => ({ path: pagePath('line', page, lang()), stop: null })),
    ...stops.map((stop) => {
      const page = stopPage(stop);
      const line = firstLine(stop);
      return { path: page ? pagePath('stop', page, lang()) : line ? stopLink(line, stop.id) : '', stop };
    }),
  ].filter(({ path }) => path).slice(0, WARM_MAX);
  const today = catalanDay();
  for (const { path, stop } of wanted) {
    if (navigator.onLine === false) return;
    const at = await savedAt(path);
    if (at && catalanDay(at) === today) continue;
    const page = await fetchPage(path).catch(() => null);
    if (!page) continue;
    await savePage(page.path, page);
    const slug = parsePagePath(page.path)?.slug;
    if (!stop || stop.page || !slug) continue;
    try { localStorage.setItem(PAGES_KEY, JSON.stringify({ ...pages(), [keyOf(stop)]: slug })); } catch { /* found again next time */ }
  }
}
