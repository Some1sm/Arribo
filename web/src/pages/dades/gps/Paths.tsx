/** One row per loss at the spot: which bus, when, how long and the street it drove. */
import { For, Show } from 'solid-js';
import type { GapPath } from '../../../shared/api/gaps';
import { locale, t } from '../../../shared/i18n/runtime';
import { drawable } from './extras';
import { LineChip } from './LineChip';
import { gapDuration } from './model';

export interface PathsState {
  found: readonly GapPath[];
  failed: boolean;
}

const clock = (ts: number | undefined) =>
  typeof ts === 'number' && Number.isFinite(ts)
    ? new Date(ts).toLocaleTimeString(locale(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit' })
    : '';

function Row(props: { path: GapPath; picked: number | null; onPick: (id: number) => void }) {
  const p = () => props.path;
  const what = () => {
    if (!Array.isArray(p().path)) return t('dades.gpsPathNotPlaced');
    return drawable(p()) ? `${p().lengthM} m` : t('dades.gpsPathStopped');
  };
  const inner = () => (
    <>
      <LineChip code={p().lineCode} agency="mataro" />
      <span>
        {p().vehicleId ? `${p().vehicleId} · ` : ''}
        {clock(p().lostTs)} · {gapDuration(p().gapSec)}
      </span>
      <b>{what()}</b>
    </>
  );
  return (
    <li>
      <Show when={drawable(p())} fallback={<span>{inner()}</span>}>
        <button type="button" class={{ active: props.picked === p().id }} data-gps-path={p().id} onClick={() => props.onPick(p().id)}>
          {inner()}
        </button>
      </Show>
    </li>
  );
}

/** `state` is undefined while the route is being searched. */
export function Paths(props: { state: PathsState | undefined; picked: number | null; onPick: (id: number) => void }) {
  const rows = () => [...(props.state?.found ?? [])].sort((a, b) => (b.lostTs || 0) - (a.lostTs || 0));
  const hint = () => {
    const found = props.state?.found ?? [];
    if (found.some(drawable)) return t('dades.gpsPathHint');
    return found.some((p) => Array.isArray(p.path)) ? '' : t('dades.gpsPathNotFound');
  };
  return (
    <div class="gps-gaps-popup-route" data-gps-route>
      <Show when={props.state} fallback={<p>{t('dades.gpsSearchingRoute')}</p>}>
        {(state) => (
          <Show when={rows().length} fallback={<p>{state().failed ? t('dades.gpsPathLoadError') : t('dades.gpsPathNotFound')}</p>}>
            <ul class="gps-gaps-popup-paths">
              <For each={rows()}>{(path) => <Row path={path} picked={props.picked} onPick={props.onPick} />}</For>
            </ul>
            <Show when={hint()}>
              <p>{hint()}</p>
            </Show>
          </Show>
        )}
      </Show>
    </div>
  );
}
