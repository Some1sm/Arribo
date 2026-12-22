/** Operator, detection mode, line, hidden buses and the minimum-losses slider. */
import { For } from 'solid-js';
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
  min: number;
  max: number;
  set: (patch: Partial<Choice>) => void;
  onMin: (value: number, released: boolean) => void;
}

const MATARO_LINES = ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8'];

function Pill(props: { on: boolean; label: string; onClick: () => void; mode?: string; line?: string; hide?: string; agency?: string }) {
  return (
    <button
      type="button"
      class={['observatori-pill-btn', { active: props.on }]}
      data-gps-mode={props.mode}
      data-gps-line={props.line}
      data-gps-hide={props.hide}
      data-gps-agency={props.agency}
      aria-pressed={props.on ? 'true' : 'false'}
      onClick={() => props.onClick()}
    >
      {props.label}
    </button>
  );
}

export function GapFilters(props: Props) {
  const supportsStop = () => Boolean(props.agencies.find((a) => a.id === props.agency)?.supportsStopMode) || props.agency === 'moventis';
  const lines = () => (props.agency === 'mataro' ? MATARO_LINES : props.dataLines.slice(0, 18));
  const activeMode = () => (supportsStop() ? props.mode : 'gps');
  const line = () => props.choice.line.toUpperCase();
  return (
    <div class="gps-gaps-filters">
      <div
        class="observatori-mode-toggle-group"
        id="gps-gaps-agency"
        role="group"
        aria-label={t('dades.gpsAgencyAria')}
        hidden={Boolean(props.locked) || props.agencies.length <= 1}
      >
        <For each={props.agencies.filter((a) => SUPPORTED.includes(a.id))}>
          {(a) => <Pill on={a.id === props.agency} agency={a.id} label={a.name} onClick={() => props.set({ agency: a.id })} />}
        </For>
      </div>
      <div class="observatori-mode-toggle-group" id="gps-gaps-mode" role="group" aria-label={t('dades.gpsModeAria')} hidden={!supportsStop()}>
        <Pill on={activeMode() === 'gps'} mode="gps" label={t('dades.gpsModeGps')} onClick={() => props.set({ mode: 'gps', vehicle: '' })} />
        <Pill on={activeMode() === 'stop'} mode="stop" label={t('dades.gpsModeStop')} onClick={() => props.set({ mode: 'stop', vehicle: '' })} />
      </div>
      <div
        class={['observatori-mode-toggle-group', { 'is-dynamic-lines': props.agency !== 'mataro' }]}
        id="gps-gaps-lines"
        role="group"
        aria-label={t('dades.contrastColLine')}
      >
        <Pill on={line() === 'ALL'} line="all" label={t('dades.gpsAllLines')} onClick={() => props.set({ line: 'all', vehicle: '' })} />
        <For each={lines()}>
          {(code) => <Pill on={line() === String(code).toUpperCase()} line={code} label={code} onClick={() => props.set({ line: code, vehicle: '' })} />}
        </For>
      </div>
      <div class="observatori-mode-toggle-group" id="gps-gaps-hide" role="group" aria-label={t('dades.gpsHideAria')} hidden={props.agency !== 'mataro'}>
        <Pill on={props.choice.hide === ''} hide="" label={t('dades.gpsHideAll')} onClick={() => props.set({ hide: '', vehicle: '' })} />
        <Pill on={props.choice.hide === 'suspect'} hide="suspect" label={t('dades.gpsHideSuspect')} onClick={() => props.set({ hide: 'suspect', vehicle: '' })} />
        <Pill on={props.choice.hide === 'watch'} hide="watch" label={t('dades.gpsHideWatch')} onClick={() => props.set({ hide: 'watch', vehicle: '' })} />
      </div>
        <div class="observatori-mode-toggle-group gps-gaps-min" id="gps-gaps-min-group" hidden={props.max < 2}>
          <label for="gps-gaps-min">{t('dades.gpsMinLabel')}</label>
          <input
            type="range"
            id="gps-gaps-min"
            min="1"
            max={props.max}
            step="1"
            value={props.min}
            aria-valuetext={t('dades.gpsMinAria', { n: props.min })}
            onInput={(e) => props.onMin(Number(e.currentTarget.value) || 1, false)}
            onChange={(e) => props.onMin(Number(e.currentTarget.value) || 1, true)}
          />
          <output for="gps-gaps-min" id="gps-gaps-min-value">{props.min}+</output>
        </div>
    </div>
  );
}
