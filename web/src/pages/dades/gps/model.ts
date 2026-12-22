/** The words and figures of the signal-loss map. */
import type { GapCell, GapPasses, GpsGaps } from '../../../shared/api/gaps';
import { locale, t } from '../../../shared/i18n/runtime';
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

/** The sentence over the map, with the `<strong>` marks Rich draws. */
export function summaryText(data: GpsGaps, agency: string, shown: number, min: number): string {
  const stopMode = data.signalMode === 'stop';
  const rail = isRailAgency(data.agency || agency);
  const totals = data.totals ?? {};
  const all = data.cells ?? [];
  const period = data.days === 1 ? t('dades.gpsPeriod24h') : t('dades.gpsPeriodLastDays', { n: data.days ?? 1 });
  const left: string[] = [];
  if (totals.atTerminal) left.push(t('dades.gpsExcludedTerminal', { n: totals.atTerminal }));
  if (totals.feedWide) left.push(t('dades.gpsExcludedFeed', { n: totals.feedWide }));
  const leftText = left.length ? t('dades.gpsExcludedText', { items: left.join(t('dades.gpsExcludedJoin')) }) : '';

  if (!totals.mapped) {
    const onLine = data.lineCode ? t('dades.gpsOnLine', { line: data.lineCode }) : '';
    return stopMode ? t('dades.gpsStopEmpty', { onLine, period }) : t('dades.gpsEmptySummary', { onLine, period, left: leftText });
  }

  const onLine = data.lineCode ? t('dades.gpsOnLine', { line: data.lineCode }) : '';
  const median = gapDuration(totals.medianGapSec);
  const common = { mapped: totals.mapped, onLine, period: period, median };
  const vehicles = totals.vehicles ?? 0;
  let text: string;
  if (data.vehicleId) text = t('dades.gpsSummaryBus', common);
  else if (stopMode) text = t('dades.gpsStopSummaryAll', { ...common, vehicles });
  else if (rail) text = t('dades.gpsSummaryAllRail', { ...common, vehicles });
  else text = t('dades.gpsSummaryAll', { ...common, vehicles });

  // One bus: "recurrent" needs two buses, so say where instead.
  const recurrent = all.filter((c) => c.recurrent).length;
  if (data.vehicleId) {
    const picked = data.buses?.find((b) => b.vehicleId === data.vehicleId);
    text += t('dades.gpsBusWhere', {
      n: all.length,
      spots: all.length === 1 ? t('dades.gpsSpotOne') : t('dades.gpsSpotMany'),
      shared: picked ? t('dades.gpsBusWhereShared', { pct: picked.sharedPct ?? 0 }) : '',
    });
  } else if (recurrent) {
    const word = recurrent === 1 ? t('dades.gpsRecurrentOne') : t('dades.gpsRecurrentMany');
    text += t('dades.gpsRecurrentShare', { share: totals.recurrentShare ?? 0, n: recurrent, word: word });
  } else text += t('dades.gpsNoRecurrent');

  text += leftText;
  if (min > 1) {
    text += shown === 1 ? t('dades.gpsSliderSingle', { min, total: all.length }) : t('dades.gpsSliderMany', { shown, min, total: all.length });
  }
  const hidden = data.hidden ?? [];
  if (hidden.length) {
    text += t('dades.gpsHiddenNote', { n: hidden.length, word: vehicleWord(hidden.length, false, rail), ids: hidden.join(', ') });
  }
  return text;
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
