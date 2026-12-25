/** From the line's answer to what the map and its legend draw. */
import { type LineData, type LineStop, type LatLon } from '../../../../shared/api/line';
import type { LineOnMap } from '../../../../map/types';

export const SECOND_COLOR = '#38bdf8';

export const showsBoth = (data: LineData, direction: string): boolean => direction === 'both' || data.direction === 'both';

export function lineOnMap(view: { line: string; direction: string; data: LineData }, targetStopId: string | null): LineOnMap {
  const { data, line, direction } = view;
  const both = showsBoth(data, direction);
  const all = data.allDirections;
  const path: LatLon[] = data.coords || data.polyline || all?.[0]?.coords || all?.[0]?.polyline || [];
  const secondaryPath = both ? data.secondaryCoords || all?.[1]?.coords || all?.[1]?.polyline || null : null;
  const secondaryStops: LineStop[] | null = both ? data.secondaryStops || all?.[1]?.stops || null : null;
  return {
    lineId: line,
    direction,
    code: String(data.code || data.id || line),
    color: data.color || '#009485',
    secondaryColor: (both && data.secondaryColor) || SECOND_COLOR,
    stops: data.stops ?? [],
    closedStops: (data.closedStops ?? []).filter((s) => both || !s.dirId || s.dirId === String(data.direction ?? direction)),
    path,
    secondaryStops,
    secondaryPath,
    directions: all ?? [],
    geometry: data.geometryEstimated === undefined
      ? null
      : { estimated: Boolean(data.geometryEstimated), source: String(data.geometrySource || '') },
    targetStopId: targetStopId ?? '',
  };
}
