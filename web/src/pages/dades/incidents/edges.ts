/** The words of one unusual case, shared by its table row and by the copied table. */
import type { EdgeCase } from '../../../shared/api/gaps';
import { locale, t } from '../../../shared/i18n/runtime';
import { tk } from '../common/text';

export const EDGE_KINDS: Record<string, [string, string]> = {
  relink: ['ecRelink', 'ecRelinkDesc'],
  deadhead_return: ['invDeadheadTitle', 'ecDeadheadDesc'],
  delay_jump: ['ecJump', 'ecJumpDesc'],
  backward_leg: ['ecBackward', 'ecBackwardDesc'],
  trip_change: ['ecTripChange', 'ecTripChangeDesc'],
};

export const kindLabel = (kind: string): string => (EDGE_KINDS[kind] ? tk(`dades.${EDGE_KINDS[kind][0]}`) : kind);
export const kindTip = (kind: string): string => (EDGE_KINDS[kind] ? tk(`dades.${EDGE_KINDS[kind][1]}`) : '');

export function stamp(ts: number | undefined): string {
  if (!ts || !Number.isFinite(ts)) return '';
  return new Date(ts)
    .toLocaleString(locale(), { timeZone: 'Europe/Madrid', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
    .replace(',', '');
}

export function delayChange(c: EdgeCase): string {
  if (c.delayBefore === null) return '—';
  const sign = (v: number) => (v >= 0 ? `+${v}` : String(v));
  if (c.delayAfter === null || c.delayAfter === c.delayBefore) return `${sign(c.delayBefore)} min`;
  return `${sign(c.delayBefore)} → ${c.delayAfter > 0 ? `+${c.delayAfter}` : c.delayAfter} min`;
}

function detailOf(c: EdgeCase): string {
  const d = c.detail ?? {};
  const v = (n: number | undefined) => n ?? 0;
  if (c.kind === 'relink') return t('dades.ecDetRelink', { samples: v(d.samples), stops: v(d.stops) });
  if (c.kind === 'deadhead_return') return t('dades.ecDetDeadhead', { ret: v(d.returnMinutes), opp: v(d.oppositeTripMinutes), records: v(d.records) });
  if (c.kind === 'delay_jump') return t('dades.ecDetJump', { elapsed: v(d.elapsedMins), samples: v(d.samples) });
  if (c.kind === 'backward_leg') return t('dades.ecDetBackward', { steps: v(d.stepsBack), visits: v(d.visits) });
  if (c.kind === 'trip_change') return t('dades.ecDetTripChange', { mins: v(d.silentMinutes) });
  return '';
}

function gpsOf(c: EdgeCase, hours: number): string {
  if ((c.gpsPoints ?? 0) > 0) return t('dades.ecGpsPoints', { n: c.gpsPoints! });
  return c.gpsExpired ? t('dades.ecGpsExpired', { h: hours }) : t('dades.ecGpsNone');
}

function signalOf(c: EdgeCase): string {
  if (c.signal === 'lost') return t('dades.ecSigLost', { sec: c.signalGapSec ?? 0 });
  if (c.signal === 'feed_stalled') return t('dades.ecSigStalled');
  if (c.signal === 'terminal') return t('dades.ecSigTerminal');
  if (c.signal === 'kept') return t('dades.ecSigKept');
  return t('dades.dhFleetLineNoData');
}

export function edgeRow(c: EdgeCase, hours: number) {
  return {
    kind: kindLabel(c.kind),
    from: stamp(c.fromTs),
    to: stamp(c.toTs),
    delay: delayChange(c),
    detail: detailOf(c),
    gps: gpsOf(c, hours),
    signal: signalOf(c),
  };
}
