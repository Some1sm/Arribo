/** What the incident figures and rows mean, apart from how they are drawn. */
import type { Incident, IncidentsResponse } from '../../../shared/api/gaps';

export type Summary = NonNullable<IncidentsResponse['summary']>;

const finite = (value: unknown): number | null => (typeof value === 'number' && Number.isFinite(value) ? value : null);

/** The two maxima: the commercial one is the ranking's, the investigation tier is never shown as it. */
export function maxima(summary: Summary) {
  const trueMax = finite(summary.maxDelayMins);
  const commercialMax = finite(summary.maxCommercialDelayMins);
  const fromInvestigation =
    summary.maxDelayIsFromInvestigationTier === true || (commercialMax === null && trueMax !== null && trueMax >= 25);
  return { trueMax, commercialMax, fromInvestigation };
}

export type AnomalyKind = 'startup' | 'relink' | 'maintenance';

export function anomalyKind(type: string | undefined): AnomalyKind {
  if (type === 'startup_sae') return 'startup';
  return type === 'trip_relink' || type === 'deadhead_return' || type === 'delay_jump' || type === 'backward_leg' ? 'relink' : 'maintenance';
}

/** The vehicle number without the fleet prefix; '' when the record carries none. */
export function busNumber(vehicleId: string | undefined): string {
  if (!vehicleId || vehicleId === 'bus') return '';
  return vehicleId.replace(/^mataro_\w+_/, '').replace(/^c10_\w+_/, '').replace(/^AMB-/, '');
}

/** The home page at this line and stop. */
export function stopHref(line: unknown, stop: unknown): string {
  const code = String(line ?? '');
  const params = new URLSearchParams({ line: code, stop: String(stop ?? '') });
  return `/?${params}#l${code.toLowerCase().replace(/^l/, '')}`;
}

export const rankOf = (incident: Incident, index: number): number => incident.rank || index + 1;
