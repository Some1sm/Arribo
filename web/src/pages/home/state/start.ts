/** The order in which the page comes to life. */
import { followSystemTheme } from '../../../shared/settings';
import { refreshCatalog, restoreCatalog } from './catalog';
import { checkUpstream, startFleet } from './fleet';
import { startLine } from './line';
import { followAddress, watchAddress } from './route';
import { initSound } from './sound';

/** Returns the cleanup. */
export function startHome(): () => void {
  let alive = true;
  initSound();
  restoreCatalog();
  // A line known from the last visit opens now; another one waits for the catalogue.
  const settled = followAddress(false);
  const stops = [followSystemTheme(), startFleet(), startLine(), watchAddress()];
  void refreshCatalog().then(() => {
    if (alive && !settled) followAddress(true);
  });
  void checkUpstream();
  return () => {
    alive = false;
    for (const stop of stops) stop();
  };
}
