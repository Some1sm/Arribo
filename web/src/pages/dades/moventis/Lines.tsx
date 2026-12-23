/** Moventis: the lines followed, with what their predictions say. */
import { For, Show } from 'solid-js';
import type { Moventis, MoventisDelayRow } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { TableScroll } from '../common/TableScroll';
import { dec } from '../common/text';
import { enough } from '../common/sample';

export function vehicleCounts(m: Moventis | null): Map<string, number> {
  const counts = new Map<string, number>();
  if (m?.vehicleCountsByLine) {
    for (const [code, n] of Object.entries(m.vehicleCountsByLine)) if (Number.isFinite(Number(n))) counts.set(code, Number(n));
  } else {
    for (const v of m?.vehicles ?? []) counts.set(v.lineCode, (counts.get(v.lineCode) || 0) + 1);
  }
  return counts;
}

const finite = (v: unknown) => v !== null && v !== undefined && Number.isFinite(Number(v));
const signedMinutes = (v: unknown) => (finite(v) ? `${Number(v) > 0 ? '+' : ''}${dec(Number(v).toFixed(1))} min` : '—');
const percent = (v: unknown) => (finite(v) ? `${dec(Number(v).toFixed(1))}%` : '—');

export function MoventisLines(props: { data: Moventis | null }) {
  const lines = () => props.data?.lines ?? [];
  const counts = () => vehicleCounts(props.data);
  const delays = () => new Map<string | undefined, MoventisDelayRow>((props.data?.delays?.byLine ?? []).map((r) => [r.lineCode, r]));
  return (
    <div class="observatori-table-container dades-mov-section">
      <div class="observatori-table-header-row">
        <h3 class="observatori-table-title"><span>{t('dades.movLinesTitle')}</span></h3>
      </div>
      <Show when={lines().length} fallback={<p class="dades-mov-muted">{t('dades.movNoLines')}</p>}>
        <TableScroll label={t('dades.movLinesTitle')}>
          <table class="observatori-table">
            <caption class="sr-only">{t('dades.movLinesTitle')}</caption>
            <thead>
              <tr>
                <th class="sticky-col" scope="col">{t('dades.contrastColLine')}</th>
                <th scope="col">{t('dades.movColRoutes')}</th>
                <th scope="col">{t('dades.ecColStops')}</th>
                <th scope="col">{t('dades.movColBuses')}</th>
                <th scope="col">{t('dades.movColAvgDelay')}</th>
                <th scope="col">{t('dades.movColOnTime')}</th>
                <th scope="col"><span class="sr-only">{t('dades.movOpen')}</span></th>
              </tr>
            </thead>
            <tbody>
              <For each={lines()} keyed={(l) => l.code}>
                {(line) => {
                  const routes = () => line().routes ?? [];
                  const delay = () => delays().get(line().code);
                  const destinations = () => [...new Set(routes().map((r) => r.dest).filter(Boolean))].join(' · ');
                  return (
                    <tr>
                      <td class="sticky-col">
                        <span class="observatori-line-badge" data-line={`moventis:${line().code}`}>{line().code}</span>{' '}
                        <span class="dades-mov-name">{line().name || ''}</span>
                      </td>
                      <td>
                        <Show when={routes().length} fallback={<span class="dades-mov-muted">{t('dades.movNoRoutes')}</span>}>{destinations()}</Show>
                      </td>
                      <td>{routes().reduce((n, r) => n + (r.stops || 0), 0)}</td>
                      <td>{counts().get(line().code) || 0}</td>
                      <td>{delay() ? signedMinutes(delay()!.avgDelayMins) : '—'}</td>
                      <td>{delay() ? `${enough(delay()!.observations) ? percent(delay()!.onTimePct) : '—'} (${delay()!.observations})` : '—'}</td>
                      <td>
                        <Show when={line().lineRef && routes().length}>
                          <a class="btn-secondary dades-mov-open" href={`/#l${line().lineRef}`}>{t('dades.movOpen')}</a>
                        </Show>
                      </td>
                    </tr>
                  );
                }}
              </For>
            </tbody>
          </table>
        </TableScroll>
      </Show>
    </div>
  );
}
