/** The order in which the page comes to life. */
import { BOOT_LINE_CLASS } from '../../../boot/boot';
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
  // Until then the boot script keeps the landing page of a line's address hidden.
  const show = () => document.documentElement.classList.remove(BOOT_LINE_CLASS);
  if (settled) show();
  const stops = [followSystemTheme(), startFleet(), startLine(), watchAddress()];
  void refreshCatalog().then(() => {
    if (alive && !settled) followAddress(true);
    show();
  });
  void checkUpstream();
  return () => {
    alive = false;
    for (const stop of stops) stop();
  };
}
