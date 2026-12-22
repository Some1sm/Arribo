/** Opening a stop somebody picked: its line, the stop as the target, and its departures. */
import { parseCoordPair } from '../../../shared/coords';
import { inspectStop } from '../state/dialogs';
import { chooseTarget } from '../state/line';
import { withLineMap } from '../state/lineMap';
import { openLine } from '../state/route';

export interface PickedStop {
  lineId: string;
  stopId: string | undefined;
  stopName: string | undefined;
  lat?: unknown;
  lon?: unknown;
}

export function openStop(picked: PickedStop): void {
  openLine(picked.lineId);
  const { stopId } = picked;
  if (!stopId) return;
  chooseTarget(stopId);
  const at = parseCoordPair(picked.lat, picked.lon);
  if (at) withLineMap((map) => map.focusStop(at.lat, at.lon, stopId));
  inspectStop({ id: stopId, name: picked.stopName });
}

/** A starred or nearby stop: a train line opens its line, a town stop only its departures. */
export function openStopCard(stopId: string, stopName: string | undefined, lineId: string | undefined): void {
  if (lineId?.includes(':')) openStop({ lineId, stopId, stopName });
  else inspectStop({ id: stopId, name: stopName });
}
