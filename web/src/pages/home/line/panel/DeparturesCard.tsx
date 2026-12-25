/** "Next departures" of the chosen stop; on a train line the station board and its trains. */
import { createMemo, For, Show } from 'solid-js';
import { stopId, type LineData, type Vehicle } from '../../../../shared/api/line';
import { t } from '../../../../shared/i18n/runtime';
import { creditText } from '../../../../shared/i18n/serverText';
import { arrivals, lineView, onVehicles, vehiclesNow } from '../../state/line';
import { activeLine, direction } from '../../state/route';
import { useLine } from './LineBanner';
import { delayWords, type BoardDeparture } from './departureModel';
import { DepartureRows } from './DepartureRows';
import { LaterDepartures } from './LaterDepartures';
import { resolveVehicle } from './resolve';
import { operatorText, type Station, type StationSignal } from './station';
import { held } from '../../../../shared/ui/held';
import { noneSoon } from '../../../../shared/laterDay';
import { ServiceNote, whyNone } from '../../../../shared/ui/ServiceNote';
import { StopNotices } from '../../../../shared/ui/StopNotices';
import { occupancyView, type TrainUnit } from '../../../../shared/occupancy';
import { isPredictedPosition } from '../../../../shared/vehicles';

const BOARD = 5;

interface Train extends Vehicle {
  platform?: string;
  ageSec?: number | null;
  currentStatus?: string;
  delaySource?: string;
  delayStatus?: string;
  delayBadgeText?: string;
  unit?: TrainUnit | null;
}

interface Turnaround {
  fromDestination?: string;
  terminusName?: string;
  etaMinutes?: number;
  etaTime?: string;
}

/** '' when the operator does not say when it was. */
function ageText(data: LineData, seconds: unknown): string {
  const n = Number(seconds);
  if (seconds === null || !Number.isFinite(n)) return '';
  return n < 60 ? operatorText(data, 'rail.ageSec', { n: Math.round(n) }) : operatorText(data, 'rail.ageMin', { n: Math.round(n / 60) });
}

/** The vehicles of the line now, under the station's departures. */
function TrainsOnLine(props: { station: Station }) {
  const data = () => props.station.data;
  const rail = () => (data().railData ?? {}) as { staleTrains?: number; attribution?: string; feedDown?: boolean };
  const trains = createMemo(() => ((data().activeBuses ?? []) as Train[]).filter((b) => b && !b.isGhostVehicle));
  const stale = () => Number(rail().staleTrains) || 0;
  const turnaround = () => (trains().length === 0 ? data().turnaround as Turnaround | undefined : undefined);
  const age = (b: Train) => {
    const text = ageText(data(), b.ageSec);
    return text && t(isPredictedPosition(b['positionSource']) ? 'rail.positionPred' : 'rail.position', { age: text });
  };
  const chip = (b: Train) => {
    const cls = b.delayStatus === 'delayed' ? (Number(b.delayMins) > 15 ? 'chip-severe' : 'chip-late')
      : b.delayStatus === 'on_time' || b.delayStatus === 'early' ? 'chip-on-time' : 'chip-neutral chip-plain';
    return <span class={`chip ${cls}`}>{delayWords(b) || operatorText(data(), 'rail.noDelay')}</span>;
  };
  return (
    <>
      <h4 class="rail-section-title">{operatorText(data(), 'rail.trainsOnLine', { n: trains().length })}</h4>
      <Show when={trains().length === 0}>
        <p class="rail-departures-note">
          {rail().feedDown ? t('rail.feedDown') : operatorText(data(), 'rail.listNone')}
          {stale() > 0 ? operatorText(data(), stale() === 1 ? 'rail.staleOne' : 'rail.staleMany', { n: stale() }) : ''}
        </p>
        <Show when={turnaround()}>
          {(ta) => (
            <div class="rail-turnaround-hint" role="status">
              <div class="rail-train-main">
                <strong>↩ {operatorText(data(), 'rail.turnaroundTitle')}</strong>
                <span class="rail-train-sub">
                  {operatorText(data(), 'rail.turnaroundSub', { dest: ta().fromDestination || '--', terminus: ta().terminusName || '--', mins: ta().etaMinutes ?? 0, time: ta().etaTime || '--' })}
                </span>
              </div>
              <span class="chip chip-neutral chip-plain">{operatorText(data(), 'rail.turnaroundChip', { mins: ta().etaMinutes ?? 0 })}</span>
            </div>
          )}
        </Show>
      </Show>
      <For each={trains()}>
        {(b) => (
          <div class="rail-train-row">
            <div class="rail-train-main">
              <strong>
                {b.toStop ? operatorText(data(), b.currentStatus === 'STOPPED_AT' ? 'rail.at' : 'rail.toward', { name: b.toStop }) : operatorText(data(), 'rail.noStation')}
                {b.platform ? ` · ${t('dep.platform', { n: b.platform })}` : ''}
              </strong>
              <span class="rail-train-sub">
                {[b.destination ? operatorText(data(), 'rail.dest', { name: b.destination }) : '', age(b), b.delaySource === 'timetable' ? operatorText(data(), 'rail.delayTimetable') : ''].filter(Boolean).join(' · ')}
              </span>
              <Show when={occupancyView(b.unit)}>
                {(occ) => (
                  <div class="occ-cars" aria-label={occ().title}>
                    <span class={`occ-chip ${occ().className}`} title={occ().title}>{occ().shortText}</span>
                    <For each={occ().cars}>
                      {(c) => (
                        <span class={`occ-car ${c.className}`} title={c.title}>
                          {c.car}{c.percent !== null ? ` ${c.percent}%` : ''}
                        </span>
                      )}
                    </For>
                  </div>
                )}
              </Show>
            </div>
            {chip(b)}
          </div>
        )}
      </For>
      <Show when={rail().attribution}><p class="rail-departures-note nerd-only">{creditText(rail().attribution ?? '')}</p></Show>
    </>
  );
}

/** Rows with their text hidden: the card has its size before the answer is in. */
function Placeholders(props: { count: number }) {
  return (
    <For each={Array.from({ length: props.count }, (_, i) => i)}>
      {() => (
        <div class="departure-item" aria-hidden="true" style={{ visibility: 'hidden' }}>
          <div class="dep-time-group">
            <div class="dep-time-row"><span class="dep-clock">--:--</span></div>
            <div class="dep-time-sub"><span>&nbsp;</span></div>
          </div>
          <div class="dep-status"><span class="dep-mins">-- min</span><span class="dep-delay-pill">&nbsp;</span></div>
        </div>
      )}
    </For>
  );
}

export function DeparturesCard(props: { station: StationSignal }) {
  const { data } = useLine();
  const onStation = () => arrivals().status === 'station';
  const station = () => (onStation() ? props.station() : null);
  const board = held(station);
  /** Null while the board is on its way. */
  const departures = createMemo((): BoardDeparture[] | null => {
    const state = arrivals();
    if (state.status === 'ready') return (state.eta.upcomingDepartures ?? []).slice(0, BOARD) as BoardDeparture[];
    if (state.status === 'failed') return [];
    const at = station();
    if (at) return at.departures ? at.departures.slice(0, BOARD) : at.failed ? [] : null;
    return null;
  });
  const rows = held(departures);
  /** Without times the big card above already says why. */
  const note = () => {
    const state = arrivals();
    if (state.status === 'ready') return { holiday: state.eta.holiday };
    const service = station()?.service;
    return departures()?.length || !whyNone(service) ? service : { holiday: service?.holiday };
  };
  const title = () => {
    const at = station();
    if (!at) return t('dep.nextTitle');
    return at.stop.name ? operatorText(at.data, 'rail.departuresAt', { name: at.stop.name }) : operatorText(at.data, 'rail.trainsNow');
  };
  const badge = () => {
    const list = departures();
    if (!list) return '...';
    if (arrivals().status === 'failed' || station()?.failed || station()?.service?.sourceDown) return '—';
    if (station() && !list.length) return '0';
    return t(list.length === 1 ? 'dep.countOne' : 'dep.count', { n: list.length });
  };
  const target = () => {
    const state = arrivals();
    return state.stop;
  };
  // Positions move between refreshes: which departure has a vehicle is asked of the newest.
  let vehicles = vehiclesNow();
  onVehicles((next) => { vehicles = next; });
  const resolve = (dep: BoardDeparture, index: number) => {
    const view = lineView();
    if (!view) return null;
    const at = target();
    return resolveVehicle(dep, { stopId: at ? stopId(at) : null, index }, view.data.activeBuses ?? vehicles, view.stops);
  };
  const cancelled = () => {
    const at = target();
    return !onStation() && Boolean(data()?.stops?.find((s) => stopId(s) === (at ? stopId(at) : ''))?.isCancelled ?? at?.isCancelled);
  };

  return (
    <div class="departures-card" data-workspace-card="departures">
      <div class="card-title-group">
        <h3 class="card-title">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><circle cx="12" cy="12" r="10" /><polyline points="12 6 12 12 16 14" /></svg>
          <span id="departures-card-title">{title()}</span>
        </h3>
        <span class="dep-type-badge" id="dep-count-badge">{badge()}</span>
      </div>
      <div class="departures-list" id="departures-list-container" tabindex="0" role="region" aria-labelledby="departures-card-title">
        <Show
          when={departures()}
          fallback={(
            <>
              <div class="departures-loading-placeholder">
                <span class="loading-spinner-inline" /> {t('stop.loadDepartures')}
              </div>
              <Placeholders count={BOARD - 1} />
            </>
          )}
        >
          <Show when={cancelled()}>
            <div class="cancelled-stop-banner">
              <span class="cancelled-stop-banner-icon">⚠️</span>
              <div><strong>{t('dep.cancelledTitle')}</strong> {t('dep.cancelledText')}</div>
            </div>
          </Show>
          <StopNotices list={station()?.service?.stopNotices} />
          <Show
            when={rows().length}
            fallback={(
              <Show when={station()} fallback={<div class="departure-item departure-item--empty">{t(arrivals().status === 'failed' ? 'inspect.fetchError' : 'dep.none')}</div>}>
                <p class="rail-departures-note">{board().service?.sourceDown ? t('stop.noAnswer') : board().service?.laterDepartures?.length ? noneSoon(board().service) : operatorText(board().data, board().failed ? 'rail.departuresError' : 'rail.noDepartures')}</p>
              </Show>
            )}
          >
            <DepartureRows
              departures={rows()}
              stopId={target() ? stopId(target()) : null}
              lineId={activeLine()}
              destinations={String(direction()) === 'both' || data()?.direction === 'both'}
              resolve={resolve}
            />
          </Show>
          <ServiceNote of={note()} />
          <LaterDepartures of={station()?.service} stopId={target() ? stopId(target()) : null} destinations most={BOARD} />
          <Show when={station()}><TrainsOnLine station={board()} /></Show>
        </Show>
      </div>
    </div>
  );
}
