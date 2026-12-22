/** The stacked bar of how late visits were, with its percentages. */
import { For, Show } from 'solid-js';
import { lang, t } from '../../../shared/i18n/runtime';

export interface Buckets {
  early?: number;
  onTime?: number;
  late15?: number;
  late30?: number;
  late60?: number;
  lateOver60?: number;
}

export function bucketParts(buckets: Buckets | undefined, onTimeMax: number) {
  const b = buckets ?? {};
  const parts: Array<[string, number, string]> = [
    ['early', Number(b.early) || 0, t('ops.bucketEarly')],
    ['ontime', Number(b.onTime) || 0, t('ops.bucketOnTime', { max: onTimeMax })],
    ['late', Number(b.late15) || 0, t('ops.bucketLate15', { from: onTimeMax + 1 })],
    ['late30', Number(b.late30) || 0, t('ops.bucketLate30')],
    ['late60', Number(b.late60) || 0, t('ops.bucketLate60')],
    ['severe', Number(b.lateOver60) || 0, t('ops.bucketSevere')],
  ];
  const total = parts.reduce((n, p) => n + p[1], 0);
  let x = 0;
  return {
    total,
    parts: parts.map(([cls, n, label]) => {
      const w = total ? (n / total) * 100 : 0;
      const part = { cls, n, label, x, w };
      x += w;
      return part;
    }),
  };
}

export function BucketBar(props: { buckets: Buckets | undefined; onTimeMax: number }) {
  const data = () => bucketParts(props.buckets, props.onTimeMax);
  return (
    <Show when={data().total > 0}>
      <svg class="op-bar" role="img" aria-label={t('ops.distAria')} preserveAspectRatio="none" viewBox="0 0 100 10">
        <For each={data().parts.filter((p) => p.n > 0)}>
          {(p) => (
            <rect class={`op-seg op-seg-${p.cls}`} x={`${p.x.toFixed(3)}%`} y="0" width={`${p.w.toFixed(3)}%`} height="100%">
              <title>{`${p.label}: ${p.n}`}</title>
            </rect>
          )}
        </For>
      </svg>
      <ul class="op-legend">
        <For each={data().parts}>
          {(p) => (
            <li>
              <span class={`op-dot op-seg-${p.cls}`} aria-hidden="true" />
              {p.label} <strong>{`${Math.round((p.n / data().total) * 100)}${lang() === 'en' ? '%' : ' %'}`}</strong>
            </li>
          )}
        </For>
      </ul>
    </Show>
  );
}
