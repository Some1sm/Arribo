/** Every moment where the operator's data does not fit what a bus can do, one row each. */
import { For, Show } from 'solid-js';
import type { EdgeCase } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { codeOf } from '../common/colors';
import { TableScroll } from '../common/TableScroll';
import { copyTable } from './copy';
import { EDGE_KINDS, edgeRow, kindLabel, kindTip } from './edges';
import { edgeTsv } from './export';
import { InspectButton, type InspectTarget } from './parts';

function Row(props: { item: EdgeCase; hours: number; onInspect: (target: InspectTarget) => void }) {
  const c = () => props.item;
  const row = () => edgeRow(c(), props.hours);
  return (
    <tr>
      <td>
        <span class={['edge-kind', `edge-kind-${c().kind}`]} title={kindTip(c().kind)}>{row().kind}</span>
      </td>
      <td>{codeOf(c().lineCode)}</td>
      <td>{c().vehicleId || '—'}</td>
      <td class="edge-when">{row().from} → {row().to}</td>
      <td>{c().fromStop || '—'} → {c().toStop || '—'}</td>
      <td class="edge-delay">{row().delay}</td>
      <td>{row().detail}</td>
      <td class={['edge-gps', { 'has-gps': (c().gpsPoints ?? 0) > 0 }]}>{row().gps}</td>
      <td class={['edge-signal', `edge-signal-${c().signal || 'unknown'}`]}>{row().signal}</td>
      <td>
        <InspectButton
          line={c().lineCode}
          stop={c().stop}
          vehicle={c().vehicleId ?? ''}
          at={c().at ?? 0}
          title={t('dades.ecInvTip')}
          onInspect={props.onInspect}
        />
      </td>
    </tr>
  );
}

export function EdgeCases(props: { list: readonly EdgeCase[]; hours: number; onInspect: (target: InspectTarget) => void }) {
  const count = (kind: string) => props.list.filter((c) => c.kind === kind).length;
  const cap = () => (props.list.length >= 150 ? t('dades.ecNoteCap') : '');
  return (
    <section class="edge-cases" id="edge-cases-table" aria-labelledby="edge-cases-title">
      <div class="edge-cases-head">
        <div>
          <h4 id="edge-cases-title">{t('dades.ecTitle')}</h4>
          <p class="edge-cases-note">{t('dades.ecNote', { h: props.hours, cap: cap() })}</p>
        </div>
        <Show when={props.list.length}>
          <button
            type="button"
            class="btn-secondary btn-sm"
            id="btn-copy-edge-cases"
            title={t('dades.ecCopyTip')}
            onClick={(e) => copyTable(e.currentTarget, edgeTsv(props.list, props.hours))}
          >
            {t('dades.ecCopyBtn')}
          </button>
        </Show>
      </div>
      <div class="edge-kinds">
        <For each={Object.keys(EDGE_KINDS)}>
          {(kind) => (
            <span class={['edge-kind', `edge-kind-${kind}`]} title={kindTip(kind)}>
              {kindLabel(kind)} <strong>{count(kind)}</strong>
            </span>
          )}
        </For>
      </div>
      <Show when={props.list.length} fallback={<p class="edge-cases-note">{t('dades.ecEmpty')}</p>}>
        <TableScroll label={t('dades.ecTitle')}>
          <table class="observatori-table edge-cases-table">
            <caption class="sr-only">{t('dades.ecTitle')}</caption>
            <thead>
              <tr>
                <th scope="col">{t('dades.ecColCase')}</th>
                <th scope="col">{t('dades.contrastColLine')}</th>
                <th scope="col">{t('dades.invDtBus')}</th>
                <th scope="col">{t('dades.ecColWhen')}</th>
                <th scope="col">{t('dades.ecColStops')}</th>
                <th scope="col">{t('dades.invColDelay')}</th>
                <th scope="col">{t('dades.ecColDetail')}</th>
                <th scope="col">{t('dades.viewSignalCompact')}</th>
                <th scope="col">{t('dades.invColSignal')}</th>
                <th scope="col">
                  <span class="sr-only">{t('dades.ecColAction')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              <For each={props.list}>{(item) => <Row item={item} hours={props.hours} onInspect={props.onInspect} />}</For>
            </tbody>
          </table>
        </TableScroll>
      </Show>
    </section>
  );
}
