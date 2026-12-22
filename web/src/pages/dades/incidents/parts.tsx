/** Pieces the three incident tables and the trips list share. */
import { Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import type { LineColors } from '../common/colors';
import { busNumber, stopHref } from './model';

export function LineBadge(props: { code: string; colors: LineColors; class?: string }) {
  return (
    <span class={props.class ?? 'inc-line-badge'} style={props.colors.chip(props.code)}>
      {props.code}
    </span>
  );
}

export function BusBadge(props: { id: string | undefined }) {
  return (
    <Show when={busNumber(props.id)}>
      <span class="bus-id-badge" title={t('dades.incVehBadgeTitle', { id: props.id! })}>[ #{busNumber(props.id)} ]</span>
    </Show>
  );
}

export function LocateButton(props: { line: string; stop: string; stopId?: string | undefined; label: string; title?: string }) {
  return (
    <button
      type="button"
      class="btn-locate-incident-stop"
      data-locate-line={props.line}
      data-locate-stop={props.stop}
      data-locate-stop-id={props.stopId}
      title={props.title}
      onClick={() => {
        window.location.href = stopHref(props.line, props.stopId || props.stop);
      }}
    >
      <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
        <polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6" />
        <line x1="8" y1="2" x2="8" y2="18" />
        <line x1="16" y1="6" x2="16" y2="22" />
      </svg>
      <span>{props.label}</span>
    </button>
  );
}

export interface InspectTarget {
  line: string;
  stop: string;
  vehicle: string;
  at: number;
}

export function InspectButton(props: InspectTarget & { onInspect: (target: InspectTarget) => void; title: string }) {
  return (
    <button
      type="button"
      class="btn-investigate-incident"
      data-investigate-line={props.line}
      data-investigate-stop={props.stop}
      data-investigate-vehicle={props.vehicle}
      data-investigate-at={props.at}
      title={props.title}
      onClick={() => props.onInspect({ line: props.line, stop: props.stop, vehicle: props.vehicle, at: props.at })}
    >
      <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
        <circle cx="11" cy="11" r="7" />
        <line x1="21" y1="21" x2="16.7" y2="16.7" />
        <line x1="11" y1="8" x2="11" y2="14" />
        <line x1="8" y1="11" x2="14" y2="11" />
      </svg>
      <span>{t('dades.incBtnInv')}</span>
    </button>
  );
}

export function CopyIcon() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
      <rect x="9" y="9" width="13" height="13" rx="2" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </svg>
  );
}
