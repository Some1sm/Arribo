/** Which buses lose GPS the most, each compared with the others on its lines. */
import { For, Show } from 'solid-js';
import type { GapBus, GpsGaps } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { dec } from '../common/text';
import { LineChip } from './LineChip';
import { Rich } from '../common/Rich';

function tagOf(bus: GapBus, rail: boolean): [string, string] {
  if (bus.verdict === 'suspect') return ['recurrent', rail ? t('dades.gpsTrainTagSuspect') : t('dades.gpsBusTagSuspect')];
  if (bus.verdict === 'watch') return ['', t('dades.gpsBusTagWatch')];
  return ['calm', bus.verdict === 'normal' ? t('dades.gpsBusTagNormal') : t('dades.gpsBusTagFew')];
}

interface Props {
  data: GpsGaps;
  agency: string;
  rail: boolean;
  picked: string;
  onPick: (vehicle: string) => void;
}

function Row(props: Props & { bus: GapBus }) {
  const b = () => props.bus;
  const on = () => props.picked === b().vehicleId;
  const off = () => (props.data.hidden ?? []).includes(b().vehicleId);
  const tag = () => tagOf(b(), props.rail);
  return (
    <li>
      <button
        type="button"
        class={['gps-bus-row', { active: on(), 'is-hidden': off() }]}
        data-gps-bus={b().vehicleId}
        aria-pressed={on() ? 'true' : 'false'}
        title={off() ? t('dades.gpsBusHiddenTitle') : undefined}
        onClick={() => props.onPick(b().vehicleId)}
      >
        <span class="gps-bus-id" title={b().vehicleId}>{b().vehicleId}</span>
        <span class="gps-bus-head">
          <For each={b().lines}>{(code) => <LineChip code={code} agency={props.agency} />}</For>
          <span class={['gps-gaps-popup-tag', tag()[0]]}>{tag()[1]}</span>
        </span>
        <span class="gps-bus-facts">
          <strong>{b().gaps}</strong> {b().gaps === 1 ? t('dades.gpsLossOne') : t('dades.gpsLossMany')}
          {b().visits ? t('dades.gpsBusInStops', { visits: b().visits!, per100: dec(b().per100) }) : ''}
          <Show when={b().ratio !== null && b().ratio !== undefined}>
            {' · '}
            <span><Rich text={t('dades.gpsBusRatio', { ratio: dec(b().ratio) })} /></span>
          </Show>
          {' · '}
          {props.rail ? t('dades.gpsTrainShared', { pct: b().sharedPct ?? 0 }) : t('dades.gpsBusShared', { pct: b().sharedPct ?? 0 })}
        </span>
      </button>
    </li>
  );
}

export function GapBuses(props: Props) {
  const buses = () => props.data.buses ?? [];
  const fleet = () => ({ inService: props.data.fleet?.inService || 0, withoutLoss: props.data.fleet?.withoutLoss || 0 });
  return (
    <div class="gps-bus-block" id="gps-gaps-buses-block" hidden={!buses().length}>
      <h4 class="gps-bus-title" id="gps-gaps-buses-title">{props.rail ? t('dades.gpsTrainsTitle') : t('dades.gpsBusesTitle')}</h4>
      <p class="gps-bus-intro" id="gps-gaps-buses-intro">{props.rail ? t('dades.gpsTrainsIntro') : t('dades.gpsBusesIntro')}</p>
      <ol class="gps-bus-list" id="gps-gaps-buses" aria-label={t('dades.gpsBusesAria')}>
        <For each={buses().slice(0, 10)}>{(bus) => <Row {...props} bus={bus} />}</For>
      </ol>
      <p class="gps-bus-foot" id="gps-gaps-buses-foot">{props.rail ? t('dades.gpsTrainFoot', fleet()) : t('dades.gpsBusFoot', fleet())}</p>
    </div>
  );
}
