/** The bar chart in columns (.hourly-chart-*) every operator's charts use: a value over each bar, its label under it. */
import { For } from 'solid-js';
import { TableScroll } from './TableScroll';

export type Tone = 'good' | 'mid' | 'bad' | 'none';

export interface Column {
  tone: Tone;
  /** Percent of the track. */
  h: number;
  val: string;
  label: string;
  tip: string;
  partial?: boolean;
}

export function Legend(props: { items: ReadonlyArray<readonly [Tone, string]> }) {
  return (
    <div class="hourly-chart-legend">
      <For each={props.items}>
        {(item) => (
          <div class="hourly-legend-item">
            <span class={`hourly-legend-dot op-fill-${item[0]}`} aria-hidden="true" />
            <span>{item[1]}</span>
          </div>
        )}
      </For>
    </div>
  );
}

export function ColumnChart(props: { cols: readonly Column[]; label: string; aria: string; class?: string }) {
  return (
    <TableScroll class={`hourly-chart-container ${props.class ?? ''}`.trim()} label={props.label}>
      <div class="hourly-chart-track" role="img" aria-label={props.aria}>
        <For each={props.cols} keyed={false}>
          {(col) => (
            <div class="hourly-bar-col" title={col().tip}>
              <div class="hourly-bar-track">
                <span class="hourly-bar-val">{col().val}</span>
                <div class={['hourly-bar-fill', `op-fill-${col().tone}`, { 'is-partial': Boolean(col().partial) }]} style={{ height: `${Math.round(col().h)}%` }} />
              </div>
              <span class="hourly-bar-label">{col().label}</span>
            </div>
          )}
        </For>
      </div>
    </TableScroll>
  );
}
