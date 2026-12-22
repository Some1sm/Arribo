/** The three incident tables: the ranking, the cases under investigation and the anomalies. */
import { For, Show } from 'solid-js';
import type { Incident } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import type { LineColors } from '../common/colors';
import { TableScroll } from '../common/TableScroll';
import { anomalyKind, rankOf } from './model';
import { LineBadge } from '../common/LineBadge';
import { BusBadge, InspectButton, LocateButton, type InspectTarget } from './parts';

export type TableKind = 'top' | 'investigation' | 'anomalies';

interface Props {
  kind: TableKind;
  rows: readonly Incident[];
  colors: LineColors;
  onInspect: (target: InspectTarget) => void;
}

const delayColor = (kind: TableKind, mins: number) => {
  if (kind === 'investigation') return 'var(--accent-danger)';
  if (kind === 'anomalies') return 'var(--accent-warning)';
  return mins >= 20 ? 'var(--accent-danger)' : mins >= 10 ? 'var(--accent-warning)' : 'var(--accent-scheduled)';
};

function caption(kind: TableKind, n: number): string {
  if (kind === 'top') return t('dades.incTabTop');
  return kind === 'investigation' ? t('dades.incInvTitle', { n }) : t('dades.incAnomTitle', { n });
}

function signalTip(kind: TableKind, real: boolean): string {
  if (kind === 'anomalies') return real ? t('dades.incSigTipGpsShort') : t('dades.incSigTipEstShort');
  if (real) return t('dades.incSigTipGps');
  return kind === 'top' ? t('dades.incSigTipEst') : t('dades.incSigTipEstShort');
}

function Context(props: { kind: TableKind; row: Incident }) {
  return (
    <>
      <Show when={props.kind === 'top'}>
        <span class="u-text-muted">{props.row.trafficTag}</span>
      </Show>
      <Show when={props.kind === 'investigation'}>
        <span class="inc-status-pending">{t('dades.incStatusPending')}</span>
      </Show>
      <Show when={props.kind === 'anomalies'}>
        <span class={['inc-diag-badge', anomalyKind(props.row.anomalyType) === 'maintenance' ? 'inc-diag-badge--warn' : 'inc-diag-badge--reg']}>
          {props.row.diagnosticBadge || props.row.trafficTag || t('dades.incAnomFallback')}
        </span>
      </Show>
    </>
  );
}

function Row(props: Props & { row: Incident; index: number }) {
  const maintenance = () => props.kind === 'anomalies' && anomalyKind(props.row.anomalyType) === 'maintenance';
  return (
    <tr>
      <td class="inc-cell-rank">{rankOf(props.row, props.index)}</td>
      <td class="inc-cell-delay" style={{ color: delayColor(props.kind, props.row.delayMins) }}>+{props.row.delayMins} min</td>
      <td>
        <span class="inc-line-wrap">
          <LineBadge code={props.row.lineCode} colors={props.colors} class="inc-line-badge" />
          <BusBadge id={props.row.vehicleId} />
        </span>
      </td>
      <td class="inc-cell-stop">
        <Show when={!maintenance()} fallback={<span class="inc-maint-dash" title={t('dades.incMaintNoStopTip')}>—</span>}>
          {props.row.stopName}
        </Show>
      </td>
      <td class="inc-cell-date">{props.row.formattedDate}</td>
      <td class="inc-cell-context">
        <Context kind={props.kind} row={props.row} />
      </td>
      <td class="inc-cell-center">
        <span class={['signal-badge', props.row.isRealTime ? 'gps' : 'estimated']} title={signalTip(props.kind, Boolean(props.row.isRealTime))}>
          <span class="dot" />
          <span>{props.row.isRealTime ? t('dades.viewSignalCompact') : t('dades.sigEst')}</span>
        </span>
      </td>
      <td class="inc-cell-center">
        <Show when={!maintenance()} fallback={<span class="inc-maint-dash" title={t('dades.incMaintNaTip')}>—</span>}>
          <LocateButton line={props.row.lineCode} stop={props.row.stopName} stopId={props.row.stopId} title={t('dades.incLocateTip')} label={t('dades.incColMap')} />{' '}
          <InspectButton
            line={props.row.lineCode}
            stop={props.row.stopName}
            vehicle={props.row.vehicleId ?? ''}
            at={props.row.timestamp ?? 0}
            title={t('dades.incBtnInvTip')}
            onInspect={props.onInspect}
          />
        </Show>
      </td>
    </tr>
  );
}

export function IncidentTable(props: Props) {
  const anomalies = () => props.kind === 'anomalies';
  return (
    <TableScroll label={caption(props.kind, props.rows.length)}>
      <table class="observatori-table">
        <caption class="sr-only">{caption(props.kind, props.rows.length)}</caption>
        <thead>
          <tr>
            <th scope="col" class="inc-col-rank">#</th>
            <th scope="col">{props.kind === 'top' ? t('dades.invColDelay') : t('dades.incColDelaySent')}</th>
            <th scope="col">{t('dades.contrastColLine')}</th>
            <th scope="col">{anomalies() ? t('dades.incColStopPoint') : t('dades.incColStop')}</th>
            <th scope="col">{t('dades.incColDateTime')}</th>
            <th scope="col">{props.kind === 'top' ? t('dades.incColContext') : anomalies() ? t('dades.incColDiag') : t('dades.incColStatus')}</th>
            <th scope="col" class="inc-col-signal" title={props.kind === 'top' ? t('dades.incColSignalTip') : undefined}>{t('dades.invColSignal')}</th>
            <th scope="col" class="inc-col-center">{t('dades.incColMap')}</th>
          </tr>
        </thead>
        <tbody>
          <For each={props.rows}>
            {(row, index) => <Row {...props} row={row} index={index()} />}
          </For>
        </tbody>
      </table>
    </TableScroll>
  );
}
