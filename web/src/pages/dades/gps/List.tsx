/** The eight spots with most losses. */
import { For } from 'solid-js';
import type { GapCell } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { LineChip } from './LineChip';
import { gapDuration, vehicleWord } from './model';

interface Props {
  cells: readonly GapCell[];
  selected: GapCell | null;
  agency: string;
  stopMode: boolean;
  rail: boolean;
  onPick: (cell: GapCell) => void;
}

export function GapList(props: Props) {
  return (
    <ol class="gps-gaps-list" id="gps-gaps-list" aria-label={t('dades.gpsListAria')}>
      <For each={props.cells.slice(0, 8)}>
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
                  {cell.vehicles} {vehicleWord(cell.vehicles, props.stopMode, props.rail)} · {t('dades.gpsListMedian', { val: gapDuration(cell.medianGapSec) })}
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
  );
}
