/** How the losses are counted: folded, for whoever wants to know. */
import { Show } from 'solid-js';
import type { GpsGaps } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { notCounted } from './model';

export function HowCounted(props: { data: GpsGaps | null | undefined; stopMode: boolean; rail: boolean }) {
  const fleet = () => ({ inService: props.data?.fleet?.inService ?? 0, withoutLoss: props.data?.fleet?.withoutLoss ?? 0 });
  return (
    <details class="op-source gps-how" id="gps-gaps-how">
      <summary>{t('dades.gpsHowTitle')}</summary>
      <Show when={!props.stopMode}>
        <p>{t(props.rail ? 'dades.gpsHowSpotRail' : 'dades.gpsHowSpot')}</p>
      </Show>
      <Show when={props.data && notCounted(props.data)}>{(text) => <p>{text()}</p>}</Show>
      <Show when={props.data?.buses?.length}>
        <p id="gps-gaps-buses-foot">{t(props.rail ? 'dades.gpsTrainFoot' : 'dades.gpsBusFoot', fleet())}</p>
      </Show>
      <p class="dades-all-only">{t('dades.gpsTrainsNote')}</p>
    </details>
  );
}
