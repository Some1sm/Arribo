/** One operator: its punctuality, how late, the trend, its lines and worst stations. */
import { For, Show } from 'solid-js';
import type { Operator } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { dadesNs } from '../../../shared/i18n/ns/dades';
import { serverText } from '../../../shared/i18n/serverText';
import { codeOf } from '../common/colors';
import { BucketBar } from '../common/BucketBar';
import { TableScroll } from '../common/TableScroll';
import { MethodLine, TierChip } from '../common/TierChip';
import type { OperatorsController } from './controller';
import { delayClass, delayVerdict, fmtMin, fmtRate } from './format';
import { fewLast } from '../common/sample';
import { LineDetail } from './LineDetail';
import { TrendBlock } from './TrendBlock';

function Kpi(props: { label: string; value: string | number; verdict?: string; title?: string }) {
  return (
    <div class="kpi" title={props.title}>
      <span class="kpi-label">{props.label}</span>
      <span class={['kpi-value', props.verdict ?? '']}>{props.value}</span>
    </div>
  );
}

function Feed(props: { operator: Operator }) {
  const feed = () => props.operator.feed;
  const bits = () => {
    const f = feed();
    if (!f) return [];
    const mode = props.operator.mode;
    const out: string[] = [];
    if (f.positions === false) out.push(t('ops.feedTrips', { n: f.tripsNow ?? 0 }));
    else if (f.vehiclesNow !== undefined) {
      out.push(t(mode === 'bus' ? 'ops.feedLiveBuses' : mode === 'tram' ? 'ops.feedLiveTrams' : 'ops.feedLiveTrains', { n: f.vehiclesNow }));
    }
    if (f.fetchAgeSec !== undefined) out.push(t('ops.feedAgeSec', { n: f.fetchAgeSec }));
    return out;
  };
  const error = () => feed()?.vehiclesError || feed()?.tripUpdatesError;
  return (
    <p class="op-feed">
      <Show when={feed()} fallback={<span class="chip chip-estimated">{t('ops.feedPaused')}</span>}>
        {(f) => (
          <>
            <Show
              when={error()}
              fallback={<span class="chip chip-live">{bits().join(' · ') || t('ops.feedLive')}</span>}
            >
              {(err) => <span class="chip chip-danger">{[...bits(), t('ops.feedError', { err: err() })].join(' · ')}</span>}
            </Show>
            <Show when={f().implausibleDropped}>
              {(n) => (
                <>
                  {' '}
                  <span class="op-dropped-chip" title={t('ops.feedDropped', { n: n() })}>{t('ops.feedDroppedShort', { n: n() })}</span>
                </>
              )}
            </Show>
          </>
        )}
      </Show>
    </p>
  );
}

function LinesTable(props: { controller: OperatorsController; operator: Operator }) {
  // Cancellations per line, when the operator reports them (rail).
  const hasCancel = () => props.operator.mode === 'rail' && (props.operator.lines ?? []).some((l) => typeof l.cancelled === 'number');
  const expanded = (line: string) => {
    const open = props.controller.openLine();
    return Boolean(open && open.agency === props.operator.id && open.line === line);
  };
  return (
    <TableScroll class="op-table-wrap" label={t('ops.linesCaption')}>
      <table class="op-table">
        <caption>{t('ops.linesCaption')}</caption>
        <thead>
          <tr>
            <th scope="col">{t('dades.contrastColLine')}</th>
            <th scope="col">{t('ops.colAvgDelay')}</th>
            <th scope="col">{t('ops.colPunctuality')}</th>
            <th scope="col">{t('ops.colMax')}</th>
            <th scope="col">{t('dades.contrastColVisits')}</th>
            <Show when={hasCancel()}>
              <th scope="col" title={t('ops.kpiCancelledTitle')}>{t('ops.colCancelled')}</th>
            </Show>
          </tr>
        </thead>
        <tbody>
          <For each={fewLast(props.operator.lines ?? [], (l) => l.visits)}>
            {(l) => (
              <tr>
                <th scope="row">
                  <button
                    type="button"
                    class="op-line-btn"
                    data-op-agency={props.operator.id}
                    data-op-line={l.line}
                    aria-expanded={expanded(l.line) ? 'true' : 'false'}
                    title={t('ops.lineDetailTitle', { line: codeOf(l.line, props.operator.id) })}
                    onClick={() => props.controller.toggleLine({ agency: props.operator.id, line: l.line })}
                  >
                    <span class="line-badge" data-line={`${props.operator.id}:${l.line}`}>{codeOf(l.line, props.operator.id)}</span>
                  </button>
                </th>
                <td class={delayClass(l.avgDelay, props.operator.onTimeMaxMins)}>{fmtMin(l.avgDelay)}</td>
                <td>{fmtRate(l.onTimePct, l.visits)}</td>
                <td>{fmtMin(l.maxDelay)}</td>
                <td>{l.visits}</td>
                <Show when={hasCancel()}>
                  <td class={(l.cancelled ?? 0) > 0 ? 'op-severe' : ''}>{Number(l.cancelled) || 0}</td>
                </Show>
              </tr>
            )}
          </For>
        </tbody>
      </table>
    </TableScroll>
  );
}

function Figures(props: { controller: OperatorsController; operator: Operator }) {
  const op = () => props.operator;
  const bus = () => op().mode === 'bus';
  const tram = () => op().mode === 'tram';
  const openHere = () => props.controller.openLine()?.agency === op().id;
  return (
    <>
      <div class="op-kpis">
        <Kpi label={t('ops.kpiPunctuality', { max: op().onTimeMaxMins ?? 0 })} value={fmtRate(op().onTimePct, op().visits)} />
        <Kpi label={t('ops.colAvgDelay')} value={fmtMin(op().avgDelay)} verdict={delayVerdict(op().avgDelay, op().onTimeMaxMins)} />
        <Kpi label={t('ops.kpiMaxDelay')} value={fmtMin(op().maxDelay)} />
        <Kpi label={t(bus() || tram() ? 'dades.colVisits' : 'ops.kpiVisits')} value={op().visits ?? 0} />
        <Kpi label={t(bus() ? 'ops.kpiBuses' : tram() ? 'ops.kpiTrams' : 'ops.kpiTrains')} value={op().trips ?? 0} />
        <Show when={op().mode === 'rail' && typeof op().cancelled === 'number'}>
          <Kpi
            label={t('dades.allKpiCancelled')}
            value={op().cancelled ?? 0}
            verdict={(op().cancelled ?? 0) > 0 ? 'is-bad' : ''}
            title={t('ops.kpiCancelledTitle')}
          />
        </Show>
      </div>
      <BucketBar buckets={op().buckets} onTimeMax={op().onTimeMaxMins ?? 0} />
      <Show when={op().hasHistory !== false}>
        <TrendBlock controller={props.controller} agency={op().id} />
      </Show>
      <Show when={op().lines?.length}>
        <LinesTable controller={props.controller} operator={op()} />
      </Show>
      <div class="op-line-detail" id={`op-line-detail-${op().id}`} aria-live="polite">
        <Show when={openHere()}>
          {(() => {
            const state = props.controller.lineState;
            const ready = () => {
              const s = state();
              return s.status === 'ready' && s.data.agencyId === op().id ? s.data : null;
            };
            return (
              <Show
                when={ready()}
                fallback={<p class="op-empty">{t(state().status === 'error' ? 'ops.lineError' : 'ops.loading')}</p>}
              >
                {(data) => <LineDetail controller={props.controller} operator={op()} data={data()} />}
              </Show>
            );
          })()}
        </Show>
      </div>
      <Show when={op().worstStations?.length}>
        <div class="op-stations">
          <h4>{t(op().mode === 'rail' ? 'ops.worstStationsTitle' : 'ops.worstStopsTitle')}</h4>
          <ol>
            <For each={fewLast(op().worstStations ?? [], (s) => s.visits)}>
              {(s) => (
                <li>
                  <span class="op-station">{s.station}</span>
                  <span class={delayClass(s.avgDelay, op().onTimeMaxMins)}>{fmtMin(s.avgDelay)}</span>
                  <span class="op-muted">{t('dades.contrastVisitsTip', { n: s.visits ?? 0 })}</span>
                </li>
              )}
            </For>
          </ol>
        </div>
      </Show>
    </>
  );
}

export function OperatorCard(props: { controller: OperatorsController; operator: Operator; onJump: (id: string) => void }) {
  const op = () => props.operator;
  const timetable = () => op().tier === 'timetable';
  const source = () => op().source && serverText(dadesNs, 'dades.server.', op().source!);
  return (
    <article class="card-inset op-operator" aria-labelledby={`op-${op().id}`} data-operator-tier={op().tier}>
      <header class="op-card-header">
        <div class="op-card-head">
          <div class="op-head-title">
            <h4 id={`op-${op().id}`} class="op-name">{op().name}</h4>
            <TierChip tier={op().tier} title={source()} />
          </div>
          <Show when={!op().tier}>
            <span class="chip chip-scheduled" title={source()}>{t('ops.realtimeForecast')}</span>
          </Show>
        </div>
        <MethodLine method={op().method} />
      </header>
      <Show when={!timetable()} fallback={<p class="op-empty" data-tier-empty="timetable">{t('tier.noRealtime')}</p>}>
        <Show when={op().visits} fallback={<p class="op-empty">{t('ops.noVisitsPeriod')}</p>}>
          <Figures controller={props.controller} operator={op()} />
        </Show>
        <Show when={op().unknownLines?.length}>
          <p class="op-empty" data-unknown-lines>
            {t('ops.unknownLines', { lines: op().unknownLines!.map((l) => codeOf(l, op().id)).join(', ') })}
          </p>
        </Show>
      </Show>
      <Show when={op().source}>
        <details class="op-source">
          <summary>{t('ops.sourceQuestion')}</summary>
          <p>{source()}</p>
        </details>
      </Show>
      <div class="op-card-footer">
        <Show when={!timetable()}>
          <Feed operator={op()} />
          <button type="button" class="btn btn-ghost btn-sm op-card-inspect" data-jump-scope={op().id} onClick={() => props.onJump(op().id)}>
            {t('ops.inspectOperator')}
          </button>
        </Show>
      </div>
    </article>
  );
}
