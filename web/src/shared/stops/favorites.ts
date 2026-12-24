/** Favourite stops and lines: the same localStorage keys and records as before the rewrite. */
import { createSignal } from 'solid-js';
import { t } from '../i18n/runtime';
import { renamedLine } from '../lineCodes';

export const FAV_STOPS_KEY = 'arribo_mataro_fav_stops';
export const FAV_LINES_KEY = 'arribo_mataro_fav_lines';

export interface FavoriteStop {
  id: string;
  code?: string;
  name?: string;
  lines?: unknown[];
  /** Starred on its page: the address after /parada/, "mataro/estacio". All its lines together. */
  page?: string;
  addedAt?: number;
}

export interface FavoriteLine {
  id: string;
  code?: string;
  name?: string;
  agency?: string;
  agencyId?: string;
  mode?: string;
  color?: string;
  textColor?: string;
  addedAt?: number;
}

/** What is known about a line when it is starred. */
export type LineMeta = Partial<Omit<FavoriteLine, 'id' | 'addedAt'>>;

function load<T extends { id: string }>(key: string, limit: number): T[] {
  try {
    const parsed: unknown = JSON.parse(window.localStorage.getItem(key) || '[]');
    return Array.isArray(parsed) ? (parsed as T[]).filter((e) => e && e.id).slice(0, limit) : [];
  } catch {
    return [];
  }
}

function persist(key: string, value: unknown): void {
  try { window.localStorage.setItem(key, JSON.stringify(value)); } catch { /* this page only */ }
}

/** A favourite saved before its line changed code. */
function present(line: FavoriteLine): FavoriteLine {
  const id = renamedLine(String(line.id));
  if (!id) return line;
  const bare = (ref: string) => ref.slice(ref.indexOf(':') + 1);
  return { ...line, id, ...(line.code === bare(String(line.id)) ? { code: bare(id) } : {}) };
}

export function createFavorites() {
  let stopList = load<FavoriteStop>(FAV_STOPS_KEY, 100);
  let lineList = load<FavoriteLine>(FAV_LINES_KEY, 50).map(present);
  const [stops, setStops] = createSignal<readonly FavoriteStop[]>(stopList);
  const [lines, setLines] = createSignal<readonly FavoriteLine[]>(lineList);

  const saveStops = (next: FavoriteStop[]) => {
    stopList = next;
    persist(FAV_STOPS_KEY, next);
    setStops(next);
  };
  const saveLines = (next: FavoriteLine[]) => {
    lineList = next;
    persist(FAV_LINES_KEY, next);
    setLines(next);
  };
  const stopIndex = (id: string) => stopList.findIndex((s) => String(s.id).trim() === id || String(s.code).trim() === id);
  const lower = (v: unknown) => String(v || '').trim().toLowerCase();

  return {
    /** Reactive. */
    stops,
    /** Reactive. */
    lines,
    /** Reactive. */
    count: () => stops().length + lines().length,

    isFavoriteStop(stopId: unknown): boolean {
      stops();
      return Boolean(stopId) && stopIndex(String(stopId).trim()) >= 0;
    },

    /** Returns true when the stop is now a favourite. */
    toggleStop(stopId: unknown, name = '', stopLines: unknown[] = [], page = ''): boolean {
      if (!stopId) return false;
      const id = String(stopId).trim();
      const index = stopIndex(id);
      if (index >= 0) {
        saveStops(stopList.filter((_, i) => i !== index));
        return false;
      }
      saveStops([...stopList, { id, code: id, name: name || t('stopFeat.stopFallback', { id }), lines: stopLines, ...(page ? { page } : {}), addedAt: Date.now() }]);
      return true;
    },

    /** `key` is the catalogue's lineRef or id when it differs from what the caller holds. */
    isFavoriteLine(lineId: unknown, key: unknown = lineId): boolean {
      const ids = new Set(lines().map((l) => lower(l.id)));
      return Boolean(lineId) && (ids.has(lower(lineId)) || ids.has(lower(key)));
    },

    /** Returns true when the line is now a favourite. */
    toggleLine(lineId: unknown, key: string = String(lineId ?? '').trim(), meta: LineMeta = {}): boolean {
      if (!lineId) return false;
      const index = lineList.findIndex((l) => lower(l.id) === lower(key) || lower(l.id) === lower(lineId));
      if (index >= 0) {
        saveLines(lineList.filter((_, i) => i !== index));
        return false;
      }
      saveLines([...lineList, {
        id: key,
        code: String(meta.code || key),
        name: String(meta.name || meta.code || key),
        agency: String(meta.agency || ''),
        agencyId: String(meta.agencyId || 'mataro'),
        mode: String(meta.mode || ''),
        color: String(meta.color || ''),
        textColor: String(meta.textColor || ''),
        addedAt: Date.now(),
      }]);
      return true;
    },
  };
}

export type Favorites = ReturnType<typeof createFavorites>;
