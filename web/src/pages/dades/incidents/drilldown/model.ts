/** What an inspected episode amounts to, in words. */
import type { Episode, IncidentTrip, JoinedMidRoute, OriginEvent, RunStop, RunTrip } from '../../../../shared/api/gaps';
import { t } from '../../../../shared/i18n/runtime';
import { afterStop, madridClock } from '../../common/text';

export const signed = (value: number): string => (value > 0 ? `+${value}` : String(value));
export const hhmm = (time: unknown): string => String(time || '').slice(0, 5);

/** The bus's run around the delay, or null when the server stored none. */
export function runOf(ep: Episode) {
  return ep.run?.stops?.length ? ep.run : null;
}

export interface Headline {
  tone: string;
  title: string;
  text: string;
}

export function headlineOf(ep: Episode): Headline {
  const warn = 'var(--accent-warning)';
  const dh = ep.deadheadReturn;
  if (ep.verdict === 'deadhead_return' && dh) {
    return {
      tone: warn,
      title: t('dades.invDeadheadTitle'),
      text: t('dades.invDeadheadText', {
        after: afterStop(dh.lastServedStop),
        lastTime: dh.lastServedTime,
        bus: dh.vehicleId,
        resumeStop: dh.resumeStop,
        resumeTime: dh.resumeTime,
      }),
    };
  }
  const bl = ep.backwardLeg;
  if (ep.verdict === 'backward_leg' && bl) {
    return {
      tone: warn,
      title: t('dades.invBackwardTitle'),
      text: t('dades.invBackwardText', {
        after: afterStop(bl.lastServedStop),
        lastTime: hhmm(bl.lastServedTime),
        lastDelay: signed(bl.lastServedDelay),
        bus: bl.vehicleId,
        lowestStop: bl.lowestStop,
        steps: bl.stepsBack,
        visits: bl.visitCount,
        from: hhmm(bl.fromTime),
        to: hhmm(bl.toTime),
      }),
    };
  }
  const relink = ep.tripRelink;
  if (relink) {
    return {
      tone: warn,
      title: t('dades.invRelinkTitle'),
      text: t('dades.invRelinkText', { stop: relink.stopName, before: relink.delayBefore, after: relink.delayAfter }),
    };
  }
  const jp = ep.delayJump;
  if (ep.verdict === 'delay_jump' && jp) {
    return {
      tone: warn,
      title: t('dades.invJumpTitle'),
      text: t('dades.invJumpText', {
        bus: jp.vehicleId,
        beforeDelay: signed(jp.delayBefore),
        beforeStop: jp.beforeStop,
        beforeTime: jp.beforeTime,
        afterDelay: signed(jp.delayAfter),
        jumpStop: jp.jumpStop,
        jumpTime: jp.jumpTime,
        elapsed: jp.elapsedMins,
      }),
    };
  }
  return patternHeadline(ep);
}

function patternHeadline(ep: Episode): Headline {
  const run = runOf(ep);
  if (!run) return { tone: 'var(--text-muted)', title: t('dades.invNoRunTitle'), text: t('dades.invNoRunText') };
  const sum = run.summary ?? {};
  const bus = ep.distinctVehicles?.length === 1 ? ep.distinctVehicles[0]! : '';
  const who = bus ? t('dades.invBus', { bus }) : t('dades.invTheBus');
  const stops = sum.stopCount === 1 ? t('dades.invStopOne') : t('dades.invStopMany', { n: sum.stopCount ?? 0 });
  const range = sum.fromTime && sum.toTime ? ` (${hhmm(sum.fromTime)}–${hhmm(sum.toTime)})` : '';
  const spread = { who, stops, range, min: signed(sum.minDelay ?? 0), max: signed(sum.maxDelay ?? 0) };
  const move = { who, stops, range, first: signed(sum.firstDelay ?? 0), last: signed(sum.lastDelay ?? 0) };
  const danger = 'var(--accent-danger)';
  const warn = 'var(--accent-warning)';
  switch (sum.pattern) {
    case 'sustained': return { tone: danger, title: t('dades.invPatSustainedTitle'), text: t('dades.invPatSustainedText', spread) };
    case 'building': return { tone: danger, title: t('dades.invPatBuildingTitle'), text: t('dades.invPatBuildingText', move) };
    case 'recovering': return { tone: warn, title: t('dades.invPatRecoveringTitle'), text: t('dades.invPatRecoveringText', move) };
    case 'isolated': return { tone: 'var(--text-secondary)', title: t('dades.invPatIsolatedTitle'), text: t('dades.invPatIsolatedText', { who }) };
    default: return { tone: warn, title: t('dades.invPatVariableTitle'), text: t('dades.invPatVariableText', spread) };
  }
}

/** Where the delay came from; not told for records that are not a real delay. */
export function originOf(ep: Episode) {
  const origin = runOf(ep)?.origin;
  const phantom = ep.verdict === 'deadhead_return' || ep.verdict === 'delay_jump' || ep.verdict === 'backward_leg';
  if (!origin || phantom || ep.tripRelink) return null;
  return origin.tripsBefore > 0 || origin.events.length ? origin : null;
}

export function originPlace(e: OriginEvent): string {
  const span = `${hhmm(e.fromTime)}–${hhmm(e.toTime)}, ${signed(e.fromDelay)} → ${signed(e.toDelay)} min`;
  const prev = e.previousStop ?? '';
  const stop = e.stopName ?? '';
  if (e.kind === 'between') return t('dades.invOriginBetween', { prev, stop, span });
  if (e.kind === 'turn') return t('dades.invOriginTurn', { prev, stop, span });
  return t('dades.invOriginAt', { stop, span });
}

/** The trip after the clicked one, when the bus joined it mid-route. */
export function shortTurnOf(ep: Episode): { trip: RunTrip & { joinedMidRoute: JoinedMidRoute }; firstStop: string } | null {
  const run = runOf(ep);
  const trips = run?.trips ?? [];
  const at = trips.findIndex((trip) => trip.isClickedTrip);
  const next = at >= 0 ? trips[at + 1] : undefined;
  if (!run || !next?.joinedMidRoute) return null;
  return {
    trip: next as RunTrip & { joinedMidRoute: JoinedMidRoute },
    firstStop: run.stops[next.startIndex]?.stopName ?? '',
  };
}

/** Why the first stops of a trip have no records: only what the server found in the silence. */
export function shortTurnWhy(joined: JoinedMidRoute): string {
  const ev = joined.evidence ?? { signal: 'unknown', gaps: [], snapshots: 0 };
  const from = madridClock(ev.fromTs);
  const to = madridClock(ev.toTs);
  const range = from && to ? t('dades.stRangeBetween', { from, to }) : t('dades.stRangeFallback');
  const gap = ev.gaps?.find((g) => !g.feedWide && !g.atTerminal) ?? ev.gaps?.[0];
  switch (ev.signal) {
    case 'lost': {
      const near = gap?.stopName ? t('dades.stWhyLostNear', { stop: gap.stopName }) : '';
      return t('dades.stWhyLost', { range, gap: gap ? ` (${gap.gapSec} s${near})` : '' });
    }
    case 'feed_stalled': return t('dades.stWhyStalled', { rangeCap: `${range.charAt(0).toUpperCase()}${range.slice(1)}` });
    case 'terminal': return t('dades.stWhyTerminal', { range });
    case 'kept': return t('dades.stWhyKept', { range, n: ev.snapshots ?? 0 });
    default: return t('dades.stWhyUnknown');
  }
}

export function verdictOf(verdict: string | undefined): [tone: string, title: string, text: string] {
  const warn = 'var(--accent-warning)';
  switch (verdict) {
    case 'corroborated': return ['var(--accent-live)', t('dades.verdictCorroborated'), t('dades.verdictCorroboratedText')];
    case 'derived_only': return ['var(--accent-regulating)', t('dades.verdictDerived'), t('dades.verdictDerivedText')];
    case 'poll_inflated': return [warn, t('dades.verdictPoll'), t('dades.verdictPollText')];
    case 'unverifiable': return ['var(--accent-danger)', t('dades.verdictUnverifiable'), t('dades.verdictUnverifiableText')];
    case 'telemetry_anomaly': return ['var(--text-muted)', t('dades.verdictAnomaly'), t('dades.verdictAnomalyText')];
    case 'trip_relink': return [warn, t('dades.invRelinkTitle'), t('dades.verdictRelinkText')];
    case 'delay_jump': return [warn, t('dades.invJumpTitle'), t('dades.verdictJumpText')];
    case 'deadhead_return': return [warn, t('dades.invDeadheadTitle'), t('dades.verdictDeadheadText')];
    case 'backward_leg': return [warn, t('dades.invBackwardTitle'), t('dades.verdictBackwardText')];
    default: return ['var(--text-primary)', t('dades.verdictNone'), ''];
  }
}

export function contextDetail(ep: Episode): string {
  const d = signed(ep.peakDelayMins ?? 0);
  if (ep.verdict === 'deadhead_return') return t('dades.invContextDeadhead', { d });
  if (ep.verdict === 'delay_jump') return t('dades.invContextJump', { d });
  if (ep.verdict === 'backward_leg') return t('dades.invContextBackward', { d });
  return t('dades.invContextMax', { d });
}

/** The run's stops, or the clicked stop's raw records when there is no run. */
export function sampleRows(ep: Episode): RunStop[] {
  const run = runOf(ep);
  if (run) return run.stops;
  return (ep.rawRows ?? []).map((r) => ({
    ...r,
    time: String(r.formattedDate || '').slice(11, 19),
    isClicked: true,
    newTrip: false,
  }));
}

/**
 * The trips-tab card of this same episode: same vehicle and line, starting inside the episode's
 * window (10 minutes of slack). A loose match would link another bus, which is worse than none.
 */
export function matchTrip(ep: Episode, trips: readonly IncidentTrip[] | undefined): IncidentTrip | null {
  const key = ep.tripKey;
  if (!key?.vehicleId || !trips) return null;
  const code = (line: unknown) => String(line || '').replace(/^L/i, '');
  return (
    trips.find(
      (trip) =>
        trip.vehicleId === key.vehicleId &&
        code(trip.lineCode) === code(key.lineCode) &&
        Number.isFinite(trip.startTs) &&
        trip.startTs! <= key.endTs + 10 * 60000 &&
        trip.startTs! >= key.startTs - 10 * 60000,
    ) ?? null
  );
}

/** How a delayed trip's trajectory ended, in one sentence. */
export function outcomeOf(trip: IncidentTrip): string {
  const sg = (n: unknown) => (Number(n) > 0 ? `+${Number(n)}` : String(Number(n)));
  const stop = trip.endStop || trip.lastStop || '';
  const end = madridClock(trip.endMomentTs);
  const next = trip.nextTrip && Number.isFinite(Number(trip.nextTrip.ts)) ? trip.nextTrip : null;
  const at = end ? t('dades.invContextAt', { time: end }) : '';
  switch (trip.endReason) {
    case 'recovered': return t('dades.outRecovered', { stop, at, delay: sg(trip.endDelayMins) });
    case 'trip_change': {
      const gap = next && Number.isFinite(Number(trip.endMomentTs)) ? Math.round((next.ts - trip.endMomentTs!) / 60000) : null;
      return t('dades.outTripChange', {
        after: afterStop(stop),
        at: end ? ` (${end}, ${sg(trip.endDelayMins)} min)` : '',
        gap: gap !== null && gap >= 2 ? t('dades.outTripChangeGap', { n: gap }) : '',
        next: next ? t('dades.outTripChangeNext', { stop: next.stopName, time: madridClock(next.ts), delay: sg(next.delayMins) }) : '',
      });
    }
    case 'end_of_line':
      return t('dades.outEndOfLine', {
        stop,
        at,
        delay: sg(trip.endDelayMins),
        next: next ? t('dades.outEndOfLineNext', { time: madridClock(next.ts), stop: next.stopName, delay: sg(next.delayMins) }) : '',
      });
    case 'signal_lost': return t('dades.outSignalLost', { end: end || '--:--', stop, delay: sg(trip.endDelayMins) });
    case 'ongoing': return t('dades.outOngoing');
    case 'relinked': return t('dades.outRelinked');
    case 'deadhead_return': return t('dades.outDeadhead');
    case 'backward_leg': return t('dades.outBackward', { stop, at });
    default: return '';
  }
}
