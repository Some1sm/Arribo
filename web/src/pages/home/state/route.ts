/**
 * What the page shows, kept in the address: nothing (the landing page) or a line (`#l3`,
 * `#lfgc:L6`, `?line=3`), with an optional bus, stop, direction or search to go to.
 *
 * Signals update after the current task: event handlers and async code read `routeNow()`.
 */
import { createSignal } from 'solid-js';
import { FIRST_DIRECTION, HOME_WORDS, LINE_PARAMS } from '../../../shared/address';
import { isRailLineId } from '../../../shared/colors';
import { catalogNow, catalogLine, railCatalogLine } from './catalog';

export interface Route {
  line: string | null;
  /** '0', '1' or 'both'. Kept from line to line when the address names no direction. */
  direction: string;
  /** Nobody chose the direction: the line view may move to the only one with vehicles. */
  autoDirection: boolean;
  /** Grows on every navigation, also to the line already open. */
  visit: number;
}

/** From a shared link; the line view takes each one once. */
export interface PendingFocus {
  bus?: string | undefined;
  stop?: string | undefined;
  query?: string | undefined;
}

let current: Route = { line: null, direction: FIRST_DIRECTION, autoDirection: false, visit: 0 };
const [value, setValue] = createSignal<Route>(current);
const [missing, setMissing] = createSignal<string | null>(null);

/** Reactive. */
export const route = value;
export const activeLine = () => value().line;
export const direction = () => value().direction;
export const routeNow = (): Route => current;
/** Mutable on purpose: whoever handles an entry deletes it. */
export const pending: PendingFocus = {};

/** The id of a line the address names and nobody knows: the "line not found" dialog. */
export const lineNotFound = missing;

function go(next: Partial<Route>): void {
  current = { ...current, ...next, visit: current.visit + 1 };
  setValue(current);
}

/** The address already followed: one move of the history fires both popstate and hashchange. */
let followed = '';

/** Reads the address and the pending focus. Null for the landing page. */
export function parseAddress(hash: string, search: string): { line: string | null; direction: string | undefined; focus: PendingFocus } {
  const raw = hash.replace(/^#/, '').trim();
  const sep = raw.includes('?') ? '?' : raw.includes('&') ? '&' : '';
  const [name = '', ...rest] = sep ? raw.split(sep) : [raw];
  const params = new URLSearchParams(rest.join('&') || search.replace(/^\?/, ''));
  const first = (...names: string[]) => {
    for (const n of names) {
      const found = params.get(n);
      if (found) return found.trim();
    }
    return undefined;
  };
  const focus: PendingFocus = {
    bus: first('bus', 'vehicle', 'vehicleId'),
    stop: first('stop', 'stopId'),
    query: first('q', 'cerca'),
  };
  return { line: resolveLine((decoded(name) || first(...LINE_PARAMS) || '').toLowerCase().trim()), direction: first('dir', 'direction'), focus };
}

/** The line's name in the hash: links encode it, and the browser encodes spaces and accents. */
function decoded(name: string): string {
  try {
    return decodeURIComponent(name);
  } catch {
    return name;
  }
}

function resolveLine(hash: string): string | null {
  if (HOME_WORDS.has(hash)) return null;
  const digits = /^mataro-?l?(\d+)/.exec(hash) ?? /^l?(\d+)$/.exec(hash);
  if (digits?.[1]) return digits[1];
  const clean = hash.replace(/^line-/, '').replace(/^linia-/, '').replace(/^l(?=[a-z0-9])/, '');
  if (isRailLineId(clean)) return railCatalogLine(clean)?.lineRef || clean;
  const match = catalogNow().available.find((l) => {
    const id = String(l.id).toLowerCase();
    const code = String(l.code).toLowerCase();
    return id === hash || code === hash || code === clean || id === clean || id.includes(`_${clean}`);
  });
  return match ? String(match.id) : hash;
}

function exists(line: string): boolean {
  const rail = railCatalogLine(line);
  return rail ? Boolean(rail.openable) : catalogLine(line) !== undefined;
}

/**
 * Follows the address. `catalogueReady` false: only a line that is already known opens, and
 * the answer says whether the address is settled; ask again when the catalogue has arrived.
 */
export function followAddress(catalogueReady: boolean): boolean {
  followed = window.location.href;
  const { line, direction: dir, focus } = parseAddress(window.location.hash, window.location.search);
  if (line && !exists(line)) {
    if (!catalogueReady) return false;
    setMissing(line);
    go({ line: null });
    return true;
  }
  for (const [key, wanted] of Object.entries(focus)) {
    if (wanted) pending[key as keyof PendingFocus] = wanted;
  }
  go({ line, direction: dir ?? current.direction, autoDirection: false });
  return true;
}

/** Opens a line by lineRef, id or code. Without a direction, its first one. */
export function openLine(lineId: string, dir: string | null = null): void {
  const line = String(lineId);
  const known = catalogLine(line);
  go({ line, direction: String(dir ?? known?.directions?.[0]?.dirId ?? '0'), autoDirection: dir === null });
  const hash = `#l${line}`;
  if (window.location.hash !== hash) window.history.pushState(null, '', hash);
  followed = window.location.href;
}

export function setDirection(dir: string): void {
  if (!dir || dir === current.direction) return;
  current = { ...current, direction: String(dir), autoDirection: false };
  setValue(current);
}

/** Back to the landing page; its map section scrolls to the top (a new `visit`). */
export function goHome(): void {
  setMissing(null);
  if (window.location.hash) window.history.pushState(null, '', window.location.pathname);
  followed = window.location.href;
  go({ line: null });
}

/** Leaves the "line not found" dialog: the wrong address goes away. */
export function dismissLineNotFound(): void {
  setMissing(null);
  window.history.replaceState(null, '', window.location.pathname);
}

/** Back and forward. Returns the cleanup. */
export function watchAddress(): () => void {
  const follow = () => {
    if (window.location.href !== followed) followAddress(true);
  };
  window.addEventListener('hashchange', follow);
  window.addEventListener('popstate', follow);
  return () => {
    window.removeEventListener('hashchange', follow);
    window.removeEventListener('popstate', follow);
  };
}
