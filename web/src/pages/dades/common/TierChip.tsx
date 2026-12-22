/** How a figure was obtained: measured, predicted or timetable only. */
import { Show } from 'solid-js';
import type { Tier } from '../../../shared/api/analytics';
import { tk } from './text';

const CHIP: Record<string, string> = { measured: 'chip-live', predicted: 'chip-estimated', timetable: 'chip-scheduled' };
const METHODS = new Set(['gps', 'operator_delay', 'operator_prediction', 'stop_predictions']);

export const tierChipClass = (tier: string) => CHIP[tier] ?? 'chip-live';

export function TierChip(props: { tier: Tier | string | undefined; title?: string; class?: string }) {
  return (
    <Show when={props.tier && CHIP[props.tier] ? props.tier : null}>
      {(tier) => (
        <span class={['chip', 'chip-plain', CHIP[tier()], props.class ?? '']} data-tier={tier()} title={props.title || undefined}>
          {tk(`tier.${tier()}`)}
        </span>
      )}
    </Show>
  );
}

export function MethodLine(props: { method: string | undefined }) {
  const key = () => (props.method === 'operator_gps' ? 'gps' : props.method ?? '');
  return (
    <Show when={METHODS.has(key()) && key() !== 'stop_predictions'}>
      <p class="op-method" data-method={props.method}>{tk(`tier.method.${key()}`)}</p>
    </Show>
  );
}
