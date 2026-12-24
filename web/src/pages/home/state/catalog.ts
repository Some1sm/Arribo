/** The catalogue of lines and operators, from the last visit first and then from /api/lines. */
import { createSignal } from 'solid-js';
import { parsePagePath, servedLine } from '../../../shared/address';
import { writePages } from '../../../shared/api/linePages';
import { fetchLines, type CatalogLine, type Operator } from '../../../shared/api/lines';
import { applyLineColors, isRailLineId } from '../../../shared/colors';
import { setFooterOperators } from '../../../shared/ui/chrome';

const LINES_KEY = 'arribo_lines_cache';
const OPERATORS_KEY = 'arribo_operators_cache';

export type CatalogOperator = Operator & { name: string };

export interface Catalog {
  /** Lines with a live view in the app: listed, filtered and drawn on the map. */
  available: readonly CatalogLine[];
  /** Every known line: colours any badge. Null until a catalogue has been read. */
  all: readonly CatalogLine[] | null;
  operators: readonly CatalogOperator[];
  /** What the visitor can open: `available` plus the openable rail and interurban lines. */
  picker: readonly CatalogLine[];
  byRef: ReadonlyMap<string, CatalogLine>;
  /** The only line with this code among gencat_bus: old links name it by code. */
  gencatByCode: ReadonlyMap<string, CatalogLine | null>;
  byId: ReadonlyMap<string, number>;
  byCode: ReadonlyMap<string, number>;
  /** By the address of its page. */
  byPage: ReadonlyMap<string, CatalogLine>;
}

const lower = (v: unknown) => String(v ?? '').toLowerCase();
const mataro = (id: string, name: string, color: string, dark: boolean, ...directions: string[]): CatalogLine => ({
  id,
  code: `L${id}`,
  name: `Línia ${id} - ${name}`,
  color,
  textColor: dark ? '#09090b' : '#ffffff',
  agency: 'Mataró Bus (Avanza)',
  agencyId: 'mataro',
  group: 'mataro',
  page: `mataro-bus/l${id}`,
  directions: directions.map((dir, i) => ({ dirId: String(i), name: dir })),
});
/** The town's own lines, so a first visit without network still shows something to open. */
const EMERGENCY: readonly CatalogLine[] = [
  mataro('1', 'Circular Mataró', '#ff00ff', true, 'Circular'),
  mataro('2', 'Circular Mataró', '#804000', false, 'Circular'),
  mataro('3', 'Camí de la Serra - Rocafonda', '#808080', true, 'Sentit Anada', 'Sentit Tornada'),
  mataro('4', 'Cirera - Molins', '#ff0000', true, 'Sentit Anada', 'Sentit Tornada'),
  mataro('5', 'Estació Rodalies - Hospital de Mataró', '#00ea00', true, 'Cap a Hospital', 'Cap a Estació'),
  mataro('6', 'Ctra. de Cirera - Institut Català Salut', '#febf01', true, 'Sentit Anada', 'Sentit Tornada'),
  mataro('7', 'Pl. de les Tereses - Cerdanyola', '#80ffff', true, 'Sentit Anada', 'Sentit Tornada'),
  mataro('8', 'Estació Rodalies - Galícia', '#008040', false, 'Cap a Galícia', 'Cap a Estació'),
];

function operatorList(operators: readonly Operator[] | null, lines: readonly CatalogLine[]): CatalogOperator[] {
  const list = (operators ?? []).map((o) => ({ ...o, id: String(o.id), name: o.name || String(o.id), shortName: o.shortName || o.name || String(o.id) }));
  const seen = new Set(list.map((o) => o.id));
  for (const l of lines) {
    const id = l.agencyId || 'mataro';
    if (seen.has(id)) continue;
    seen.add(id);
    list.push({ id, name: l.groupName || l.agency || id, shortName: l.groupName || l.agency || id, mode: l.mode || '' });
  }
  return list;
}

export function buildCatalog(lines: readonly CatalogLine[] | null, operators: readonly Operator[] | null): Catalog {
  const available = lines ? lines.filter((l) => l.trackable !== false) : EMERGENCY;
  const byRef = new Map<string, CatalogLine>();
  const gencatByCode = new Map<string, CatalogLine | null>();
  for (const l of lines ?? []) {
    const ref = lower(l.lineRef);
    if (ref && !byRef.has(ref)) byRef.set(ref, l);
    if (l.agencyId === 'gencat_bus') gencatByCode.set(lower(l.code), gencatByCode.has(lower(l.code)) ? null : l);
  }
  const byPage = new Map<string, CatalogLine>();
  for (const l of lines ?? EMERGENCY) if (l.page) byPage.set(l.page, l);
  const byId = new Map<string, number>();
  const byCode = new Map<string, number>();
  available.forEach((l, i) => {
    if (!byId.has(lower(l.id))) byId.set(lower(l.id), i);
    if (!byCode.has(lower(l.code))) byCode.set(lower(l.code), i);
  });
  return {
    available,
    all: lines,
    operators: operatorList(operators, available),
    picker: [...available, ...(lines ?? []).filter((l) => l.lineRef && l.openable)],
    byRef,
    gencatByCode,
    byId,
    byCode,
    byPage,
  };
}

let current = buildCatalog(null, null);
const [value, setValue] = createSignal<Catalog>(current);

/** Reactive. */
export const catalog = value;
const [guess, setGuess] = createSignal(true);
/** Nothing is known of the lines yet, neither from the server nor from the last visit. Reactive. */
export const catalogIsGuess = guess;
/** The newest catalogue, for event handlers and other code outside the graph. */
export const catalogNow = () => current;

/** A line of any operator but the town's ("fgc:L6"), or undefined. */
export function railCatalogLine(lineId: unknown, from: Catalog = current): CatalogLine | undefined {
  if (!isRailLineId(lineId)) return undefined;
  const want = lower(lineId);
  const exact = from.byRef.get(want);
  if (exact) return exact;
  return want.startsWith('gencat_bus:') ? from.gencatByCode.get(want.slice('gencat_bus:'.length)) ?? undefined : undefined;
}

/** By lineRef ("fgc:L6"), id ("3") or code ("L3"). Pass `catalog()` to be reactive. */
export function catalogLine(lineId: unknown, from: Catalog = current): CatalogLine | undefined {
  const rail = railCatalogLine(lineId, from);
  if (rail) return rail;
  const raw = lower(lineId);
  const byId = from.byId.get(raw.replace(/^l/, ''));
  const byCode = from.byCode.get(raw);
  const index = Math.min(byId ?? Infinity, byCode ?? Infinity);
  return Number.isFinite(index) ? from.available[index] : undefined;
}

/** The key a line is opened and starred by. */
export const lineRefOf = (line: CatalogLine): string => String(line.lineRef || line.id);

let operators: Operator[] | null = null;

function apply(lines: readonly CatalogLine[] | null): void {
  current = buildCatalog(lines, operators);
  setValue(current);
  applyLineColors(lines ?? EMERGENCY);
  setFooterOperators(current.operators);
}

function readStored<T>(key: string): T[] | null {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(key) || 'null');
    return Array.isArray(parsed) ? (parsed as T[]) : null;
  } catch {
    return null;
  }
}

/** The line whose page the server just sent is known without waiting for the catalogue. */
function withServed(lines: CatalogLine[] | null): readonly CatalogLine[] | null {
  const served = parsePagePath(window.location.pathname)?.kind === 'line' ? servedLine<CatalogLine>() : null;
  const known = lines ?? EMERGENCY;
  if (!served || known.some((l) => l.page === served.page)) return lines;
  // A catalogue kept from before lines had pages: the same line, without its address.
  const ref = lower(lineRefOf(served));
  const at = known.findIndex((l) => lower(lineRefOf(l)) === ref);
  return at < 0 ? [...known, served] : known.map((l, i) => (i === at ? { ...l, page: served.page } : l));
}

/** The catalogue of the last visit, or the town's lines: something to show at once. */
export function restoreCatalog(): void {
  const lines = readStored<CatalogLine>(LINES_KEY);
  operators = readStored<Operator>(OPERATORS_KEY);
  apply(withServed(lines?.length ? lines : null));
  if (lines?.length) setGuess(false);
}

const WAIT_MS = 4000;
const RETRY_MS = [5_000, 15_000, 30_000, 60_000];

/**
 * Resolves false when the server did not answer in time: what was restored stays, for now. The
 * answer is used whenever it comes, and asked for again when it does not; `late` is told.
 */
export async function refreshCatalog(late: () => void = () => {}, wanted: () => boolean = () => true): Promise<boolean> {
  let waiting = true;
  const first = fetchCatalog();
  const known = await Promise.race([first, new Promise<false>((done) => { setTimeout(() => done(false), WAIT_MS); })]);
  waiting = false;
  setGuess(false);
  if (!known) void keepAsking(first, late, wanted);
  return known && !waiting;
}

async function keepAsking(first: Promise<boolean>, late: () => void, wanted: () => boolean): Promise<void> {
  let known = await first;
  for (let tries = 0; !known; tries++) {
    await new Promise((done) => { setTimeout(done, RETRY_MS[Math.min(tries, RETRY_MS.length - 1)]); });
    if (!wanted()) return;
    if (!document.hidden) known = await fetchCatalog();
  }
  if (wanted()) late();
}

async function fetchCatalog(): Promise<boolean> {
  try {
    const json = await fetchLines();
    if (!json?.success || !Array.isArray(json.lines) || !json.lines.length) return false;
    if (Array.isArray(json.operators)) operators = json.operators;
    writePages(json);
    apply(json.lines);
    try {
      localStorage.setItem(LINES_KEY, JSON.stringify(json.lines));
      if (Array.isArray(json.operators)) localStorage.setItem(OPERATORS_KEY, JSON.stringify(json.operators));
    } catch { /* storage full or off: fetched again next time */ }
    return true;
  } catch {
    return false;
  }
}
