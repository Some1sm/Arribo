/** Stops by hour. A column opens that hour's ranking, a row or cell opens the stop. */
import { createMemo, createSignal, For, flush, Show } from 'solid-js';
import type { StopDelay } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { codeOf, type LineColors } from '../common/colors';
import { TableScroll } from '../common/TableScroll';
import { hh, tk } from '../common/text';
import { Drilldown, type Opened } from './Drilldown';
import { bandOf, legendKeys, level, toNumber, visibleHours, type HeatRules } from './heat';
import { Rich } from '../common/Rich';

export type { HeatRules } from './heat';

const TABLE_ID = 'stop-heatmap-table';

function Cell(props: { stop: StopDelay; hour: number; rules: HeatRules; onOpen: () => void }) {
  const cell = () => props.stop.hourly?.[props.hour];
  const hasValue = () => Boolean(cell()?.sampleCount) && toNumber(cell()?.avgDelay) !== null;
  const label = () =>
    hasValue()
      ? t('dades.heatCellLabel', { avg: cell()!.avgDelay ?? 0, n: cell()!.sampleCount ?? 0, max: cell()!.maxDelay ?? 0, severe: cell()!.severeLatePct ?? 0, mins: bandOf(props.stop, props.rules).severe })
      : t('dades.gpsNoDataShort');
  return (
    <td class={['stop-heat-cell', `heat-${level(cell(), bandOf(props.stop, props.rules))}`]}>
      <button
        type="button"
        class="observatori-cell-btn stop-heat-cell-btn"
        data-hour={props.hour}
        title={t('dades.heatCellTip', { label: label() })}
        aria-label={`${props.stop.stopName} (${codeOf(props.stop.lineCode, props.stop.agencyId)}) ${hh(props.hour)}:00 — ${label()}`}
        onClick={() => props.onOpen()}
      >
        <span>{hasValue() ? cell()!.avgDelay : '—'}</span>
        <Show when={(cell()?.sampleCount ?? 0) > 0 && cell()!.sampleCount! < 5}>
          <small aria-hidden="true"> *</small>
        </Show>
      </button>
    </td>
  );
}

export function Heatmap(props: { stops: readonly StopDelay[]; rules: HeatRules; colors: LineColors }) {
  const stops = createMemo(() => props.stops.filter((s) => Array.isArray(s.hourly)));
  const hours = createMemo(() => visibleHours(stops()));
  const [expanded, setExpanded] = createSignal(false);
  const [opened, setOpened] = createSignal<Opened | null>(null);
  const open = (next: Opened) => {
    setOpened(next);
    flush();
  };
  const legend = () => {
    const bands = stops().map((s) => bandOf(s, props.rules));
    const [low, mid, high] = legendKeys(bands);
    const first = { ...bands[0]! };
    return [tk(low, first), tk(mid, first), tk(high, first)] as const;
  };
  const expandLabel = () => t(expanded() ? 'dades.heatColCollapse' : 'dades.heatColExpand');

  return (
    <>
      <Show when={stops().length}>
        <section class="stop-hourly-section">
          <h3>{t('dades.heatTitle')}</h3>
          <p><Rich text={t('dades.heatDesc')} /></p>
          <p class="stop-heat-legend">
            <span class="heat-regular">{legend()[0]}</span> <span class="heat-moderate">{legend()[1]}</span>{' '}
            <span class="heat-late">{legend()[2]}</span> <span>{t('dades.heatLegendEmpty')}</span>
          </p>
          <TableScroll class="observatori-table-wrapper stop-heatmap-wrapper" label={t('dades.heatCaption')}>
            <table id={TABLE_ID} class={['observatori-table', 'stop-heatmap', { 'is-col-expanded': expanded() }]}>
              <caption>{t('dades.heatCaption')}</caption>
              <thead>
                <tr>
                  <th scope="col" class="stop-heat-corner-th">
                    <div class="stop-heat-corner-inner">
                      <span>{t('dades.heatColStopLine')}</span>
                      <button
                        type="button"
                        class="stop-heat-col-expand"
                        aria-expanded={expanded() ? 'true' : 'false'}
                        aria-controls={TABLE_ID}
                        aria-label={expandLabel()}
                        title={expandLabel()}
                        onClick={() => setExpanded((e) => !e)}
                      >
                        <svg class="stop-heat-col-expand-icon" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                          <polyline points="9 18 15 12 9 6" />
                        </svg>
                      </button>
                    </div>
                  </th>
                  <For each={hours()}>
                    {(h) => (
                      <th scope="col">
                        <button
                          type="button"
                          class="observatori-cell-btn stop-heat-col-btn"
                          data-hour={h}
                          title={t('dades.heatColHourTip', { h: hh(h) })}
                          aria-label={t('dades.heatColHourTip', { h: hh(h) })}
                          onClick={() => open({ type: 'hour', hour: h })}
                        >
                          {hh(h)}
                        </button>
                      </th>
                    )}
                  </For>
                </tr>
              </thead>
              <tbody>
                <For each={stops()}>
                  {(stop) => (
                    <tr>
                      <th scope="row">
                        <button
                          type="button"
                          class="observatori-cell-btn stop-heat-row-btn"
                          title={t('dades.heatRowStopTip', { stop: stop.stopName })}
                          onClick={() => open({ type: 'stop', stop, hour: null })}
                        >
                          <span class="stop-heat-name">{stop.stopName}</span> <span class="stop-heat-line-code">{codeOf(stop.lineCode, stop.agencyId)}</span>
                        </button>
                      </th>
                      <For each={hours()}>
                        {(h) => <Cell stop={stop} hour={h} rules={props.rules} onOpen={() => open({ type: 'stop', stop, hour: h })} />}
                      </For>
                    </tr>
                  )}
                </For>
              </tbody>
            </table>
          </TableScroll>
        </section>
      </Show>
      <Drilldown opened={opened()} stops={stops()} hours={hours()} rules={props.rules} colors={props.colors} onOpen={open} onClose={() => setOpened(null)} />
    </>
  );
}

