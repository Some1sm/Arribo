/** The data-status checks of each network as plain items: tone, title, badge and one line. */
import type { DataHealth, Moventis, NetworkOperator } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { epochMs, tk } from '../common/text';

export type Tone = 'ok' | 'warn' | 'bad' | 'none';
export type Badge = 'status-success' | 'status-warning' | 'status-danger' | 'status-neutral';

const TONE: Record<Badge, Tone> = { 'status-success': 'ok', 'status-warning': 'warn', 'status-danger': 'bad', 'status-neutral': 'none' };

export interface Item {
  tone: Tone;
  title: string;
  badge: Badge;
  badgeText: string;
  text: string;
}

export interface FleetLine {
  code: string;
  /** null when the line has no data. */
  count: string | null;
  gap: boolean;
  note: string;
}

export interface Panel {
  items: Item[];
  /** Mataró's fleet check, drawn across the whole panel with one chip per line. */
  fleet?: { item: Item; lines: FleetLine[] };
  summary: { tone: Tone; text: string };
  threeColumns: boolean;
}

const item = (title: string, badge: Badge, badgeText: string, text: string): Item => ({ tone: TONE[badge], title, badge, badgeText, text });

function panel(items: Item[], opts: { unknownSummary?: boolean; threeColumns?: boolean; fleet?: Panel['fleet'] } = {}): Panel {
  const all = opts.fleet ? [...items, opts.fleet.item] : items;
  const count = (tone: Tone) => all.filter((i) => i.tone === tone).length;
  const problems = count('warn') + count('bad');
  const unknown = count('none');
  const tone: Tone = count('bad') ? 'bad' : problems ? 'warn' : opts.unknownSummary && unknown === all.length ? 'none' : 'ok';
  const text =
    tone === 'none'
      ? t('dades.dhSummaryNone')
      : problems
        ? t(problems === 1 ? 'dades.dhSummaryWarnOne' : 'dades.dhSummaryWarnMany', { n: problems })
        : t('dades.dhSummaryOk');
  const unknownText = opts.unknownSummary && unknown && tone !== 'none' ? t('dades.dhSummaryUnknown', { n: unknown }) : '';
  return {
    items,
    fleet: opts.fleet,
    summary: { tone, text: text + unknownText },
    threeColumns: Boolean(opts.threeColumns) && all.length > 0 && all.length % 3 === 0,
  };
}

const missing = (v: unknown): v is null | undefined => v === null || v === undefined;

function canary(data: DataHealth | null, now: number): Item {
  const title = t('dades.dhCanaryTitle');
  const c = data?.upstreamCanary;
  if (!c) return item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhCanaryNoData'));
  if (c.ok !== true) return item(title, 'status-danger', t('dades.dhCanaryFail'), t('dades.dhCanaryFailDesc', { err: c.error || t('dades.dhNoResponse') }));
  const at = epochMs(c.checkedAt);
  const age = at !== null ? t('util.fresh.agoSec', { n: Math.round(Math.max(0, now - at) / 1000) }) : t('dades.dhRecently');
  return item(title, 'status-success', t('dades.dhCanaryOk'), t('dades.dhCanaryOkDesc', { age }));
}

const ERRORS: Record<string, string> = {
  malformed: 'dades.dhErrMalformed',
  auth: 'dades.dhErrAuth',
  soap_fault: 'dades.dhErrSoap',
  upstream_error: 'dades.dhErrUpstream',
  network_error: 'dades.dhErrNetwork',
  timeout: 'dades.dhErrTimeout',
};

export function describeError(code: string): string {
  const key = ERRORS[code];
  if (key) return tk(key);
  return /^http_\d+$/.test(code) ? t('dades.dhErrHttp', { code: code.slice(5) }) : code;
}

function connection(data: DataHealth | null, now: number): Item {
  const title = t('dades.dhConnTitle');
  if (!data || !data.upstreamKnown) return item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhConnNoData'));
  if (missing(data.lastError)) return item(title, 'status-success', t('dades.dhConnOk'), t('dades.dhConnOkDesc'));
  const at = epochMs(data.lastErrorAt);
  const ageMin = at !== null ? Math.max(1, Math.round((now - at) / 60000)) : null;
  const params = { when: ageMin === null ? '' : t('dades.dhAgoMinPrefix', { n: ageMin }), what: describeError(data.lastError) };
  if (data.circuitOpen) return item(title, 'status-danger', t('dades.dhConnCircuitBadge'), t('dades.dhConnCircuitDesc', params));
  if (ageMin !== null && ageMin >= 10) return item(title, 'status-neutral', t('dades.dhConnRecoveredBadge'), t('dades.dhConnRecoveredDesc', params));
  return item(title, 'status-warning', t('dades.dhConnRecentBadge'), t('dades.dhConnRecentDesc', params));
}

function anomaly(data: DataHealth | null): Item {
  const title = t('dades.dhAnomalyTitle');
  const a = data?.fleetAnomaly;
  if (!a) return item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhAnomalyNoData'));
  return a.detected === true
    ? item(title, 'status-warning', t('dades.dhAnomalyBadge'), a.message || t('dades.dhAnomalyDefault'))
    : item(title, 'status-success', t('dades.dhNormalBadge'), t('dades.dhAnomalyOkDesc'));
}

const REASONS: Record<string, string> = {
  terminal_ghost: 'dades.dhReasonTerminal',
  line_cap: 'dades.dhReasonLineCap',
  direction_allowance: 'dades.dhReasonDirAllow',
  colocated: 'dades.dhReasonColocated',
  no_position: 'dades.dhReasonNoPos',
};

function fleet(data: DataHealth | null): { item: Item; lines: FleetLine[] } {
  const title = t('dades.dhFleetTitle');
  const f = data?.fleet;
  if (!f) return { item: item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhFleetNoData')), lines: [] };
  const { totalLiveGps = 0, totalEstimated = 0, totalScheduled = 0, complete = true, lines = [] } = f;
  const total = Number.isFinite(f.totalScheduledBuses) ? f.totalScheduledBuses! : totalScheduled;
  const ok = total > 0 && totalLiveGps >= Math.ceil(total * 0.7);
  const badge: Badge = total > 0 ? (ok ? 'status-success' : 'status-warning') : 'status-neutral';
  const chips = lines.map((l): FleetLine => {
    if (l.available === false) return { code: l.lineCode, count: null, gap: false, note: '' };
    const buses = Number.isFinite(l.scheduledBuses) ? l.scheduledBuses! : l.scheduledVehicles ?? 0;
    const gap = buses - (l.liveGpsVehicles + (l.estimatedVehicles ?? 0));
    let note = '';
    if (gap > 0) {
      const reasons = Object.entries(l.notDrawn ?? {})
        .filter(([k, n]) => k !== 'terminal_bus' && n > 0)
        .map(([k, n]) => `${REASONS[k] ? tk(REASONS[k]) : k}${n > 1 ? ` ×${n}` : ''}`);
      note = `${t('dades.dhFleetNotDrawn', { n: gap })}${reasons.length ? `: ${reasons.join(', ')}` : ''}`;
    }
    return { code: l.lineCode, count: `${l.liveGpsVehicles}+${l.estimatedVehicles ?? 0}/${buses}`, gap: gap > 0, note };
  });
  const text = t('dades.dhFleetDesc', { shown: totalLiveGps + totalEstimated, need: total, note: complete ? '' : t('dades.dhFleetIncomplete') });
  return { item: item(title, badge, t('dades.dhFleetBadge', { gps: totalLiveGps, est: totalEstimated }), text), lines: chips };
}

function drift(data: DataHealth | null): Item {
  const title = t('dades.dhDriftTitle');
  const d = data?.scheduleDrift;
  if (!d) return item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhDriftNoData'));
  if (d.drift === true && d.layoutError) return item(title, 'status-warning', t('dades.dhDriftLayoutBadge'), t('dades.dhDriftLayoutDesc', { err: d.layoutError }));
  if (d.drift === true) return item(title, 'status-warning', t('dades.dhDriftWarnBadge'), t('dades.dhDriftWarnDesc', { n: d.differencesCount || 1 }));
  return item(title, 'status-success', t('dades.dhDriftOkBadge'), t('dades.dhDriftOkDesc'));
}

function season(data: DataHealth | null): Item {
  const title = t('dades.dhSeasonTitle');
  const s = data?.season;
  if (!s) return item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhSeasonNoData'));
  if (!s.seasonKnown) return item(title, 'status-warning', t('dades.dhSeasonUnverifiedBadge'), t('dades.dhSeasonUnverifiedDesc', { season: s.season ?? '' }));
  const label = s.season === 'summer' ? t('dades.dhSeasonSummer') : t('dades.dhSeasonWinter');
  const src = String(s.seasonSource || '');
  const localized = src === 'calendar' ? t('util.season.srcCalendar') : src;
  const text = src.startsWith('default')
    ? t('dades.dhSeasonDefaultWinter')
    : src.startsWith('notice')
      ? t('dades.dhSeasonNotice', { src: src.replace(/^notice\s*/, '') })
      : t('dades.dhSeasonConfig', { src: localized || t('dades.dhSeasonConfigFallback') });
  return item(title, 'status-success', label, text);
}

function outlook(data: DataHealth | null): Item {
  const title = t('dades.dhOutlookTitle');
  const o = data?.seasonOutlook;
  if (!o) return item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhOutlookNoData'));
  return o.warning
    ? item(title, 'status-warning', t('dades.dhAttentionBadge'), o.warning)
    : item(title, 'status-success', t('dades.dhOutlookOkBadge'), t('dades.dhOutlookOkDesc'));
}

function holidays(data: DataHealth | null): Item {
  const title = t('dades.dhHolidaysTitle');
  if (!data || missing(data.holidaysKnownForYear)) return item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhHolidaysNoData'));
  const warning = data.holidayCoverage?.warning;
  if (data.holidaysKnownForYear === true) {
    return warning
      ? item(title, 'status-warning', t('dades.dhAttentionBadge'), warning)
      : item(title, 'status-success', t('dades.dhVerifiedBadge'), t('dades.dhHolidaysOkDesc'));
  }
  return item(title, 'status-warning', t('dades.dhIncompleteBadge'), (warning || t('dades.dhHolidaysIncompleteDefault')) + t('dades.dhHolidaysIncompleteSuffix'));
}

function freshness(data: DataHealth | null): Item {
  const title = t('dades.dhFreshTitle');
  const r = data?.reportFreshness;
  if (!Array.isArray(r)) return item(title, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.dhFreshNoData'));
  return r.length > 0 && r.every((x) => x.fresh)
    ? item(title, 'status-success', t('dades.dhFreshOkBadge'), t('dades.dhFreshOkDesc'))
    : item(title, 'status-warning', t('dades.dhFreshWarnBadge'), t('dades.dhFreshWarnDesc'));
}

/** Mataró's nine checks. `data` is null when the endpoint did not answer. */
export function busPanel(data: DataHealth | null, now = Date.now()): Panel {
  return panel(
    [canary(data, now), connection(data, now), anomaly(data), drift(data), season(data), outlook(data), holidays(data), freshness(data)],
    { unknownSummary: true, fleet: fleet(data) },
  );
}

/** The Moventis scraper's own checks. */
export function moventisPanel(m: Moventis | null, now = Date.now()): Panel {
  const conn = t('dades.mhConnTitle');
  const noData = t('dades.gpsNoDataShort');
  if (!m || !m.enabled) return panel([item(conn, 'status-neutral', t('dades.rhFeedOff'), t('dades.mhOffDesc'))], { threeColumns: true });
  const st = m.status ?? {};
  const okAt = epochMs(st.lastOkAt);
  const age = okAt !== null ? Math.round(Math.max(0, now - okAt) / 1000) : null;
  const items: Item[] = [
    age === null
      ? item(conn, 'status-neutral', noData, t('dades.mhConnNone'))
      : st.lastError && age > 300
        ? item(conn, 'status-danger', t('dades.dhConnCircuitBadge'), t('dades.mhConnErr', { err: st.lastError }))
        : item(conn, age <= 300 ? 'status-success' : 'status-warning', age <= 300 ? t('dades.rhFeedOk') : t('dades.rhFreshLate'), t('dades.mhConnDesc', { n: age })),
  ];
  const backoff = Number(st.backoffSec) || 0;
  items.push(
    backoff > 0
      ? item(t('dades.mhLimitTitle'), 'status-warning', t('dades.mhLimitWait'), t('dades.mhLimitWaitDesc', { n: backoff, t: st.throttled || 0 }))
      : item(t('dades.mhLimitTitle'), 'status-success', t('dades.mhLimitOk'), t('dades.mhLimitOkDesc', { gap: st.requestGapSec || 11, t: st.throttled || 0 })),
  );
  const stops = Number(st.sampledStops) || 0;
  const cycleMin = Math.max(1, Math.round((st.lastCycleSec || stops * (st.requestGapSec || 11)) / 60));
  items.push(
    stops > 0
      ? item(t('dades.mhStopsTitle'), 'status-success', String(stops), t('dades.mhStopsDesc', { min: cycleMin }))
      : item(t('dades.mhStopsTitle'), 'status-neutral', noData, t('dades.mhLoading')),
  );
  const lines = m.lines ?? [];
  const without = lines.filter((l) => !(l.routes ?? []).length);
  const routes = t('dades.mhRoutesTitle');
  items.push(
    !lines.length
      ? item(routes, 'status-neutral', noData, t('dades.mhLoading'))
      : without.length
        ? item(routes, 'status-warning', `${lines.length - without.length}/${lines.length}`, t('dades.mhRoutesMissing', { lines: without.map((l) => l.code).join(', ') }))
        : item(routes, 'status-success', `${lines.length}/${lines.length}`, t('dades.mhRoutesOk')),
  );
  const n = typeof m.vehicleCount === 'number' && Number.isFinite(m.vehicleCount) ? m.vehicleCount : (m.vehicles ?? []).length;
  items.push(item(t('dades.movColBuses'), n > 0 ? 'status-success' : 'status-neutral', String(n), t(n > 0 ? 'dades.mhBusesDesc' : 'dades.mhBusesNone')));
  items.push(item(t('dades.rhTierTitle'), 'status-neutral', t('tier.predicted'), t('tier.method.stop_predictions')));
  return panel(items, { threeColumns: true });
}

/** What the feed gives now: vehicles on the map, or only predictions when it sends no positions. */
function vehiclesItem(mode: string | undefined, f: NonNullable<NetworkOperator['feed']>): Item {
  const kind = mode === 'bus' ? 'Buses' : mode === 'tram' ? 'Trams' : 'Trains';
  if (f.positions === false) {
    const trips = Number(f.tripsNow) || 0;
    return item(t('dades.rhTripsTitle'), trips > 0 ? 'status-success' : 'status-neutral', String(trips), t('dades.rhTripsDesc'));
  }
  const n = Number(f.vehiclesNow) || 0;
  return n > 0
    ? item(t(`dades.rh${kind}Title`), 'status-success', String(n), t(`dades.rh${kind}Desc`, { n }))
    : item(t(`dades.rh${kind}Title`), 'status-neutral', '0', t(`dades.rh${kind}None`));
}

/** A train operator's live feed. */
export function railPanel(op: NetworkOperator, hours: number): Panel {
  const f = op.feed;
  const items: Item[] = [];
  const feedTitle = t('dades.rhFeedTitle');
  if (!f) {
    items.push(item(feedTitle, 'status-neutral', t('dades.rhFeedOff'), t('dades.rhFeedOffDesc')));
  } else {
    const err = f.vehiclesError || f.tripUpdatesError;
    items.push(
      err
        ? item(feedTitle, 'status-danger', t('dades.dhConnCircuitBadge'), t('dades.rhFeedErrDesc', { err }))
        : item(feedTitle, 'status-success', t('dades.rhFeedOk'), t(f.positions === false ? 'dades.rhFeedOkTripsDesc' : 'dades.rhFeedOkDesc')),
    );
    const age = Number(f.fetchAgeSec);
    const max = Number(op.staleAfterSec) || 180;
    const fresh = t('dades.rhFreshTitle');
    items.push(
      Number.isFinite(age)
        ? age <= max
          ? item(fresh, 'status-success', t('dades.dhFreshOkBadge'), t('dades.rhFreshDesc', { n: age, max }))
          : item(fresh, 'status-warning', t('dades.rhFreshLate'), t('dades.rhFreshDesc', { n: age, max }))
        : item(fresh, 'status-neutral', t('dades.gpsNoDataShort'), t('dades.rhFreshNone')),
    );
    items.push(vehiclesItem(op.mode, f));
    const dropped = Number(f.implausibleDropped) || 0;
    items.push(item(t('dades.rhDroppedTitle'), dropped > 0 ? 'status-warning' : 'status-success', String(dropped), t('dades.rhDroppedDesc')));
  }
  const cancelled = op.agencyStats?.cancelled;
  if (typeof cancelled === 'number') {
    // Cancellations describe the service, not our data: shown, not counted as a fault.
    items.push(item(t('dades.allKpiCancelled'), 'status-neutral', String(cancelled), t('dades.rhCancelDesc', { h: hours })));
  }
  items.push(item(t('dades.rhTierTitle'), 'status-success', tk(`tier.${op.tier || 'measured'}`), tk(`tier.method.${op.method}`)));
  return panel(items, { threeColumns: true });
}
