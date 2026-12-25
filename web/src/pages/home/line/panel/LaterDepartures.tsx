/** The next departures of the timetable under a board with nothing in it, today's or another day's. */
import { Show } from 'solid-js';
import type { ServiceToday } from '../../../../shared/api/service';
import { t } from '../../../../shared/i18n/runtime';
import type { BoardDeparture } from './departureModel';
import { DepartureRows } from './DepartureRows';

export function LaterDepartures(props: { of: ServiceToday | null | undefined; stopId: string | null | undefined; destinations: boolean; most?: number }) {
  const rows = () => (props.of?.laterDepartures ?? []).slice(0, props.most) as BoardDeparture[];
  return (
    <Show when={rows().length}>
      <section class="later-departures">
        <h4 class="later-departures-title">{t('later.title')}</h4>
        <Show when={props.of?.laterGap}><p class="service-note" role="note">{t('later.gap')}</p></Show>
        <Show when={rows().some((d) => d.isApproximate)}><p class="service-note" role="note">{t('later.approx')}</p></Show>
        <DepartureRows departures={rows()} stopId={props.stopId} destinations={props.destinations} resolve={() => null} />
      </section>
    </Show>
  );
}
