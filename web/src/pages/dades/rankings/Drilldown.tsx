/** The modal of one stop by hour, or one hour across the stops. */
import { Portal, type JSX } from '@solidjs/web';
import { createEffect, createMemo, For, Show } from 'solid-js';
import type { HourBucket, StopDelay } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { Dialog } from '../../../shared/ui/Dialog';
import { lineKey } from '../../../shared/colors';
import { codeOf, lineOf, type LineColors } from '../common/colors';
import { LineBadge } from '../common/LineBadge';
import { TableScroll } from '../common/TableScroll';
import { delayColor, hh, signedMin } from '../common/text';
import { bandOf, severeFrom, type HeatRules } from './heat';
import { Rich } from '../common/Rich';
import { enough } from '../common/sample';

export type Opened = { type: 'stop'; stop: StopDelay; hour: number | null } | { type: 'hour'; hour: number };

function MetricCells(props: { cell: HourBucket; weight: string; onTimeMax: number }) {
  const c = () => props.cell;
  return (
    <>
      <td>{c().sampleCount}{(c().sampleCount ?? 0) > 0 && c().sampleCount! < 5 ? ' *' : ''}</td>
      <td style={{ 'font-weight': props.weight, color: delayColor(c().avgDelay, props.onTimeMax) }}>{signedMin(c().avgDelay)}</td>
      <td>{signedMin(c().maxDelay)}</td>
      <td>{enough(c().sampleCount) && c().severeLatePct !== null && c().severeLatePct !== undefined ? `${c().severeLatePct}%` : '—'}</td>
    </>
  );
}

function Badge(props: { stop: StopDelay; colors: LineColors }) {
  const agency = () => props.stop.agencyId || 'mataro';
  const code = () => String(props.stop.lineCode || '').trim();
  const mataro = () => (agency() === 'mataro' ? /^L([1-8])$/i.exec(code()) : null);
  const catalog = () => {
    const line = mataro() ? undefined : lineOf(code(), agency());
    return line?.color ? line : undefined;
  };
  const chip = () => {
    const c = props.colors.chip(code(), agency());
    return c.background === 'var(--brand-primary)' ? undefined : c;
  };
  return (
    <Show
      when={mataro()}
      fallback={
        <span
          class={['stop-drilldown-line-badge', { 'line-badge': Boolean(catalog()) }]}
          data-line={catalog() ? lineKey(catalog()!) || `${agency()}:${catalog()!.id ?? code()}` : undefined}
          style={catalog() ? undefined : chip()}
        >
          {codeOf(code(), agency())}
        </span>
      }
    >
      {(m) => <span class={`stop-drilldown-line-badge line-badge line-${m()[1]}`}>{codeOf(code(), agency())}</span>}
    </Show>
  );
}

function Kpi(props: { label: string; value: string | number; class?: string; color?: string }) {
  return (
    <div class="drilldown-kpi">
      <span class="drilldown-kpi-label">{props.label}</span>
      <strong class={['drilldown-kpi-val', props.class ?? '']} style={props.color ? { color: props.color } : undefined}>{props.value}</strong>
    </div>
  );
}

interface BodyProps {
  stops: readonly StopDelay[];
  hours: readonly number[];
  rules: HeatRules;
  colors: LineColors;
  onOpen: (next: Opened) => void;
}

function StopBody(props: BodyProps & { stop: StopDelay; hour: number | null }) {
  const onTime = () => props.stop.onTimeMaxMins ?? props.rules.onTimeMaxMins ?? 3;
  const selected = () => (props.hour !== null ? props.stop.hourly?.[props.hour] : undefined);
  const severe = () => selected()?.severeLatePct;
  const hasSevere = () => enough(selected()?.sampleCount) && severe() !== null && severe() !== undefined;
  const caption = () => t('dades.modalStopTableCaption', { stop: props.stop.stopName, line: codeOf(props.stop.lineCode, props.stop.agencyId) });
  const rows = () => (props.stop.hourly ?? []).filter((b) => props.hours.includes(Number(b.hour)));
  return (
    <>
      <Show when={selected()}>
        {(cell) => (
          <div class="drilldown-hour-highlight">
            <Kpi label={t('dades.modalHourRange')} value={`${hh(props.hour)}:00 - ${hh(props.hour)}:59`} />
            <Kpi
              label={t('dades.peakAvgDelay')}
              value={cell().sampleCount ? signedMin(cell().avgDelay) : t('dades.gpsNoDataShort')}
              color={delayColor(cell().sampleCount ? cell().avgDelay : null, onTime())}
            />
            <Kpi label={t('dades.modalSamples')} value={cell().sampleCount || 0} />
            <Kpi label={t('dades.colMaxDelay')} value={signedMin(cell().maxDelay)} />
            <Kpi
              label={t('dades.modalSevereTrips', { mins: bandOf(props.stop, props.rules).severe })}
              value={hasSevere() ? `${severe()}%` : '—'}
              class={hasSevere() && severe()! >= 30 ? 'severe' : hasSevere() && severe()! >= 15 ? 'warning' : 'ok'}
            />
          </div>
        )}
      </Show>
      <div class="stop-drilldown-hint-bar">
        <span>{t('dades.modalClickHourHint')}</span>
        <span>{t('dades.modalLessThan5')}</span>
      </div>
      <TableScroll class="observatori-table-wrapper stop-drilldown-table-scroll" label={caption()}>
        <table class="observatori-table stop-drilldown-table">
          <caption class="sr-only">{caption()}</caption>
          <thead>
            <tr>
              <th scope="col">{t('dades.modalColHour')}</th>
              <th scope="col">{t('dades.modalColSamples')}</th>
              <th scope="col">{t('dades.modalColAvgMin')}</th>
              <th scope="col">{t('dades.modalColMaxMin')}</th>
              <th scope="col">{t('dades.modalColSevere', { mins: bandOf(props.stop, props.rules).severe })}</th>
            </tr>
          </thead>
          <tbody>
            <For each={rows()}>
              {(b) => {
                const hour = Number(b.hour);
                const on = () => props.hour === hour;
                return (
                  <tr class={on() ? 'drilldown-selected-row' : ''}>
                    <th scope="row">
                      <button
                        type="button"
                        class="observatori-cell-btn drilldown-row-btn"
                        data-select-drilldown-hour={hour}
                        title={t('dades.modalSelectHourTip', { h: b.hour ?? '' })}
                        aria-pressed={on() ? 'true' : 'false'}
                        onClick={() => props.onOpen({ type: 'stop', stop: props.stop, hour })}
                      >
                        {`${b.hour}:00${on() ? ' •' : ''}`}
                      </button>
                    </th>
                    <MetricCells cell={b} weight={on() ? '800' : '600'} onTimeMax={onTime()} />
                  </tr>
                );
              }}
            </For>
          </tbody>
        </table>
      </TableScroll>
    </>
  );
}

function atHour(stops: readonly StopDelay[], hour: number) {
  return stops
    .map((stop) => ({ stop, cell: stop.hourly?.[hour] }))
    .filter((x): x is { stop: StopDelay; cell: HourBucket } => (x.cell?.sampleCount || 0) > 0)
    .sort((a, b) => (b.cell.avgDelay || 0) - (a.cell.avgDelay || 0));
}

function HourBody(props: BodyProps & { hour: number }) {
  const rows = createMemo(() => atHour(props.stops, props.hour));
  const title = () => t('dades.modalHourTitle', { h: hh(props.hour) });
  const severe = () => {
    const mins = severeFrom(rows().map((r) => r.stop), props.rules);
    return mins === null ? t('dades.modalColSevereMixed') : t('dades.modalColSevere', { mins });
  };
  return (
    <>
      <div class="stop-drilldown-hint">{t('dades.modalClickStopHint')}</div>
      <TableScroll class="observatori-table-wrapper stop-drilldown-table-scroll-lg" label={title()}>
        <table class="observatori-table stop-drilldown-table">
          <caption class="sr-only">{title()}</caption>
          <thead>
            <tr>
              <th scope="col" class="stop-drilldown-rank-col">#</th>
              <th scope="col">{t('dades.heatColStopLine')}</th>
              <th scope="col">{t('dades.modalColSamples')}</th>
              <th scope="col">{t('dades.peakAvgDelay')}</th>
              <th scope="col">{t('dades.colMaxDelay')}</th>
              <th scope="col">{severe()}</th>
            </tr>
          </thead>
          <tbody>
            <Show
              when={rows().length}
              fallback={
                <tr>
                  <td colspan="6" class="stop-drilldown-empty-cell">{t('dades.modalHourEmpty')}</td>
                </tr>
              }
            >
              <For each={rows()}>
                {(row, i) => (
                  <tr>
                    <td class="stop-drilldown-rank-cell">{i() + 1}</td>
                    <th scope="row">
                      <button
                        type="button"
                        class="observatori-cell-btn drilldown-stop-btn"
                        title={t('dades.modalOpenStopTip', { stop: row.stop.stopName })}
                        onClick={() => props.onOpen({ type: 'stop', stop: row.stop, hour: props.hour })}
                      >
                        <span class="drilldown-stop-btn-inner">
                          <LineBadge class="drilldown-stop-line-chip" code={row.stop.lineCode} agency={row.stop.agencyId} colors={props.colors} />
                          <span>{row.stop.stopName}</span>
                        </span>
                      </button>
                    </th>
                    <MetricCells cell={row.cell} weight="700" onTimeMax={row.stop.onTimeMaxMins ?? props.rules.onTimeMaxMins ?? 3} />
                  </tr>
                )}
              </For>
            </Show>
          </tbody>
        </table>
      </TableScroll>
    </>
  );
}

export function Drilldown(props: BodyProps & { opened: Opened | null; onClose: () => void }) {
  createEffect(
    () => Boolean(props.opened),
    (open) => {
      if (!open) return undefined;
      document.body.style.overflow = 'hidden';
      return () => {
        document.body.style.overflow = '';
      };
    },
  );
  const stopView = () => (props.opened?.type === 'stop' ? props.opened : null);
  const hourView = () => (props.opened?.type === 'hour' ? props.opened : null);
  const header = (badge: () => JSX.Element, title: () => string, subtitle: () => JSX.Element) => (
    <div class="stop-drilldown-header">
      <div class="stop-drilldown-header-row">
        {badge()}
        <h3 class="stop-drilldown-title" id="stop-drilldown-modal-title">{title()}</h3>
      </div>
      <p class="stop-drilldown-subtitle">{subtitle()}</p>
    </div>
  );
  return (
    <Portal>
      <Dialog
        id="stop-drilldown-modal-backdrop"
        aria-labelledby="stop-drilldown-modal-title"
        open={props.opened !== null}
        onClose={props.onClose}
        initialFocus="#stop-drilldown-close-btn"
        fallbackFocus={() => document.querySelector<HTMLElement>('#dades-view-tabs [role="tab"][aria-selected="true"]') || document.getElementById('main-content')}
      >
        <div class="modal-card stop-drilldown-modal" id="stop-drilldown-modal-content">
          <Show when={props.opened}>
            <button type="button" class="modal-close-btn" id="stop-drilldown-close-btn" aria-label={t('dades.modalCloseAria')} onClick={() => props.onClose()}>
              ×
            </button>
          </Show>
          <Show when={stopView()}>
            {(view) => (
              <>
                {header(
                  () => <Badge stop={view().stop} colors={props.colors} />,
                  () => view().stop.stopName,
                  () => (
                    <span><Rich text={t('dades.modalStopSub', {
                        count: view().stop.arrivalCount ?? '',
                        avg: signedMin(view().stop.avgDelay),
                        max: signedMin(view().stop.maxDelay),
                      })} /></span>
                  ),
                )}
                <StopBody {...props} stop={view().stop} hour={view().hour} />
              </>
            )}
          </Show>
          <Show when={hourView()}>
            {(view) => (
              <>
                {header(
                  () => <span class="stop-drilldown-line-badge">⏰ {hh(view().hour)}:00h</span>,
                  () => t('dades.modalHourTitle', { h: hh(view().hour) }),
                  () => t('dades.modalHourSub', { n: atHour(props.stops, view().hour).length }),
                )}
                <HourBody {...props} hour={view().hour} />
              </>
            )}
          </Show>
        </div>
      </Dialog>
    </Portal>
  );
}
