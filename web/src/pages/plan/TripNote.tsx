/** Over the routes: how the chosen trip goes, or why it is gone. */
import { Show } from 'solid-js';
import { t } from '../../shared/i18n/runtime';
import type { TripState } from './follow';
import { fmtClock } from './format';

export function tripWords(state: TripState): string {
  if (state.kind === 'left') return t('plan.tripLeft', { time: fmtClock(state.at) });
  const line = state.leg.lineCode;
  if (state.kind === 'canceled') return t('plan.tripCanceled', { line, time: state.leg.departureTime ?? fmtClock(state.leg.boardAt) });
  return t('plan.tripMissed', { line, stop: state.leg.fromStop.name });
}

export function TripNote(props: { state: TripState; onSearch: () => void }) {
  const from = () => (props.state.kind === 'left' ? null : props.state.from);
  return (
    <div class={['plan-trip-note', { 'is-trouble': props.state.kind !== 'left' }]} role="status">
      <p class="plan-trip-note-text">{tripWords(props.state)}</p>
      <button type="button" class={['btn', props.state.kind === 'left' ? 'btn-secondary' : 'btn-primary', 'btn-sm']} onClick={() => props.onSearch()}>
        <Show when={from()} fallback={t('plan.searchAgain')}>{(at) => t('plan.searchAgainFrom', { stop: at().stop.name })}</Show>
      </button>
    </div>
  );
}
