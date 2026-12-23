/** The trips-tab card that describes the same episode, with a way there. */
import { For, Show } from 'solid-js';
import type { IncidentTrip, TripStop } from '../../../../shared/api/gaps';
import { t } from '../../../../shared/i18n/runtime';
import { codeOf } from '../../common/colors';
import { madridClock, signedMin } from '../../common/text';
import { outcomeOf } from './model';

export function TripCard(props: { trip: IncidentTrip; onTrips: () => void }) {
  const trip = () => props.trip;
  const stops = (): TripStop[] =>
    trip().stopProgression?.length
      ? trip().stopProgression!
      : (trip().stopsTraversed ?? []).map((stopName) => ({ stopName, delayMins: null }));
  const meta = () => {
    const end = madridClock(trip().endMomentTs);
    return t('dades.matchTripMeta', {
      line: codeOf(trip().lineCode),
      bus: trip().vehicleId ?? '',
      start: trip().startTime || '',
      end: end ? t('dades.matchTripEnd', { time: end }) : '',
      n: trip().sampleCount || 0,
    });
  };
  const title = (stop: TripStop) =>
    stop.delayMins === null
      ? stop.stopName
      : `${stop.stopName} (${stop.isRecovered ? t('dades.dhConnRecoveredBadge') : t('dades.invColDelay')}: ${signedMin(stop.delayMins)})`;
  return (
    <div class="drilldown-trip-card">
      <div class="drilldown-trip-head">
        <span class="drilldown-trip-label">{t('dades.matchTripLabel')}</span>
        <span class="drilldown-trip-meta">{meta()}</span>
      </div>
      <div class="drilldown-trip-flow">
        <Show when={stops().length} fallback={<span class="u-text-muted">{t('dades.matchTripNoStops')}</span>}>
          <For each={stops()}>
            {(stop, index) => (
              <>
                <span class={['drilldown-trip-stop', { 'is-recovered': stop.isRecovered }]} title={title(stop)}>
                  {stop.stopName}
                  <Show when={stop.delayMins !== null}>
                    <span class={['drilldown-trip-delay', stop.isRecovered ? 'is-recovered' : stop.delayMins! >= 10 ? 'is-high' : 'is-mid']}>
                      {signedMin(stop.delayMins, 'm')}
                      {stop.isRecovered ? ' ✓' : ''}
                    </span>
                  </Show>
                </span>
                <Show when={index() < stops().length - 1}>
                  <span class="drilldown-trip-arrow">→</span>
                </Show>
              </>
            )}
          </For>
        </Show>
      </div>
      <Show when={outcomeOf(trip())}>
        <p class="drilldown-trip-outcome">{outcomeOf(trip())}</p>
      </Show>
      <button type="button" class="btn-locate-incident-stop" data-incident-tab="trips" title={t('dades.matchTripBtnTitle')} onClick={() => props.onTrips()}>
        <span>{t('dades.matchTripBtn')}</span>
      </button>
    </div>
  );
}
