/** Who else drove past the spot, and whether they kept GPS. */
import { For, Show } from 'solid-js';
import type { GapPasses, PassBus } from '../../../shared/api/gaps';
import { t } from '../../../shared/i18n/runtime';
import { LineChip } from './LineChip';
import { passesVerdict } from './model';
import { Rich } from '../common/Rich';

function Result(props: { data: GapPasses; days: number; count: number; asked: number }) {
  const totals = () => props.data.totals!;
  const losers = () => props.data.buses.filter((b) => b.lost);
  const clean = () => props.data.buses.filter((b) => !b.lost && b.gpsPasses);
  const summary = () => {
    const period = props.days === 1 ? t('dades.gpsPeriod24h') : t('dades.gpsPeriodDays', { n: props.days });
    const lost = totals().lossBuses ? t('dades.gpsPassesSummaryLost', { n: totals().lossBuses }) : '';
    return t('dades.gpsPassesSummary', {
      period: period,
      buses: totals().buses,
      clean: totals().cleanBuses,
      passes: clean().reduce((sum, b) => sum + b.gpsPasses, 0),
      lost,
    });
  };
  const always = () =>
    t('dades.gpsPassesAlways', {
      list: clean().slice(0, 10).map((b) => `${b.vehicleId} (${b.gpsPasses})`).join(', '),
      more: clean().length > 10 ? t('dades.gpsPassesMore', { n: clean().length - 10 }) : '',
    });
  const Loser = (row: { bus: PassBus }) => (
    <li>
      <span>
        <span class="gps-gaps-popup-lines"><For each={row.bus.lines.slice(0, 2)}>{(code) => <LineChip code={code} agency="mataro" />}</For></span>
        <span>{row.bus.vehicleId}</span>
        <b>{t('dades.gpsPassesLostOf', { lost: row.bus.lost, total: row.bus.lost + row.bus.gpsPasses })}</b>
      </span>
    </li>
  );
  return (
    <>
      <h5>{t('dades.gpsPassesTitle')}</h5>
      <p class="gps-gaps-passes-verdict">{passesVerdict(props.data)}</p>
      <p><Rich text={summary()} /></p>
      <Show when={losers().length}>
        <ul class="gps-gaps-popup-paths">
          <For each={losers()}>{(bus) => <Loser bus={bus} />}</For>
        </ul>
      </Show>
      <Show when={clean().length}>
        <p>{always()}</p>
      </Show>
      <Show when={props.count > props.asked}>
        <p>{t('dades.gpsPassesRecentNote', { n: props.asked })}</p>
      </Show>
    </>
  );
}

/** `data` is undefined while searching and null when the request failed. */
export function Passes(props: { data: GapPasses | null | undefined; days: number; count: number; asked: number }) {
  return (
    <div class="gps-gaps-popup-route gps-gaps-passes" data-gps-passes>
      <Show when={props.data !== undefined} fallback={<p>{t('dades.gpsSearchingPasses')}</p>}>
        <Show when={props.data} fallback={<p>{t('dades.gpsPassesError')}</p>}>
          {(data) => (
            <Show when={data().totals?.buses} fallback={<p>{t('dades.gpsPassesNone')}</p>}>
              <Result data={data()} days={props.days} count={props.count} asked={props.asked} />
            </Show>
          )}
        </Show>
      </Show>
    </div>
  );
}
