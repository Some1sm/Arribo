/** The selected spot, beside the map. */
import { createEffect, createSignal, For, Show } from 'solid-js';
import type { GapCell, GapPasses, GapPath } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { drawable, type Drawable, type SpotExtras } from './extras';
import { LineChip } from './LineChip';
import { gapDuration, lastSeen, regainMetres, vehicleWord } from './model';
import { Passes } from './Passes';
import { Paths, type PathsState } from './Paths';

interface Props {
  cell: GapCell;
  days: number;
  agency: string;
  stopMode: boolean;
  rail: boolean;
  extras: SpotExtras;
  onClose: () => void;
  onPaths: (cell: GapCell, paths: Drawable[]) => void;
  onHighlight: (id: number | null) => void;
}

export function GapDetail(props: Props) {
  const [paths, setPaths] = createSignal<PathsState>();
  const [passes, setPasses] = createSignal<GapPasses | null>();
  const [picked, setPicked] = createSignal<number | null>(null);
  const mataro = () => props.agency === 'mataro';

  createEffect(
    () => ({ cell: props.cell, mataro: mataro(), days: props.days }),
    ({ cell, mataro: here, days }) => {
      setPaths(undefined);
      setPasses(undefined);
      setPicked(null);
      if (!here) return;
      const ids = cell.gapIds ?? [];
      // A rejection means another spot is being asked for.
      props.extras.paths(ids).then(
        (answer) => {
          setPaths(answer);
          props.onPaths(cell, answer.found.filter(drawable));
        },
        () => {},
      );
      if (ids.length) props.extras.passes(days, ids).then(setPasses, () => {});
    },
  );

  const pick = (id: number) => {
    const next = picked() === id ? null : id;
    setPicked(next);
    props.onHighlight(next);
  };
  const back = () => regainMetres(props.cell);
  const named = (p: readonly GapPath[] | undefined) => Boolean(p?.length);

  return (
    <div class="gps-gaps-popup">
      <div class="gps-gaps-popup-head">
        <strong>{props.cell.stopName ? t('dades.gpsNearStop', { stop: props.cell.stopName }) : t('dades.gpsNoNearStop')}</strong>
        <span class={['gps-gaps-popup-tag', { recurrent: props.cell.recurrent }]}>
          {props.cell.recurrent ? t('dades.gpsTagRecurrent') : t('dades.gpsTagSingle')}
        </span>
      </div>
      <button type="button" class="btn-icon gps-gaps-detail-close" data-gps-close aria-label={t('dades.gpsCloseDetail')} onClick={() => props.onClose()}>
        ×
      </button>
      <dl class="gps-gaps-popup-stats">
        <dt>{t('dades.gpsDtLosses')}</dt>
        <dd>{props.cell.count} · {props.cell.vehicles} {vehicleWord(props.cell.vehicles, props.stopMode, props.rail)}</dd>
        <dt>{t('dades.gpsDtNoSignal')}</dt>
        <dd>{gapDuration(props.cell.medianGapSec)}{props.cell.count > 1 ? t('dades.gpsMedianSuffix') : ''}</dd>
        <Show when={props.cell.count > 1}>
          <dt>{t('dades.gpsDtLongest')}</dt>
          <dd>{gapDuration(props.cell.maxGapSec)}</dd>
        </Show>
        <Show when={!props.stopMode}>
          <dt>{t('dades.gpsDtRegains')}</dt>
          <dd>{back() !== null ? t('dades.gpsRegainsM', { m: back()! }) : '—'}</dd>
        </Show>
        <dt>{t('dades.gpsDtLast')}</dt>
        <dd>{lastSeen(props.cell.lastTs)}</dd>
      </dl>
      {/* The path rows name every line, so the chips go once there are rows. */}
      <div class="gps-gaps-popup-lines" hidden={named(paths()?.found)}>
        <For each={props.cell.lines}>{(code) => <LineChip code={code} agency={props.agency} />}</For>
      </div>
      <Show when={mataro()}>
        <Paths state={paths()} picked={picked()} onPick={pick} />
        <Show when={props.cell.gapIds?.length}>
          <Passes data={passes()} days={props.days} count={props.cell.count} asked={props.cell.gapIds?.length ?? 0} />
        </Show>
      </Show>
    </div>
  );
}
