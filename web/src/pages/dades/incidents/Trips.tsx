/** Expeditions and trajectories: each delayed trip stop by stop, and how it ended. */
import { For, Show } from 'solid-js';
import type { IncidentTrip, TripStop } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import type { LineColors } from '../common/colors';
import { afterStop, signedMin } from '../common/text';
import { LineBadge } from '../common/LineBadge';
import { BusBadge, LocateButton } from './parts';
import { Rich } from '../common/Rich';

function endLabel(reason: string | undefined): string {
  switch (reason) {
    case 'end_of_line': return t('dades.endEndOfLine');
    case 'recovered': return t('dades.endRecovered');
    case 'trip_change': return t('dades.endTripChange');
    case 'relinked': return t('dades.endRelinked');
    case 'deadhead_return': return t('dades.endDeadhead');
    case 'backward_leg': return t('dades.endBackward');
    case 'signal_lost': return t('dades.endSignalLost');
    case 'ongoing': return t('dades.endOngoing');
    default: return '';
  }
}

const stopsOf = (trip: IncidentTrip): TripStop[] =>
  trip.stopProgression?.length ? trip.stopProgression : (trip.stopsTraversed ?? []).map((stopName) => ({ stopName, delayMins: null }));

function Step(props: { stop: TripStop }) {
  const s = () => props.stop;
  const mins = () => s().delayMins;
  const plus = () => ((mins() ?? 0) > 0 ? `+${mins()}` : String(mins()));
  const chip = () =>
    s().isRecovered ? 'delay-low' : s().belowThreshold ? 'delay-ok' : (mins() ?? 0) >= 10 ? 'delay-high' : 'delay-mid';
  const node = () => (s().isRecovered ? 'recovered' : s().belowThreshold ? 'ok' : (mins() ?? 0) >= 10 ? 'critical' : 'delayed');
  const title = () =>
    mins() === null
      ? s().stopName
      : `${s().stopName} (${s().isRecovered ? t('dades.dhConnRecoveredBadge') : t('dades.invColDelay')}: ${signedMin(mins())})`;
  return (
    <span class={['stop-step', { 'is-recovered': s().isRecovered, 'is-below-threshold': s().belowThreshold && !s().isRecovered }]} title={title()}>
      <span class={['stop-node', node()]} />
      <span class="stop-name">{s().stopName}</span>
      <Show when={mins() !== null}>
        <span class={['delay-chip', chip()]}>
          {plus()}m{s().isRecovered ? ' ✓' : ''}
        </span>
      </Show>
    </span>
  );
}

function Notes(props: { trip: IncidentTrip }) {
  return (
    <>
      <Show when={props.trip.relink}>
        {(r) => (
          <div class="inc-trip-warn-note">
            {t('dades.incTripRelinkNote', { stop: r().stopName, before: r().delayBefore, after: r().delayAfter })}
          </div>
        )}
      </Show>
      <Show when={props.trip.backwardLeg}>
        {(b) => (
          <div class="trajectory-note">
            {t('dades.incTripBackwardNote', { after: afterStop(b().lastServedStop), steps: b().stepsBack, lowest: b().lowestStop })}
          </div>
        )}
      </Show>
      <Show when={props.trip.deadhead}>
        {(d) => (
          <div class="inc-trip-warn-note">
            {t('dades.incTripDeadheadNote', {
              after: afterStop(d().lastServedStop),
              resume: d().resumeStop,
              ret: d().returnMinutes,
              towards: d().towards,
              opp: d().oppositeTripMinutes,
            })}
          </div>
        )}
      </Show>
    </>
  );
}

function TripCard(props: { trip: IncidentTrip; colors: LineColors }) {
  const trip = () => props.trip;
  const typeClass = () =>
    trip().incidentType === 'maintenance' || trip().incidentType === 'trip_relink'
      ? 'incident-badge-maintenance'
      : trip().isMovingTraffic ? 'incident-badge-traffic' : 'incident-badge-layover';
  const typeLabel = () =>
    trip().incidentType === 'maintenance' ? t('dades.diagOffHours')
    : trip().incidentType === 'trip_relink' ? t('dades.invRelinkTitle')
    : trip().isMovingTraffic ? t('dades.typeMoving') : t('dades.typeHolding');
  const kind = () =>
    trip().incidentType === 'maintenance'
      ? t('dades.incTripMaint')
      : trip().isMovingTraffic ? t('dades.incTripMoving', { n: trip().stopsCount ?? 0 }) : t('dades.incTripStopped');
  const stops = () => stopsOf(trip());
  return (
    <div class="trip-card">
      <div class="inc-trip-header">
        <div class="inc-trip-header-group">
          <LineBadge code={trip().lineCode} colors={props.colors} class="inc-trip-line-badge" />
          <strong class="inc-trip-head-title">{t('dades.incTripHead', { start: trip().startTime ?? '' })}</strong>
          <BusBadge id={trip().vehicleId} />
          <span class="inc-trip-dur">{t('dades.incTripDur', { min: trip().durationMinutes || 1 })}</span>
        </div>
        <div class="inc-trip-header-group">
          <span class={[typeClass(), 'inc-trip-type-badge']}>{typeLabel()}</span>
          <span class="inc-trip-max-badge">{t('dades.incTripMax', { d: trip().maxDelayMins ?? 0 })}</span>
        </div>
      </div>
      <div class="trip-trajectory-flow">
        <span class="inc-trip-traj-label">{t('dades.incTripTraj')}</span>
        <For each={stops()}>
          {(stop, index) => (
            <>
              <Step stop={stop} />
              <Show when={index() < stops().length - 1}>
                <span class="step-arrow">→</span>
              </Show>
            </>
          )}
        </For>
        <Show when={endLabel(trip().endReason)}>
          <span class={['trajectory-end', { 'is-recovered': trip().endReason === 'recovered' }]}>{endLabel(trip().endReason)}</span>
        </Show>
      </div>
      <Notes trip={trip()} />
      <div class="inc-trip-footer">
        <div>
          <span>{t('dades.incTripFooter', { n: trip().sampleCount ?? 0, kind: kind() })}</span>
        </div>
        <Show when={trip().incidentType !== 'maintenance'}>
          <LocateButton
            line={trip().lineCode}
            stop={trip().firstStop || trip().stopsTraversed?.[0] || ''}
            title={t('dades.incLocateTip')}
            label={t('dades.incViewStop')}
          />
        </Show>
      </div>
    </div>
  );
}

function Explainer() {
  return (
    <div class="inc-trips-explainer">
      <div class="inc-trips-explainer-row">
        <div class="inc-trips-explainer-body">
          <div class="inc-trips-explainer-title">{t('dades.incTripsHowTitle')}</div>
          <div class="inc-trips-explainer-intro"><Rich text={t('dades.incTripsHowIntro')} /></div>
          <div class="inc-trips-cards-grid">
            <div class="inc-trips-card">
              <strong class="inc-trips-card-title">{t('dades.incTripsCard1Title')}</strong>
              {t('dades.incTripsCard1Text')}
            </div>
            <div class="inc-trips-card">
              <strong class="inc-trips-card-title">{t('dades.incTripsCard2Title')}</strong>
              {t('dades.incTripsCard2Text')}
            </div>
            <div class="inc-trips-card">
              <strong class="inc-trips-card-title">{t('dades.incTripsCard3Title')}</strong>
              {t('dades.incTripsCard3Text')}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

export function TripsSection(props: { trips: readonly IncidentTrip[]; colors: LineColors }) {
  return (
    <>
      <Explainer />
      <Show when={props.trips.length} fallback={<div class="inc-empty-box-lg">{t('dades.incTripsEmpty')}</div>}>
        <div class="inc-trips-list">
          <For each={props.trips}>{(trip) => <TripCard trip={trip} colors={props.colors} />}</For>
        </div>
      </Show>
    </>
  );
}
