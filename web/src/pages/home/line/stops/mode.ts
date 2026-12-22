/**
 * The three tabs of the stops card, and the one layout fact they share with the timetable
 * card: on a tablet-wide map (`.expanded-width`) the timetable moves into the third tab.
 */
import { createSignal } from 'solid-js';

export type StopsMode = 'schematic' | 'list' | 'schedule';

const [mode, setMode] = createSignal<StopsMode>('schematic');
const [expanded, setExpanded] = createSignal(false);
export const stopsMode = mode;
export const mapExpanded = expanded;
export const setStopsMode = (next: StopsMode): void => { setMode(next); };

/** The map's size button only toggles a class on the grid. Returns the cleanup. */
export function watchMapExpanded(): () => void {
  const grid = document.getElementById('view-explorer-grid');
  const read = () => {
    const now = Boolean(grid?.classList.contains('expanded-width'));
    setExpanded(now);
    if (!now) setMode((m) => (m === 'schedule' ? 'schematic' : m));
  };
  read();
  if (!grid) return () => {};
  const observer = new MutationObserver(read);
  observer.observe(grid, { attributes: true, attributeFilter: ['class'] });
  return () => observer.disconnect();
}
