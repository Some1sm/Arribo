/** How right the arrival times are, by operator. */
import { createSignal, For, onSettled, Show } from 'solid-js';
import { fetchArrivals, type ArrivalFigures, type ArrivalOperator } from '../../shared/api/arrivals';
import { locale, t } from '../../shared/i18n/runtime';

const AHEAD = [5, 10, 20];
/** A lean smaller than this is not worth a word. */
const LEAN_MINS = 0.75;

export default function Arrivals() {
  const [operators, setOperators] = createSignal<ArrivalOperator[]>([]);

  onSettled(() => {
    let alive = true;
    fetchArrivals().then((data) => {
      if (alive) setOperators((data?.operators ?? []).filter((op) => Array.isArray(op?.ahead) && op.ahead.some((a) => AHEAD.includes(a.minutes) && a.shown)));
    }, () => { /* the page does without it */ });
    return () => { alive = false; };
  });

  const at = (op: ArrivalOperator, minutes: number) => op.ahead.find((a) => a.minutes === minutes);
  const mins = (f: ArrivalFigures | null | undefined) => 
    f ? f.typicalMins.toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }) : '—';
  const note = (op: ArrivalOperator) => {
    const lean = at(op, 10)?.shown?.biasMins ?? 0;
    return [
      lean >= LEAN_MINS ? t('sources.arrivalsLate') : lean <= -LEAN_MINS ? t('sources.arrivalsEarly') : '',
      op.measuredWith === 'last_prediction' ? t('sources.arrivalsHint') : '',
    ].filter(Boolean).join(' · ');
  };

  return (
    <Show when={operators().length > 0}>
      <section class="sources-section" id="sources-arrivals">
        <div class="sources-section-header">
          <h2>{t('sources.arrivalsHeading')}</h2>
        </div>
        <p class="source-card-attribution">{t('sources.arrivalsIntro')}</p>
        <table class="sources-table">
          <thead>
            <tr>
              <th scope="col">{t('sources.arrivalsOperator')}</th>
              <For each={AHEAD}>{(n) => <th scope="col">{t('sources.arrivalsAhead', { n })}</th>}</For>
              <th scope="col">{t('sources.arrivalsTimetable')}</th>
            </tr>
          </thead>
          <tbody>
            <For each={operators()}>
              {(op) => (
                <tr>
                  <th scope="row">
                    {op.name}
                    <Show when={note(op)}>{(text) => <span class="sources-table-note">{text()}</span>}</Show>
                  </th>
                  <For each={AHEAD}>{(n) => <td>{mins(at(op, n)?.shown)}</td>}</For>
                  <td>{mins(at(op, 10)?.timetable)}</td>
                </tr>
              )}
            </For>
          </tbody>
        </table>
      </section>
    </Show>
  );
}
