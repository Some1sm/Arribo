/** Operator-reported delay against Arribo's own passing time, on the operator's trip. */
import { For, Show } from 'solid-js';
import type { DelayComparison } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import type { LineColors } from '../common/colors';
import { LineBadge } from '../common/LineBadge';
import { TableScroll } from '../common/TableScroll';
import { num } from '../common/text';
import { Rich } from '../common/Rich';

type N = number | null | undefined;
const none = (v: N): v is null | undefined => v === null || v === undefined;
const signed = (v: N) => (none(v) ? '—' : `${v > 0 ? '+' : ''}${Number(v).toLocaleString(locale())} min`);
const pct = (v: N) => (none(v) ? '—' : `${Number(v).toLocaleString(locale())}%`);
const tone = (v: N) => (none(v) ? 'var(--text-muted)' : v >= 75 ? 'var(--accent-live)' : v >= 60 ? 'var(--accent-warning)' : 'var(--accent-danger)');
const chipTone = (v: N) => (none(v) ? 'chip-neutral' : v >= 75 ? 'chip-live' : v >= 60 ? 'chip-estimated' : 'chip-danger');

export function Contrast(props: { comp: DelayComparison; line: string; busOnly: boolean; colors: LineColors }) {
  const lines = () => (props.comp.byLine ?? []).filter((l) => !props.line || String(l.lineCode).toUpperCase() === props.line);
  const hours = () => (props.comp.byHour ?? []).filter((h) => h.comparedVisits >= 20);
  const body = () =>
    t('dades.contrastBody', {
      visits: num(props.comp.comparedVisits),
      opAvg: signed(props.comp.operatorAvgDelay),
      measAvg: signed(props.comp.measuredAvgDelay),
      bias: signed(props.comp.biasMins),
    });
  return (
    <div class="dades-contrast-panel">
      <div class="dades-contrast-header">
        <strong class="dades-contrast-title">{t('dades.contrastTitle')}</strong>
        <span class={['chip', 'chip-plain', chipTone(props.comp.agreementPct)]}>{t('dades.contrastAgree', { pct: pct(props.comp.agreementPct) })}</span>
      </div>
      <Show when={props.busOnly}>
        <p class="dades-bus-only-note">{t('dades.contrastBusOnly')}</p>
      </Show>
      <div><Rich text={body()} /></div>
      <div class="dades-contrast-conf">
        <strong>{t('dades.contrastTripConf', { pct: pct(props.comp.tripConfirmedPct) })}</strong>{' '}
        {t('dades.contrastTripConfRest', { conf: num(props.comp.tripConfirmedVisits), checked: num(props.comp.tripCheckedVisits) })}
      </div>
      <Show when={lines().length}>
        <TableScroll class="observatori-table-wrapper dades-contrast-table-wrap" label={t('dades.contrastTitle')}>
          <table class="observatori-table">
            <caption class="sr-only">{t('dades.contrastTitle')}</caption>
            <thead>
              <tr>
                <th class="sticky-col" scope="col">{t('dades.contrastColLine')}</th>
                <th scope="col">{t('dades.contrastColVisits')}</th>
                <th scope="col">{t('dades.contrastColAgree')}</th>
                <th scope="col">{t('dades.contrastColBias')}</th>
                <th scope="col">{t('dades.contrastColConfirmed')}</th>
              </tr>
            </thead>
            <tbody>
              <For each={lines()}>
                {(l) => (
                  <tr>
                    <td class="sticky-col">
                      <LineBadge class="observatori-line-badge" code={l.lineCode} colors={props.colors} />
                    </td>
                    <td>{num(l.comparedVisits)}</td>
                    <td class="u-fw-700" style={{ color: tone(l.agreementPct) }}>{pct(l.agreementPct)}</td>
                    <td>{signed(l.biasMins)}</td>
                    <td>{pct(l.tripConfirmedPct)}</td>
                  </tr>
                )}
              </For>
            </tbody>
          </table>
        </TableScroll>
      </Show>
      <Show when={hours().length}>
        <div class="dades-contrast-hours">
          <div class="dades-contrast-hours-title">{t('dades.contrastByHour')}</div>
          <div class="dades-contrast-hours-list">
            <For each={hours()}>
              {(h) => (
                <span class="dades-contrast-hour-pill" title={t('dades.contrastVisitsTip', { n: num(h.comparedVisits) })} style={{ color: tone(h.agreementPct) }}>
                  {h.hour}h {pct(h.agreementPct)}
                </span>
              )}
            </For>
          </div>
        </div>
      </Show>
    </div>
  );
}
