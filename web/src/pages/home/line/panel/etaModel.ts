/** The big countdown of the target card: time, clock line and status pill. */
import { formatTimeHHMM, timeStringToSeconds } from '../../../../shared/format';
import { t } from '../../../../shared/i18n/runtime';
import { freshness } from '../../../../shared/vehicles';
import { delayWords, isoClock, type BoardDeparture } from './departureModel';

export type Segment = string | { strong: string } | { class: string; title?: string | undefined; parts: Segment[] };

export interface EtaModel {
  big: string;
  empty: boolean;
  clock: Segment[];
  pill: { class: string; text: string; title?: string | undefined };
}

/** The stop was asked and nothing came back: that is not "no buses". */
export const failedEta = (): EtaModel =>
  ({ big: '--', empty: true, clock: [t('inspect.fetchError')], pill: { class: 'scheduled', text: t('stop.noAnswer') } });

export function etaModel(next: BoardDeparture | null): EtaModel {
  if (!next) {
    return { big: t('stop.noBus'), empty: true, clock: [t('stop.noService90')], pill: { class: 'scheduled', text: t('stop.noRuns') } };
  }
  const clock = formatTimeHHMM(isoClock(next.expectedIso) ?? (next.departureTime || '--:--'));
  const observed = Boolean(next.isRealTime || next.isEstimated);
  const firstService = next.isFirstOfDay === true || next.isNextService === true;

  // "First service of tomorrow" only when it says so and nothing was observed.
  if (next.isToday === false && !observed && firstService) {
    return { big: `🌅 ${clock}`, empty: false, clock: [t('stop.firstTomorrow', { time: clock })], pill: { class: 'scheduled', text: t('stop.resumesMorning') } };
  }
  if (next.notSeen) return { big: clock, empty: false, clock: [t('dep.notSeenSub')], pill: { class: 'scheduled', text: t('dep.notSeen') } };
  const mins = next.minutesAway ?? undefined;
  if (next.isToday === true && firstService && !observed && (mins === undefined || mins > 180)) {
    return { big: `🌅 ${clock}`, empty: false, clock: [t('stop.firstToday', { time: clock })], pill: { class: 'scheduled', text: t('stop.firstService') } };
  }

  const big = mins !== undefined ? (mins <= 0 ? t('stop.imminent') : mins === 1 ? '1 min' : `${mins} min`) : next.formattedStatus || clock;
  const rawSched = next.aimedIso ? new Date(next.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false }) : next.departureTime;
  const sched = rawSched ? formatTimeHHMM(rawSched) : null;
  let line: Segment[] = sched && sched !== clock && observed
    ? [`${t('stop.estTime')} `, { strong: clock }, ' ', { class: 'eta-sched-tag', title: t('stop.officialTitle'), parts: [`(${t('stop.official')} `, { strong: sched }, ')'] }]
    : [`${t(observed ? 'stop.estTime' : 'dep.timetableLabel')} ${clock}`];

  // Stale predictions (fallback data, an old observation) are not presented as live.
  const fresh = freshness(next);
  const stale = Boolean(fresh.stale && next.isRealTime);
  // Never a made-up number: the badge's when the minutes are missing, else no number.
  const words = () => delayWords({ ...next, delayMins: next.delayMins ?? /[+-]?\d+/.exec(next.delayBadgeText ?? '')?.[0] }) || t('trainPopup.noDelay');
  let kind = '';
  let text: string;
  if (next.delayStatus === 'regulating' || next.isRegulating || next.isTerminalLayover) {
    kind = 'regulating';
    let arriving = false;
    const origin = next.originTerminalName;
    if (origin && next.originDepartureTime) {
      line = [
        `${t('stop.arrivesHere')} `, { strong: formatTimeHHMM(next.departureTime) }, ' ',
        { class: 'u-text-regulating', parts: [`(${t('stop.leavesFrom', { name: origin })} `, { strong: formatTimeHHMM(next.originDepartureTime) }, ')'] },
      ];
    } else if (next.arrivalTime && next.departureTime) {
      const arrival = formatTimeHHMM(next.arrivalTime);
      const departure = formatTimeHHMM(next.departureTime);
      const a = timeStringToSeconds(arrival);
      let d = timeStringToSeconds(departure);
      if (d < a && a > 79200 && d < 10800) d += 86400;
      const arrivesIn = next.arrivalMinutesAway != null ? Number(next.arrivalMinutesAway)
        : mins !== undefined && d >= a ? mins - Math.round((d - a) / 60) : null;
      arriving = arrivesIn !== null && arrivesIn > 0;
      line = [`${t('stop.plannedDeparture')} `, { strong: departure }];
      if (a < d) line.push(' ', { class: 'u-text-regulating', parts: [`(${t('stop.arrivalLabel')} `, { strong: arrival }, ')'] });
    }
    text = origin ? t('stop.regulatingAt', { name: origin }) : t(arriving ? 'dep.onWay' : 'stop.regulatingTerminus');
  } else if (next.delayStatus === 'delayed') {
    kind = 'delayed';
    text = words();
  } else if (next.delayStatus === 'early') {
    kind = 'early';
    text = words();
  } else if (next.isEstimated) {
    kind = 'estimated';
    text = t('stop.estimatedOnRoute');
  } else if (next.isRealTime) {
    kind = stale ? 'estimated' : 'live';
    text = stale ? fresh.label || t('stop.lastKnown') : t('stop.liveActive');
  } else {
    kind = 'scheduled';
    text = t('stop.theoretical');
  }
  return { big, empty: false, clock: line, pill: { class: kind, text, title: fresh.label } };
}
