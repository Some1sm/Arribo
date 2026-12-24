/**
 * Timetables for when there is no signal: the article of the last pages of lines and stops
 * opened, and of the favourites. Only what the server writes, which has nothing live in it.
 *
 * As many as the other offline answers (32), but kept a week and not a day: the page says its
 * days one by one, and a commuter opens it at the same hour, a minute more than a day later.
 */
import { PAGE_LANGS, pagePath, parsePagePath } from './address';
import { parsePage, type PageFacts } from './api/pages';

const CACHE = 'arribo-saved-pages';
export const SAVED_MAX = 32;
export const SAVED_MS = 7 * 86400000;

export interface SavedPage extends PageFacts {
  savedAt: number;
}

const open = async (): Promise<Cache | null> => {
  try {
    return typeof caches === 'undefined' ? null : await caches.open(CACHE);
  } catch {
    return null;
  }
};
const at = (response: Response | undefined) => Number(response?.headers.get('X-Arribo-Cached-At')) || 0;

export async function savePage(path: string, page: PageFacts, now = Date.now()): Promise<void> {
  const cache = await open();
  if (!cache) return;
  try {
    const head = document.createElement('title');
    head.textContent = page.title;
    const body = `<!DOCTYPE html>${head.outerHTML}${page.article.outerHTML}`;
    await cache.delete(path);
    await cache.put(path, new Response(body, { headers: { 'Content-Type': 'text/html; charset=utf-8', 'X-Arribo-Cached-At': String(now) } }));
    const keys = [...await cache.keys()];
    const ages = await Promise.all(keys.map(async (key) => at(await cache.match(key))));
    await Promise.all(keys.filter((_, i) => i < keys.length - SAVED_MAX || now - ages[i]! >= SAVED_MS).map((key) => cache.delete(key)));
  } catch { /* storage full or off */ }
}

/** Kept in another language is still the timetable. */
const inAnyLanguage = (path: string): string[] => {
  const page = parsePagePath(path);
  return page ? [path, ...PAGE_LANGS.map((lang) => pagePath(page.kind, page.slug, lang)).filter((other) => other !== path)] : [path];
};

export async function savedPage(path: string, now = Date.now()): Promise<SavedPage | null> {
  try {
    const cache = await open();
    for (const address of cache ? inAnyLanguage(path) : []) {
      const found = await cache!.match(address);
      const savedAt = at(found);
      if (!found || !savedAt || now - savedAt >= SAVED_MS) continue;
      const page = parsePage(await found.text());
      if (page) return { ...page, savedAt };
    }
  } catch { /* storage off */ }
  return null;
}

/** When it was saved; 0 when it is not. */
export async function savedAt(path: string): Promise<number> {
  try {
    return at(await (await open())?.match(path));
  } catch {
    return 0;
  }
}
