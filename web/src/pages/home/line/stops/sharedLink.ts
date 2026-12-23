/**
 * The bus, stop or search a shared link asks for (and the stop a connection was picked at),
 * taken once, when the line has loaded.
 */
import { stopId, vehicleKey, type LineStop, type Vehicle } from '../../../../shared/api/line';
import { t } from '../../../../shared/i18n/runtime';
import { showToast } from '../../../../shared/ui/toast';
import { inspectStop } from '../../state/dialogs';
import { chooseTarget, vehiclesNow, type LineView } from '../../state/line';
import { withLineMap } from '../../state/lineMap';
import { pending } from '../../state/route';
import { focusVehicle } from '../../state/vehicleActions';
import { takePendingTarget } from '../panel/pendingTarget';
import { lineLabel } from '../../../../shared/lineCode';

/** The map and the diagram draw the loaded line first. */
const DELAY_MS = 400;
const HIGHLIGHT_MS = 6000;

/** Marks the chips of one vehicle for a few seconds. */
export function highlightVehicle(vehicleId: string): void {
  if (!vehicleId) return;
  const chips = [...document.querySelectorAll<HTMLElement>('.schematic-bus-chip')].filter((c) => c.dataset['vehicleId'] === vehicleId);
  if (!chips.length) return;
  for (const chip of chips) {
    chip.classList.add('spotlight-active');
    chip.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' });
  }
  setTimeout(() => {
    for (const chip of chips) chip.classList.remove('spotlight-active');
  }, HIGHLIGHT_MS);
}

const digits = (value: unknown) => String(value ?? '').replace(/\D/g, '');

export function findVehicle(vehicles: readonly Vehicle[], wanted: string): Vehicle | undefined {
  const id = wanted.trim();
  return vehicles.find((v) => vehicleKey(v).trim() === id || (digits(id) !== '' && digits(v.vehicleId) === digits(id)));
}

export function findStop(stops: readonly LineStop[], wanted: string): LineStop | undefined {
  const query = wanted.toLowerCase().trim();
  return stops.find((s) => {
    const name = String(s.name || '').toLowerCase();
    return String(s.id || '').toLowerCase() === query || String(s.code || '').toLowerCase() === query
      || name === query || name.includes(query) || (name !== '' && query.includes(name));
  });
}

function focusBus(wanted: string, view: LineView): void {
  const found = findVehicle(vehiclesNow(), wanted);
  if (!found) return showToast(t('app.focusBusNotFound', { id: wanted }));
  const id = vehicleKey(found);
  focusVehicle({ vehicleId: id, coords: { lat: found.lat, lon: found.lon } });
  highlightVehicle(id);
  showToast(t('app.focusBusLive', { id, line: lineLabel(view.data) || t('timeline.lineFallback') }));
}

function focusStop(wanted: string, view: LineView): void {
  const stop = findStop(view.stops, wanted);
  const id = stop ? stopId(stop) : wanted;
  chooseTarget(id);
  if (stop?.lat && stop.lon) {
    withLineMap((map) => map.focusStop(stop.lat, stop.lon, id));
    inspectStop({ id, name: stop.name });
  }
  const row = [...document.querySelectorAll<HTMLElement>('.schematic-station-item')].find((n) => n.dataset['stopId'] === id);
  row?.scrollIntoView?.({ behavior: 'smooth', block: 'center' });
}

/** Returns a function that takes what is pending, and `dispose`. */
export function sharedLinkTaker(search: (query: string) => void) {
  const timers = new Set<ReturnType<typeof setTimeout>>();
  const later = (task: () => void) => {
    const timer = setTimeout(() => {
      timers.delete(timer);
      task();
    }, DELAY_MS);
    timers.add(timer);
  };
  return {
    take(view: LineView): void {
      const target = takePendingTarget();
      if (target) chooseTarget(target);
      const { bus, stop, query } = pending;
      delete pending.bus;
      delete pending.stop;
      delete pending.query;
      if (bus) later(() => focusBus(bus, view));
      if (stop) later(() => focusStop(stop, view));
      if (query) search(query);
    },
    dispose(): void {
      for (const timer of timers) clearTimeout(timer);
      timers.clear();
    },
  };
}
