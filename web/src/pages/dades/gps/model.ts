/** The words and figures of the signal-loss map. */
import type { GapCell, GapPasses, GpsGaps } from '../../../shared/api/gaps';
import { locale, t } from '../../../shared/i18n/runtime';
import { codeOf } from '../common/colors';
import { isRailAgency } from './controller';

export function gapDuration(sec: unknown): string {
  if (typeof sec !== 'number' || !Number.isFinite(sec)) return '--';
  const whole = Math.max(0, Math.round(sec));
  if (whole < 60) return `${whole} s`;
  const m = Math.floor(whole / 60);
  const s = whole % 60;
  return s ? `${m} min ${s} s` : `${m} min`;
}

export function vehicleWord(n: number, stopMode: boolean, rail: boolean): string {
  if (stopMode) return n === 1 ? t('dades.gpsStopTripOne') : t('dades.gpsStopTripMany');
  if (rail) return n === 1 ? t('dades.gpsTrainOne') : t('dades.gpsTrainMany');
  return n === 1 ? t('dades.gpsBusOne') : t('dades.gpsBusMany');
}

/** Metres between where the signal went and where it came back. */
export function regainMetres(cell: GapCell): number | null {
  const { lat, lon, regainedLat, regainedLon } = cell;
  if (![lat, lon, regainedLat, regainedLon].every((v) => Number.isFinite(v))) return null;
  const rad = Math.PI / 180;
  const a = Math.sin(((regainedLat! - lat) * rad) / 2) ** 2
    + Math.cos(lat * rad) * Math.cos(regainedLat! * rad) * Math.sin(((regainedLon! - lon) * rad) / 2) ** 2;
  return Math.round(2 * 6371000 * Math.asin(Math.min(1, Math.sqrt(a))));
}

export function lastSeen(value: unknown): string {
  const ms = typeof value === 'number' ? value : Date.parse(String(value ?? ''));
  return Number.isFinite(ms) && ms > 0
    ? new Date(ms).toLocaleString(locale(), { timeZone: 'Europe/Madrid', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
    : '—';
}

export interface Figure {
  label: string;
  value: string;
  note: string;
}

const periodOf = (data: GpsGaps) => (data.days === 1 ? t('dades.gpsPeriod24h') : t('dades.gpsPeriodLastDays', { n: data.days ?? 1 }));
const repeats = (data: GpsGaps) => (data.cells ?? []).filter((c) => c.recurrent).length;

/** How many losses, how long they last and how many happen where it keeps happening. */
export function figures(data: GpsGaps, agency: string): Figure[] {
  const stopMode = data.signalMode === 'stop';
  const totals = data.totals ?? {};
  const spots = data.cells?.length ?? 0;
  const vehicles = totals.vehicles ?? 0;
  const word = vehicleWord(vehicles, stopMode, isRailAgency(data.agency || agency));
  const picked = data.vehicleId ? data.buses?.find((b) => b.vehicleId === data.vehicleId) : undefined;
  const repeated = repeats(data);
  const third = data.vehicleId
    // One bus: repeating needs two of them, so say in how many places instead.
    ? { label: t('dades.gpsFigSpots'), value: String(spots), note: picked ? t('dades.gpsFigShared', { pct: picked.sharedPct ?? 0 }) : '' }
    : {
      label: t('dades.gpsFigRepeat'),
      value: `${repeated ? totals.recurrentShare ?? 0 : 0}%`,
      note: !repeated ? t('dades.gpsFigNoRepeat') : t(repeated === 1 ? 'dades.gpsFigRepeatOne' : 'dades.gpsFigRepeatMany', { n: repeated }),
    };
  return [
    {
      label: t(stopMode ? 'dades.gpsFigLossesStop' : 'dades.gpsFigLosses'),
      value: String(totals.mapped ?? 0),
      note: data.vehicleId ? t('dades.gpsFigIn', { period: periodOf(data) }) : t('dades.gpsFigWho', { n: vehicles, word, period: periodOf(data) }),
    },
    { label: t('dades.gpsFigMedian'), value: gapDuration(totals.medianGapSec), note: t('dades.gpsFigMedianNote') },
    third,
  ];
}

export function emptyText(data: GpsGaps): string {
  const at = { onLine: data.lineCode ? t('dades.gpsOnLine', { line: codeOf(data.lineCode, data.agency) }) : '', period: periodOf(data) };
  return t(data.signalMode === 'stop' ? 'dades.gpsStopEmpty' : 'dades.gpsEmptySummary', at);
}

/** The losses left out of the figures, and the buses hidden from the map. */
export function notCounted(data: GpsGaps): string {
  const { atTerminal, feedWide } = data.totals ?? {};
  const left: string[] = [];
  if (atTerminal) left.push(t('dades.gpsExcludedTerminal', { n: atTerminal }));
  if (feedWide) left.push(t('dades.gpsExcludedFeed', { n: feedWide }));
  const hidden = data.hidden ?? [];
  return [
    left.length ? t('dades.gpsExcludedText', { items: left.join(t('dades.gpsExcludedJoin')) }) : '',
    hidden.length ? t('dades.gpsHiddenNote', { n: hidden.length, word: vehicleWord(hidden.length, false, false), ids: hidden.join(', ') }) : '',
  ].filter(Boolean).join(' ');
}

/**
 * One-off losses are everywhere and bury the spots where it keeps happening: unless the reader
 * says otherwise they stay off the map as soon as there are a few of those.
 */
export function singlesByDefault(data: GpsGaps): boolean {
  return Boolean(data.vehicleId) || repeats(data) < 3;
}

/** What the passes past a spot say about it: the place, or the buses that lost it. */
export function passesVerdict(data: GapPasses): string {
  const totals = data.totals!;
  const passes = totals.lost + totals.gpsPasses;
  if (passes < 8) return t('dades.gpsVerdictFew');
  if (totals.lost / passes >= 0.5 && totals.lossBuses >= 2) return t('dades.gpsVerdictPlace');
  if (totals.lost / passes > 0.25 || totals.cleanBuses < 3) return t('dades.gpsVerdictMixed');
  const repeat = data.buses.find((b) => b.lost >= 2 && b.lost / (b.lost + b.gpsPasses) >= 0.5);
  return t('dades.gpsVerdictCleanHead', { ok: totals.gpsPasses, total: passes })
    + (repeat
      ? t('dades.gpsVerdictBusEquip', { id: repeat.vehicleId, lost: repeat.lost, total: repeat.lost + repeat.gpsPasses })
      : t('dades.gpsVerdictSingle'));
}
