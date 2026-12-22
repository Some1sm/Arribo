/** Operator and line, as in the comparison above; how a loss is detected, where there is a choice. */
import { For, Show } from 'solid-js';
import type { GapAgency } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { SUPPORTED, type Filters as Choice } from './controller';

interface Props {
  choice: Choice;
  locked: string | null;
  agencies: readonly GapAgency[];
  dataLines: readonly string[];
  mode: 'gps' | 'stop';
  agency: string;
  set: (patch: Partial<Choice>) => void;
}

const MATARO_LINES = ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8'];

function Pill(props: { on: boolean; label: string; onClick: () => void; mode: string }) {
  return (
    <button
      type="button"
      class={['observatori-pill-btn', { active: props.on }]}
      data-gps-mode={props.mode}
      aria-pressed={props.on ? 'true' : 'false'}
      onClick={() => props.onClick()}
    >
      {props.label}
    </button>
  );
}

export function GapFilters(props: Props) {
  const supportsStop = () => Boolean(props.agencies.find((a) => a.id === props.agency)?.supportsStopMode) || props.agency === 'moventis';
  const lines = () => (props.agency === 'mataro' ? MATARO_LINES : props.dataLines);
  const activeMode = () => (supportsStop() ? props.mode : 'gps');
  const chosen = (code: string) => props.choice.line.toUpperCase() === code.toUpperCase();
  return (
    <div class="gps-gaps-filters">
      <Show when={!props.locked && props.agencies.length > 1}>
        <label>
          <span>{t('cmp.operator')}</span>
          <select class="cmp-select" id="gps-gaps-agency" onChange={(e) => props.set({ agency: e.currentTarget.value })}>
            <For each={props.agencies.filter((a) => SUPPORTED.includes(a.id))}>
              {(a) => <option value={a.id} selected={a.id === props.agency}>{a.name}</option>}
            </For>
          </select>
        </label>
      </Show>
      <label>
        <span>{t('dades.contrastColLine')}</span>
        <select class="cmp-select" id="gps-gaps-lines" onChange={(e) => props.set({ line: e.currentTarget.value, vehicle: '' })}>
          <option value="all" selected={chosen('all')}>{t('dades.gpsAllLines')}</option>
          <For each={lines()}>{(code) => <option value={code} selected={chosen(code)}>{code}</option>}</For>
        </select>
      </label>
      <div class="observatori-mode-toggle-group" id="gps-gaps-mode" role="group" aria-label={t('dades.gpsModeAria')} hidden={!supportsStop()}>
        <Pill on={activeMode() === 'gps'} mode="gps" label={t('dades.gpsModeGps')} onClick={() => props.set({ mode: 'gps', vehicle: '' })} />
        <Pill on={activeMode() === 'stop'} mode="stop" label={t('dades.gpsModeStop')} onClick={() => props.set({ mode: 'stop', vehicle: '' })} />
      </div>
    </div>
  );
}
