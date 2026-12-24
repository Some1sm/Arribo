/** What can be done with one vehicle of the open line: find it on the map, share it. */
import { LatestRequest } from '../../../shared/api/client';
import { stopId as idOfStop, vehicleKey, type Vehicle } from '../../../shared/api/line';
import { copyTextWithFeedback } from '../../../shared/clipboard';
import { t } from '../../../shared/i18n/runtime';
import { prefersReducedMotion } from '../../../shared/settings';
import { showToast } from '../../../shared/ui/toast';
import { busNumber } from '../../../shared/vehicles';
import type { LineMap } from '../../../map/types';
import { isPhoneLine } from '../line/layout/metrics';
import { resolveVehicle, type StopContext } from '../line/panel/resolve';
import { closeStop } from './dialogs';
import { lineViewNow, selectVehicle, selectedVehicle, vehiclesNow } from './line';
import { withLineMap } from './lineMap';
import { activeLine, routeNow } from './route';

const trail = new LatestRequest();

export interface VehicleTarget extends StopContext {
  vehicleId?: string | null | undefined;
  coords?: { lat: number; lon: number } | null | undefined;
}

/** The map stays fixed behind the page: on a phone a page scrolled down lies over all of it. */
export function scrollToMap(): void {
  if (isPhoneLine()) window.scrollTo({ top: 0, behavior: prefersReducedMotion() ? 'auto' : 'smooth' });
}

/**
 * Shows a vehicle on the line map with its trail. Give the id, the position, or the stop it is
 * coming to; with nothing at all the first vehicle of the line.
 */
export function focusVehicle(target: VehicleTarget): void {
  const vehicles = vehiclesNow();
  const view = lineViewNow();
  let id = target.vehicleId || '';
  let coords = target.coords ?? null;
  let found = view ? resolveVehicle({ vehicleId: id, busCoords: coords }, target, vehicles, view.stops) : null;
  if (!found && !id && !coords) found = vehicles[0] ?? null;
  if (found) {
    id = vehicleKey(found);
    coords = { lat: found.lat, lon: found.lon };
  }
  closeStop();
  if (!id && !coords) {
    const stop = target.stopId ? view?.stops.find((s) => idOfStop(s) === String(target.stopId)) : null;
    withLineMap((map) => {
      if (stop?.lat && stop.lon) map.focusStop(stop.lat, stop.lon, idOfStop(stop));
      else if (!target.stopId) map.fitRoute();
    });
    scrollToMap();
    return;
  }
  select(id, id, { pan: true, at: coords });
  scrollToMap();
}

/** A vehicle chosen on the map or in the vehicle panel. */
export function pickVehicle(vehicle: Vehicle, options?: { pan?: boolean }): void {
  select(String(vehicle.tripId || vehicle.vehicleId || ''), vehicleKey(vehicle), options);
}

/** The trail on the map is always the chosen vehicle's: the one of the vehicle before goes away. */
function select(selected: string, trailId: string, options?: Parameters<LineMap['selectVehicle']>[1]): void {
  const again = selected === selectedVehicle();
  trail.cancel();
  selectVehicle(selected || null);
  withLineMap((map) => {
    if (!again) map.clearTrail();
    map.selectVehicle(selected || null, options);
  });
  if (trailId) void showTrail(selected, trailId);
}

async function showTrail(selected: string, id: string): Promise<void> {
  const line = routeNow().line;
  try {
    const res = await trail.json<{ success?: boolean; trail?: Array<{ lat: number; lon: number }> }>(`/api/vehicle/${encodeURIComponent(id)}/trail`);
    const points = res.trail;
    // Another vehicle or line was chosen meanwhile.
    if (routeNow().line !== line || (selectedVehicle() ?? selected) !== selected) return;
    if (res.success && points && points.length > 1) {
      const color = lineViewNow()?.data.color || '#38bdf8';
      withLineMap((map) => map.showTrail(points, color));
    }
  } catch { /* the trail is an extra */ }
}

export function cancelTrail(): void {
  trail.cancel();
}

/** The link that opens this line and follows this vehicle. */
export function shareVehicle(vehicleId: string, lineHint?: string): void {
  if (!vehicleId) return;
  const hint = String(lineHint ?? '').trim();
  const line = String(routeNow().line ?? activeLine() ?? '').trim() || (/^l\d+$/i.test(hint) ? hint.slice(1) : hint);
  const code = lineViewNow()?.data.code || (/^\d+$/.test(line) ? `L${line}` : line);
  const id = busNumber({ vehicleId });
  const url = `${window.location.origin}${window.location.pathname}${line ? `#l${line}?bus=${encodeURIComponent(vehicleId)}` : ''}`;
  const copy = (done: string) =>
    void copyTextWithFeedback(url, null, { promptLabel: t('app.sharePrompt'), onSuccess: () => showToast(done) });
  if (typeof navigator.share === 'function' && /mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
    const title = `Arribo! — Bus${id ? ` #${id}` : ''}${code ? ` (${code})` : ''}`;
    navigator.share({ title, text: id ? t('app.shareText', { id, line: code }) : t('app.shareTextNoId', { line: code }), url })
      .then(() => showToast(t('app.shareDone')))
      .catch((err: unknown) => {
        if ((err as Error).name !== 'AbortError') copy(id ? t('app.shareCopiedBus', { id }) : t('app.shareCopied'));
      });
  } else {
    copy(t('app.shareCopied'));
  }
}
