/** The bar chart in columns (.hourly-chart-*) every operator's charts use: a value over each bar, its label under it. */
import { createEffect, For, onSettled } from 'solid-js';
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

export function ColumnChart(props: { cols: readonly Column[]; label: string; aria: string; class?: string; atEnd?: boolean }) {
  let region: HTMLDivElement | undefined;
  // A history opens at its newest day. Once per period: after that the reader's scrolling stays.
  let pending = false;
  let observer: ResizeObserver | undefined;
  const toEnd = () => {
    if (!pending || !region?.clientWidth) return;
    region.scrollLeft = region.scrollWidth;
    pending = false;
  };
  createEffect(
    () => (props.atEnd ? props.cols.length : 0),
    (days) => {
      pending = days > 0;
      // Measuring here would lay the page out in the middle of drawing it: an observer
      // tells again of what it starts to observe, once the frame's layout is done.
      if (observer && region) {
        observer.unobserve(region);
        observer.observe(region);
      } else if (typeof ResizeObserver !== 'function') requestAnimationFrame(toEnd);
    },
  );
  // A chart drawn while hidden has no width yet.
  onSettled(() => {
    if (!region || typeof ResizeObserver !== 'function') return undefined;
    observer = new ResizeObserver(toEnd);
    observer.observe(region);
    return () => observer?.disconnect();
  });
  return (
    <TableScroll class={`hourly-chart-container ${props.class ?? ''}`.trim()} label={props.label} ref={(el) => (region = el)}>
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
