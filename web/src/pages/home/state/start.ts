/** The order in which the page comes to life. */
import { BOOT_LINE_CLASS } from '../../../boot/boot';
import { isRailLineId } from '../../../shared/colors';
import { followSystemTheme } from '../../../shared/settings';
import { refreshCatalog, restoreCatalog } from './catalog';
import { checkUpstream, startFleet } from './fleet';
import { firstTry, startLine } from './line';
import { followAddress, routeNow, watchAddress } from './route';
import { initSound } from './sound';

/** The catalogue is as big as all the arrivals need: it lets them go first, for this long at most. */
const CATALOG_WAITS_MS = 4000;

/** `lineCode` loads the line view. Returns the cleanup. */
export function startHome(lineCode: () => Promise<unknown>): () => void {
  let alive = true;
  initSound();
  restoreCatalog();
  // A line known from the last visit opens now; another one waits for the catalogue.
  const settled = followAddress(false);
  // Until then the boot script keeps the landing page of a line's address hidden.
  const show = () => document.documentElement.classList.remove(BOOT_LINE_CLASS);
  if (settled) show();
  const stops = [followSystemTheme(), startFleet(), startLine(), watchAddress()];
  const arrivalsFirst = settled && routeNow().line && !isRailLineId(routeNow().line);
  const turn: Promise<unknown> = arrivalsFirst
    ? Promise.race([Promise.allSettled([firstTry, lineCode()]), new Promise<void>((done) => { setTimeout(done, CATALOG_WAITS_MS); })])
    : Promise.resolve();
  void turn.then(refreshCatalog).then(() => {
    if (alive && !settled) followAddress(true);
    show();
  });
  void checkUpstream();
  return () => {
    alive = false;
    for (const stop of stops) stop();
  };
}
