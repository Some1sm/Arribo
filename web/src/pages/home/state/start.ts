/** The order in which the page comes to life. */
import { BOOT_LINE_CLASS } from '../../../boot/boot';
import { isRailLineId } from '../../../shared/colors';
import { followSystemTheme } from '../../../shared/settings';
import { catalogLine, refreshCatalog, restoreCatalog } from './catalog';
import { favorites } from './favorites';
import { checkUpstream, startFleet } from './fleet';
import { firstTry, startLine } from './line';
import { followAddress, followLate, routeNow, watchAddress } from './route';
import { initSound } from './sound';

/** The catalogue is as big as all the arrivals need: it lets them go first, for this long at most. */
const CATALOG_WAITS_MS = 4000;
/** On the landing page the map goes first if its code is about to arrive: its pictures take the longest. */
const LIST_WAITS_MS = 100;

/** The timetables of the favourites are kept once everything else is done. */
const KEEP_AFTER_MS = 10000;

const atMost = (ms: number, work: Promise<unknown>) => Promise.race([work, new Promise<void>((done) => { setTimeout(done, ms); })]);

/** `lineCode` loads the line view, `mapCode` the landing page's map. Returns the cleanup. */
export function startHome(lineCode: () => Promise<unknown>, mapCode: () => Promise<unknown>): () => void {
  let alive = true;
  let keeping: ReturnType<typeof setTimeout> | undefined;
  initSound();
  restoreCatalog();
  // A line known from the last visit opens now; another one waits for the catalogue.
  const settled = followAddress(false);
  // Until then the boot script keeps the landing page of a line's address hidden.
  const show = () => document.documentElement.classList.remove(BOOT_LINE_CLASS);
  if (settled) show();
  const stops = [followSystemTheme(), startFleet(), startLine(), watchAddress()];
  const arrivalsFirst = settled && routeNow().line && !isRailLineId(routeNow().line);
  const turn = arrivalsFirst
    ? atMost(CATALOG_WAITS_MS, Promise.allSettled([firstTry, lineCode()]))
    : settled && !routeNow().line ? atMost(LIST_WAITS_MS, mapCode().catch(() => {})) : Promise.resolve();
  void turn.then(() => refreshCatalog(followLate, () => alive)).then(() => {
    if (alive && !settled) followAddress(true);
    show();
    keeping = setTimeout(() => {
      const pages = favorites.lines().map((l) => catalogLine(l.id)?.page).filter((page) => page !== undefined);
      import('../../../shared/stopPages').then((m) => m.keepFavorites(pages, favorites.stops())).catch(() => {});
    }, KEEP_AFTER_MS);
  });
  void checkUpstream();
  return () => {
    alive = false;
    clearTimeout(keeping);
    for (const stop of stops) stop();
  };
}
