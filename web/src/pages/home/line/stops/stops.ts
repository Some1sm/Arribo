/** How the stop lists read the stops of a line. Pure, apart from the translated fallbacks. */
import type { LineData, LineStop } from '../../../../shared/api/line';
import { resolveDirection } from '../../../../shared/format';
import { t } from '../../../../shared/i18n/runtime';

export interface StopGroup {
  dirId: string;
  name: string;
  stops: readonly LineStop[];
}

/** The id in the lists' markup: the town's own stop number first. */
export const rowId = (stop: LineStop): string => String(stop.mouteStopId || stop.id || stop.code);

export const isTargetStop = (stop: LineStop, target: string | null): boolean =>
  Boolean(target) && (rowId(stop) === target || String(stop.id) === target);

/** The two directions of a line shown as "both", or null when one is selected. */
export function bothDirections(data: LineData, direction: string, ids: { primaryDirId?: string; secondaryDirId?: string } = {}): StopGroup[] | null {
  const dirs = resolveDirection<LineStop>(
    {
      ...(data.direction !== undefined && { direction: data.direction }),
      ...(typeof data['directionName'] === 'string' && { directionName: data['directionName'] }),
      stops: data.stops ?? [],
      secondaryStops: data.secondaryStops ?? [],
      allDirections: (data.allDirections ?? []).map((d, i) => ({
        dirId: String(d.dirId ?? (d as { id?: string }).id ?? i),
        name: d.name || t('app.dirN', { id: d.dirId ?? i }),
        stops: d.stops ?? [],
      })),
    },
    direction,
    ids,
  );
  return dirs && dirs.length > 1 ? dirs : null;
}

export interface Hub {
  icon: string;
  label: string;
}

/** The transfers the diagram calls out. */
export function hubAt(stop: LineStop): Hub | null {
  const name = (stop.name || '').toLowerCase();
  const code = String(stop.code || stop.id || '');
  if (name.includes('rodalies') || code === '1016' || code === '1015') return { icon: '🚆', label: 'Rodalies Renfe R1/RG1' };
  if (name.includes('tereses') || code === '1060') return { icon: '🏛️', label: t('timeline.hubCentre') };
  if (name.includes('mataró parc') || name.includes('mataro parc')) return { icon: '🛍️', label: 'Mataró Parc Comercial' };
  if (name.includes("estació d'autobusos") || name.includes("estacio d'autobusos")) return { icon: '🚌', label: t('timeline.hubBusStation') };
  return null;
}

/** The search of the diagram looks at the name, the stop number and the zone. */
export function matchesInSchematic(stop: LineStop, query: string): boolean {
  return [stop.name, `#${stop.code || rowId(stop)}`, stop.zone, rowId(stop)].some((v) => String(v ?? '').toLowerCase().includes(query));
}

export function restriction(stop: LineStop): 'alight' | 'board' | null {
  return stop['alightOnly'] ? 'alight' : stop['boardOnly'] ? 'board' : null;
}

/** The search of the list looks at everything a row says. */
export function listRowText(stop: LineStop, position: number, target: boolean): string {
  const limit = restriction(stop);
  return [
    `#${position}`,
    stop.name,
    target ? '⭐' : '',
    stop.isCancelled ? t(stop['divertedBy'] ? 'stops.diverted' : 'stops.outOfService') : '',
    limit ? t(limit === 'alight' ? 'stop.alightOnly' : 'stop.boardOnly') : '',
    stop.zone || t('stop.fallbackName'),
    stop.code ? `• ${t('stops.code', { code: stop.code })}` : '',
  ].join(' ').toLowerCase();
}
