/** The spots with most losses; the first ones carry the same number on the map. */
import { createSignal, For, Show } from 'solid-js';
import type { GapCell } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { LineChip } from './LineChip';
import { vehicleWord } from './model';

const FEW = 5;
const MANY = 15;

interface Props {
  cells: readonly GapCell[];
  selected: GapCell | null;
  agency: string;
  stopMode: boolean;
  rail: boolean;
  onPick: (cell: GapCell) => void;
}

export function GapList(props: Props) {
  const [all, setAll] = createSignal(false);
  return (
    <Show when={props.cells.length}>
    <h4 class="gps-bus-title" id="gps-gaps-list-title">{t('dades.gpsListTitle')}</h4>
    <ol class="gps-gaps-list" id="gps-gaps-list" aria-labelledby="gps-gaps-list-title">
      <For each={props.cells.slice(0, all() ? MANY : FEW)}>
        {(cell, index) => (
          <li>
            <button
              type="button"
              class={['gps-gaps-item', { active: props.selected === cell }]}
              data-gps-cell={index()}
              onClick={() => props.onPick(cell)}
            >
              <span class={['gps-gaps-rank', { recurrent: cell.recurrent }]}>{index() + 1}</span>
              <span class="gps-gaps-item-main">
                <strong>{cell.stopName ? t('dades.gpsNearStop', { stop: cell.stopName }) : t('dades.gpsListNoNearStop')}</strong>
                <span>
                  <For each={cell.lines}>{(code) => <><LineChip code={code} agency={props.agency} />{' '}</>}</For>
                  <span class="gps-gaps-item-who">{cell.vehicles} {vehicleWord(cell.vehicles, props.stopMode, props.rail)}</span>
                </span>
              </span>
              <span class="gps-gaps-item-count">
                {cell.count}
                <small>{cell.count === 1 ? t('dades.gpsLossOne') : t('dades.gpsLossMany')}</small>
              </span>
            </button>
          </li>
        )}
      </For>
    </ol>
    <Show when={props.cells.length > FEW}>
      <button type="button" class="pill gps-more" data-gps-more="spots" aria-expanded={all() ? 'true' : 'false'} onClick={() => setAll(!all())}>
        {t(all() ? 'dades.gpsLess' : 'dades.gpsMore')}
      </button>
    </Show>
    </Show>
  );
}
