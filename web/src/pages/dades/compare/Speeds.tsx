/** One line's real speed between stops, against the one its timetable needs. */
import { createSignal, For, Show } from 'solid-js';
import type { SpeedDirection, SpeedFigures, SpeedsResponse } from '../../../shared/api/compare';
import { t } from '../../../shared/i18n/runtime';
import { codeOf, type LineColors } from '../common/colors';
import { TableScroll } from '../common/TableScroll';
import { dec, num } from '../common/text';
import { fmtDay } from '../operators/format';
import { limitText, slower, speedClass, splitRef } from './model';
import { AnswerNote } from './AnswerNote';
import { createAnswer } from './request';

const BASIS = { gps: 'spd.basisGps', gps_sparse: 'spd.basisSparse', predicted: 'spd.basisPredicted' } as const;

const kmh = (v: number | null | undefined) => (v === null || v === undefined ? '—' : dec(v));

function gap(f: SpeedFigures): string {
  const s = slower(f);
  if (s === null) return '—';
  return s === 0 ? '=' : `${s > 0 ? '−' : '+'}${Math.abs(s)} %`;
}

function Direction(props: { d: SpeedDirection }) {
  const summary = () => {
    const f = props.d.total;
    return f.scheduledKmh ? t('spd.total', { real: dec(f.realKmh), scheduled: dec(f.scheduledKmh) }) : t('spd.totalReal', { real: dec(f.realKmh) });
  };
  const caption = () => t('spd.towards', { name: props.d.headsign || String(props.d.directionId + 1) });
  return (
    <div class="spd-direction">
      <h5 class="hourly-chart-title">{caption()}</h5>
      <p class="spd-total">
        <span class={speedClass(props.d.total)}>{summary()}</span>
        <Show when={props.d.missing}>{(n) => <span class="op-muted"> {t('spd.missing', { n: n() })}</span>}</Show>
      </p>
      <Show when={props.d.total.limitKmh}>{(limit) => <p class="op-muted spd-note">{t('spd.limitTotal', { limit: num(limit()) })}</p>}</Show>
      <Show when={props.d.overLimit}>{(n) => <p class="spd-note" data-spd-over>{t('spd.over', { n: n() })}</p>}</Show>
      <details class="op-source">
        <summary>{t('spd.sections', { n: props.d.sections.length })}</summary>
        <TableScroll class="op-table-wrap" label={caption()}>
          <table class="op-table spd-table">
            <caption class="sr-only">{caption()}</caption>
            <thead>
              <tr>
                <th scope="col">{t('spd.section')}</th>
                <th scope="col">{t('spd.limit')}</th>
                <th scope="col">{t('spd.scheduled')}</th>
                <th scope="col">{t('spd.real')}</th>
                <th scope="col">{t('spd.difference')}</th>
                <th scope="col">{t('spd.runs')}</th>
              </tr>
            </thead>
            <tbody>
              <For each={props.d.sections}>
                {(s) => (
                  <tr>
                    <th scope="row">{s.from} → {s.to}</th>
                    <td>{s.limitLow ? limitText(s) : <span class="op-muted">{t('spd.limitUnknown')}</span>}</td>
                    <td class={s.overLimit ? 'op-severe' : ''}>{s.runs ? kmh(s.scheduledKmh) : '—'}{s.overLimit ? ' ⚠' : ''}</td>
                    <td>{s.runs ? kmh(s.realKmh) : '—'}</td>
                    <td class={speedClass(s)}>{gap(s)}</td>
                    <td>{num(s.runs)}</td>
                  </tr>
                )}
              </For>
            </tbody>
          </table>
        </TableScroll>
      </details>
    </div>
  );
}

export function Speeds(props: { refs: readonly string[]; colors: LineColors }) {
  const [wanted, setWanted] = createSignal('');
  const [days, setDays] = createSignal(7);
  const chosen = () => (props.refs.includes(wanted()) ? wanted() : props.refs[0] ?? '');
  const { answer, retry } = createAnswer<SpeedsResponse>(() => {
    const { agency, line } = splitRef(chosen());
    return line ? `/api/analytics/speeds?agency=${encodeURIComponent(agency)}&line=${encodeURIComponent(line)}&days=${days()}` : null;
  });
  const data = () => {
    const d = answer().data;
    return d && `${d.agencyId}:${d.line}` === chosen() ? d : null;
  };
  return (
    <div class="spd" aria-busy={answer().status === 'loading' ? 'true' : 'false'}>
      <h4 class="cmp-heading">{t('spd.title')}</h4>
      <p class="card-subtitle">{t('spd.subtitle')}</p>
      <div class="op-trend-sub">
        <div class="op-trend-pills" role="group" aria-label={t('dades.contrastColLine')}>
          <For each={props.refs}>
            {(ref) => (
              <button type="button" class={['pill', { 'is-active': ref === chosen() }]} aria-pressed={ref === chosen() ? 'true' : 'false'} data-spd-line={ref} onClick={() => setWanted(ref)}>
                {codeOf(splitRef(ref).line, splitRef(ref).agency)}
              </button>
            )}
          </For>
        </div>
        <div class="op-trend-pills" role="group" aria-label={t('ops.trendPeriod')}>
          <For each={[7, 30]}>
            {(n) => (
              <button type="button" class={['pill', { 'is-active': days() === n }]} aria-pressed={days() === n ? 'true' : 'false'} data-spd-days={n} onClick={() => setDays(n)}>
                {t('dades.gpsPeriodDays', { n })}
              </button>
            )}
          </For>
        </div>
      </div>
      <Show when={data()} fallback={<AnswerNote answer={answer()} onRetry={retry} />}>
        {(d) => (
          <Show when={d().basis} fallback={<p class="op-empty" data-spd-none>{t('spd.none')}</p>}>
            <Show when={d().directions.length} fallback={<p class="op-empty">{t('spd.notYet')}</p>}>
              <For each={d().directions}>{(dir) => <Direction d={dir} />}</For>
              <p class="op-muted cmp-note">
                {t(BASIS[d().basis ?? 'gps'], { date: fmtDay(d().since) })}{' '}
                {t('spd.rounding')}{' '}
                <Show when={d().directions.some((dir) => dir.sections.some((s) => s.limitLow))}>{t('spd.limitSource')}</Show>
              </p>
            </Show>
          </Show>
        )}
      </Show>
    </div>
  );
}
