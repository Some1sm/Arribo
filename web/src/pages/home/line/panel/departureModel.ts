/**
 * What one row of a departures board says. Telemetry honesty lives here: a time is "live",
 * "estimated" or "timetable", and an unknown delay is never "on time".
 */
import type { Departure } from '../../../../shared/api/line';
import type { TrainUnit } from '../../../../shared/occupancy';
import { catalanTime } from '../../../../shared/catalanTime';
import { formatTimeHHMM, timeStringToSeconds } from '../../../../shared/format';
import { t } from '../../../../shared/i18n/runtime';
import { COUNTED_MINS, dayClock, isFarOff, roughly } from '../../../../shared/laterDay';

/** A departure as the API sends it: the fields the board reads on top of the shared type. */
export interface BoardDeparture extends Departure {
  aimedIso?: string;
  delayMins?: number | null;
  delayBadgeText?: string;
  delaySource?: string;
  delayDiscarded?: boolean;
  isCancelled?: boolean;
  isTerminalLayover?: boolean;
  isNextService?: boolean;
  arrivalTime?: string;
  arrivalMinutesAway?: number | null;
  originTerminalName?: string;
  originDepartureTime?: string;
  formattedStatus?: string;
  platform?: string;
  platformChanged?: boolean;
  platformSource?: string;
  scheduledPlatform?: string;
  accessible?: boolean;
  unit?: TrainUnit | null;
  /** A bus that the timetable has in the place of a train. */
  replacementBus?: boolean;
  mayNotRun?: boolean;
  turnaroundDelayMins?: number | null;
  /** How late this line usually is here at this hour; only sent when it is worth saying. */
  usualDelayMins?: number | null;
}

/** A clock time from an ISO stamp; "0001-…" and "1970-…" are the feeds' "no time". */
export function isoClock(iso: string | undefined): string | null {
  if (!iso || iso.startsWith('0001-') || iso.startsWith('1970-')) return null;
  return catalanTime(iso);
}

/** "a les 12:30:00" → "12:30". */
const cleanClock = (raw: string) => formatTimeHHMM(raw.replace(/^[A-Za-zÀ-ÿ.]+\s*(a\s*les\s*)?/i, '').trim());

export const minutesLabel = (n: number): string => (n <= 0 ? t('common.now') : n === 1 ? '1 min' : `${n} min`);

export interface Chip {
  class: string;
  text: string;
  title: string;
}

export function platformChip(d: BoardDeparture): Chip | null {
  if (!d.platform) return null;
  const n = d.platform;
  if (d.platformChanged) {
    return { class: 'dep-platform is-changed', text: t('dep.platformMoved', { n }), title: t('dep.platformChanged', { from: d.scheduledPlatform ?? '' }) };
  }
  if (d.platformSource === 'usual') return { class: 'dep-platform is-usual', text: t('dep.platformUsual', { n }), title: t('dep.platformUsualHint') };
  return { class: 'dep-platform', text: t('dep.platform', { n }), title: t(d.platformSource === 'live' ? 'dep.platformLive' : 'dep.platformTimetable') };
}

/** Text of a sentence with one highlighted part. */
export interface Note {
  text: string;
  strong?: string;
  after?: string;
}

export interface DepartureModel {
  /** Departure time as shown. */
  clock: string;
  destination: string;
  minutes: string;
  minutesClass: string;
  regulating: { text: string; title: string } | null;
  official: { text: string; title: string } | null;
  tag: { text: string } | null;
  turnaround: { text: string; title: string } | null;
  usual: { text: string; title: string } | null;
  note: Note;
  noteTitle: string;
  pill: { class: string; text: string; title: string };
  first: boolean;
}

export interface ModelOptions {
  /** Position on the board: 0 is the next departure. */
  index: number;
}

/** "+3 min late", "2 min early", "On time"; '' when no delay is known. */
export function delayWords(dep: { delayMins?: unknown; delayStatus?: unknown; delayDiscarded?: unknown } | null | undefined): string {
  if (dep?.delayDiscarded) return t('trainPopup.delayDiscarded');
  if (dep?.delayMins === null || dep?.delayMins === undefined || !Number.isFinite(Number(dep.delayMins))) return '';
  const n = Math.round(Number(dep.delayMins));
  return n >= 1 && dep.delayStatus !== 'on_time' ? t('dep.late', { n }) : n <= -1 ? t('dep.early', { n: -n }) : t('dep.onTime');
}

export function departureModel(dep: BoardDeparture, { index }: ModelOptions): DepartureModel {
  const clock = cleanClock(isoClock(dep.expectedIso) ?? (dep.departureTime || '--:--'));
  const rawSched = dep.scheduledTime || (!dep.isEstimated ? isoClock(dep.aimedIso) : null);
  const sched = rawSched ? cleanClock(String(rawSched)) : null;
  const observed = Boolean(dep.isRealTime || dep.isEstimated);

  // With its date, one that leaves soon after midnight is still counted in minutes.
  const dated = isFarOff(dep) && !observed;
  const tomorrow = dep.isToday === false && !observed && (!dep.date || dated);
  const firstMorning = tomorrow && (dep.isFirstOfDay === true || (index === 0 && !dep.date));
  const firstToday = dep.isToday === true && dep.isFirstOfDay === true && !observed;
  const first = firstMorning || firstToday;
  const differs = Boolean(sched && sched !== clock && (!dep.isEstimated || dep.delaySource === 'upstream_propagated' || dep.delaySource === 'gps'));
  const delay = Number(dep.delayMins ?? 0);
  const late = dep.delayStatus ? dep.delayStatus === 'delayed' : delay >= 2;
  const early = dep.delayStatus ? dep.delayStatus === 'early' : delay <= -1;
  const sayDelay = late ? t('dep.late', { n: delay })
    : early ? t('dep.early', { n: Math.abs(delay) })
      : delay > 0 ? `+${delay} min` : delay < 0 ? `${delay} min` : t('dep.onTime');
  // Worked out from the gap between buses: no timetable gives this bus's hour.
  const inferred = dep.delaySource === 'inferred';
  const delayText = inferred ? `≈ ${sayDelay}` : sayDelay;

  const away = dep.minutesAway ?? undefined;
  const minutes = dep.notSeen ? '--' : dated ? `${first ? '🌅 ' : ''}${dayClock(dep.date, clock)}` : firstMorning ? `🌅 ${t('dep.tomorrow', { time: clock })}`
    : tomorrow ? t('dep.tomorrow', { time: clock })
      : firstToday && (away === undefined || away > COUNTED_MINS) ? `🌅 ${clock}`
        : away !== undefined && away >= 0 && away <= COUNTED_MINS ? minutesLabel(away) : clock;

  // A pause the timetable plans is not a bus seen waiting: only a live row may say so.
  const isRegulating = (dep.isRealTime !== false || Boolean(dep.isEstimated)) && Boolean(dep.delayStatus === 'regulating' || dep.isRegulating || dep.isTerminalLayover || dep.arrivalTime);
  const arrival = dep.arrivalTime ? formatTimeHHMM(String(dep.arrivalTime).trim()) : null;
  let leaves = dep.departureTime && dep.departureTime !== '--:--' ? formatTimeHHMM(String(dep.departureTime).trim()) : clock;
  const departsIn = dep.minutesAway ?? null;

  // A departure is never earlier than its arrival.
  let layover: number | null = null;
  let arrivesIn: number | null = null;
  if (arrival && leaves !== '--:--' && arrival !== '--:--') {
    const a = timeStringToSeconds(arrival);
    let d = timeStringToSeconds(leaves);
    if (d < a && a > 22 * 3600 && d < 3 * 3600) d += 86400;
    if (d < a) leaves = arrival;
    else layover = Math.round((d - a) / 60);
    if (dep.arrivalMinutesAway !== undefined && dep.arrivalMinutesAway !== null) arrivesIn = Number(dep.arrivalMinutesAway);
    else if (departsIn !== null && layover !== null) arrivesIn = departsIn - layover;
  }
  const approaching = isRegulating && arrivesIn !== null && arrivesIn > 0;
  const parked = isRegulating && arrivesIn !== null && arrivesIn <= 0;

  const sourceTag = () => dep.isEstimated ? `⚡ ${t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}`
    : dep.isRealTime ? `🟢 ${t('dep.realtime')}` : t('dep.scheduled');
  // The line below the time says where it comes from; a holding bus uses that line for its wait.
  const tagText = approaching && !dep.isCancelled ? sourceTag() : '';

  let regulating: DepartureModel['regulating'] = null;
  if (isRegulating) {
    let text = `⏱️ ${t('dep.regulating')}`;
    let title: string;
    if (parked) {
      text = `🅿️ ${t('dep.atStop')}`;
      title = arrival ? t('dep.atStopSince', { time: arrival }) : t('dep.atStopReg');
    } else if (approaching) {
      text = `⏱️ ${t('dep.onWay')}`;
      title = `${t('dep.termArrival', { time: arrival ?? '' })} (${minutesLabel(arrivesIn!)})`;
    } else if (dep.originTerminalName) {
      title = dep.originDepartureTime
        ? t('dep.regAtDep', { name: dep.originTerminalName, time: dep.originDepartureTime })
        : t('dep.regAt', { name: dep.originTerminalName });
    } else {
      title = t('dep.regLine');
    }
    if (sched && differs) title += t('dep.officialSuffix', { time: sched });
    regulating = { text, title };
  }

  let pill: string;
  if (dep.isCancelled) pill = t('dep.cancelled');
  else if (isRegulating) pill = late ? delayText : early ? t('dep.early', { n: Math.abs(delay) }) : `⏱️ ${t('dep.regulation')}`;
  else if (dep.notSeen) pill = t('dep.notSeen');
  else if (first) pill = t('stop.firstService');
  else if (tomorrow) pill = t('dep.scheduled');
  else if (dep.isEstimated) pill = late || early ? delayText : sourceTag();
  // The operator published an impossible delay: say so, never "on time".
  else if (dep.delayDiscarded) pill = t('trainPopup.delayDiscarded');
  else if (dep.delayMins === null || dep.delayMins === undefined || !dep.isRealTime || dep.delayStatus === 'scheduled') {
    pill = dep.isRealTime && (dep.delayMins === null || dep.delayMins === undefined) ? t('trainPopup.noDelay') : t('dep.scheduled');
  } else pill = delayText;

  const pillClass = dep.isCancelled ? 'cancelled'
    : isRegulating ? (late ? 'delayed' : early ? 'early' : 'regulating')
      : tomorrow || firstToday || !dep.isRealTime ? 'scheduled' : late ? 'delayed' : early ? 'early' : dep.delayStatus || 'on-time';

  const destination = (dep.destination || t('common.destination')).replace(/^Cap a\s+/i, '').trim() || t('common.destination');
  const offBracket = sched && differs ? t('dep.officialBracket', { time: sched }) : '';
  const pause = layover ? t('dep.pause', { n: layover }) : '';
  const regMins = layover ? ` • ${t('dep.regMins', { n: layover })}` : '';
  const inDeparture = departsIn !== null ? t('dep.inMin', { n: departsIn }) : '';
  const leavesFor = t('dep.leavesFor', { dest: destination, time: leaves }) + inDeparture;

  let note: Note;
  let noteTitle: string;
  if (dep.isCancelled) {
    note = { text: `⛔ ${t('dep.cancelledSub')}` };
    noteTitle = t('dep.cancelledSubTitle');
  } else if (isRegulating) {
    if (layover !== null && arrival) {
      if (approaching) {
        note = { text: `⏱️ ${t('dep.arrivalShort', { time: arrival })} (${minutesLabel(arrivesIn!)})${regMins}` };
        noteTitle = `${t('dep.tTermReg', { time: arrival })}${t('dep.inMin', { n: arrivesIn! })}${pause}${leavesFor}${offBracket}`;
      } else {
        note = { text: `⏱️ ${t('dep.atStopSinceShort', { time: arrival })}${regMins}` };
        noteTitle = `${t('dep.tTermAtStop', { time: arrival })}${pause}${leavesFor}${offBracket}`;
      }
    } else if (dep.originTerminalName) {
      const at = dep.originDepartureTime;
      note = { text: `⏱️ ${t('dep.regulatingAtShort', { name: dep.originTerminalName })}${at ? ` • ${t('dep.leavesAt', { time: at })}` : ''}` };
      noteTitle = `${t('dep.tOriginReg', { name: dep.originTerminalName })}${at ? t('dep.tOriginDep', { time: at }) : ''}${t('dep.arrivesHereAt', { time: leaves })}${inDeparture}${offBracket}`;
    } else {
      note = { text: `⏱️ ${t('dep.regAtTerminal', { time: leaves })}` };
      noteTitle = `${t('dep.tRegTerminal', { time: leaves })}${inDeparture}${offBracket}`;
    }
  } else if (dated) {
    note = { text: `📅 ${t('dep.schedSub')}` };
    noteTitle = t('dep.schedTitle');
  } else if (firstMorning) {
    note = { text: `📅 ${t('dep.firstMorningSub', { time: clock })}` };
    noteTitle = t('dep.firstMorningTitle', { time: clock });
  } else if (firstToday) {
    note = { text: `📅 ${t('dep.firstTodaySub', { time: clock })}` };
    noteTitle = t('dep.firstTodayTitle', { time: clock });
  } else if (tomorrow) {
    note = { text: `📅 ${t('dep.timetableLabel')} `, strong: t('dep.tomorrowAt', { time: clock }) };
    noteTitle = t('dep.tomorrowTitle', { time: clock });
  } else if (dep.isRealTime) {
    if (sched && differs) {
      note = { text: `🟢 ${t('dep.realtimeSub')} · ${t('dep.timetableLabel')} `, strong: sched };
      noteTitle = t('dep.tRealDiff', { time: sched, delay: delayText });
    } else {
      note = { text: `🟢 ${t('dep.realtimeSub')}` };
      noteTitle = inferred ? t('dep.inferredTitle') : t('dep.realtimeTitle');
    }
  } else if (dep.isEstimated) {
    if (dep.delaySource === 'upstream_propagated' && sched) {
      note = { text: `⚡ ${t('dep.estUpstreamSub', { time: sched, delay: delayText })}` };
      noteTitle = t('dep.estUpstreamTitle', { time: sched, delay: delayText });
    } else {
      note = dep.delaySource === 'gps' && sched && differs
        ? { text: `⚡ ${t('dep.estSub')} · ${t('dep.timetableLabel')} `, strong: sched }
        : { text: `⚡ ${t('dep.estSub')}` };
      noteTitle = t('dep.estTitle');
    }
  } else {
    note = { text: `📅 ${t(dep.notSeen ? 'dep.notSeenSub' : 'dep.schedSub')}` };
    noteTitle = t('dep.schedTitle');
  }

  const lateTurn = Number(dep.turnaroundDelayMins);
  // Next to a live time it would only confuse.
  const usually = observed || dep.isCancelled ? 0 : Number(dep.usualDelayMins ?? 0);
  return {
    clock: roughly(dep, leaves),
    destination,
    minutes: roughly(dep, minutes),
    minutesClass: first ? 'dep-mins is-first-service' : tomorrow ? 'dep-mins is-tomorrow' : 'dep-mins',
    regulating,
    official: !isRegulating && !observed && differs && sched
      ? { text: t('dep.officialPill', { time: sched }), title: t('dep.officialTitle', { time: sched }) }
      : null,
    tag: tagText ? { text: tagText } : null,
    turnaround: Number.isFinite(lateTurn) && lateTurn >= 2
      ? { text: t('dep.turnaroundLate', { n: lateTurn }), title: t('dep.turnaroundLateTitle', { n: lateTurn }) }
      : null,
    usual: usually > 0 ? { text: t('dep.usualLate', { n: usually }), title: t('dep.usualLateTitle', { n: usually }) } : null,
    note,
    noteTitle,
    pill: {
      class: /^[a-z0-9_-]+$/i.test(pillClass) ? pillClass : 'scheduled',
      text: pill,
      title: pill,
    },
    first,
  };
}
