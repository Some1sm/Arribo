/** What a shared link asked for (a bus, a stop, a search), once the line is on screen. */
import { createEffect } from 'solid-js';
import { stopId, vehicleKey, type LineStop, type Vehicle } from '../../../../shared/api/line';
import { t } from '../../../../shared/i18n/runtime';
import { showToast } from '../../../../shared/ui/toast';
import { inspectStop } from '../../state/dialogs';
import { chooseTarget, lineView, lineViewNow, vehiclesNow } from '../../state/line';
import { withLineMap } from '../../state/lineMap';
import { pending } from '../../state/route';
import { focusVehicle } from '../../state/vehicleActions';
import { takePendingTarget } from './pendingTarget';

/** The map and the cards are given a moment to draw. */
const SETTLE_MS = 400;

const digits = (v: unknown) => String(v ?? '').replace(/\D/g, '');

export function findVehicle(vehicles: readonly Vehicle[], wanted: string): Vehicle | undefined {
  const id = wanted.trim();
  return vehicles.find((v) => vehicleKey(v).trim() === id || (digits(id) !== '' && digits(v.vehicleId) === digits(id)));
}

export function findStop(stops: readonly LineStop[], wanted: string): LineStop | undefined {
  const q = wanted.toLowerCase().trim();
  return stops.find((s) => {
    const name = String(s.name || '').toLowerCase();
    return String(s.id || '').toLowerCase() === q || String(s.code || '').toLowerCase() === q
      || name === q || name.includes(q) || (name !== '' && q.includes(name));
  });
}

function followBus(bus: string): void {
  const found = findVehicle(vehiclesNow(), bus);
  if (!found) {
    showToast(t('app.focusBusNotFound', { id: bus }));
    return;
  }
  const id = vehicleKey(found);
  focusVehicle({ vehicleId: id, coords: { lat: found.lat, lon: found.lon } });
  showToast(t('app.focusBusLive', { id, line: lineViewNow()?.data.code || t('timeline.lineFallback') }));
}

function followStop(wanted: string): void {
  const stop = findStop(lineViewNow()?.stops ?? [], wanted);
  const id = stop ? stopId(stop) : wanted;
  chooseTarget(id);
  if (stop?.lat && stop.lon) {
    withLineMap((map) => map.focusStop(stop.lat, stop.lon));
    inspectStop({ id, name: stop.name });
  }
  document.querySelector(`.schematic-stop-block [data-stop-id="${CSS.escape(id)}"]`)?.scrollIntoView({ behavior: 'smooth', block: 'center' });
}

function search(query: string): void {
  const input = document.getElementById('stop-search-input') as HTMLInputElement | null;
  if (!input) return;
  input.value = query;
  input.dispatchEvent(new Event('input', { bubbles: true }));
}

export function usePendingFocus(): void {
  const timers = new Set<ReturnType<typeof setTimeout>>();
  const later = (task: () => void) => {
    const timer = setTimeout(() => {
      timers.delete(timer);
      task();
    }, SETTLE_MS);
    timers.add(timer);
  };
  createEffect(lineView, (view) => {
    if (!view) return;
    const target = takePendingTarget();
    if (target) chooseTarget(target);
    const { bus, stop, query } = pending;
    delete pending.bus;
    delete pending.stop;
    delete pending.query;
    if (bus) later(() => followBus(bus));
    if (stop) later(() => followStop(stop));
    if (query) later(() => search(query));
  });
}
