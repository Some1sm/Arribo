/** The list under the form: the invitation, the search in progress, its routes or its failure. */
import { For, Match, Show, Switch, untrack } from 'solid-js';
import { t } from '../../shared/i18n/runtime';
import { AskedBar, WishNote } from './AskedBar';
import { failureText } from './failure';
import { CompassLargeIcon } from './icons';
import { ItineraryCard } from './ItineraryCard';
import type { Planner } from './planner';
import type { NetworkFailure } from './query';
import { TripNote, tripWords } from './TripNote';
import type { Results as ResultsView, View } from './view';

function RouteList(props: { planner: Planner; results: ResultsView }) {
  const planner = untrack(() => props.planner);
  const count = () => props.results.itineraries.length;
  return (
    <>
      <Show when={props.results.lost}>
        <div class="plan-refresh-notice plan-trip-note is-trouble" role="status">
          {props.results.trip ? `${tripWords(props.results.trip)} ${t('plan.pickAnother')}` : t('plan.connectionLostAlert')}
        </div>
      </Show>
      <Show when={props.results.lost ? null : props.results.trip}>
        {(trip) => <TripNote state={trip()} onSearch={() => planner.searchOn(trip())} />}
      </Show>
      <Show when={props.results.notLinked}>
        <div class="plan-trip-note" role="status">{t('plan.linkGone')}</div>
      </Show>
      <AskedBar planner={planner} asked={props.results.asked} tooLate={props.results.tooLate} />
      <WishNote planner={planner} asked={props.results.asked} />
      <div class="planner-results-header">
        <span class="planner-results-count">{t(count() === 1 ? 'plan.optionsOne' : 'plan.optionsMany', { n: count() })}</span>
        <span class="planner-results-status">
          <span class={['planner-live-dot', { 'is-offline': planner.offline() }]} data-planner-status-dot />
          <span data-planner-status-label>
            {planner.offline() ? t('plan.statusOfflineCached') : props.results.asked.mode !== 'now' ? t('plan.statusScheduled') : t('plan.statusUpdating')}
          </span>
        </span>
      </div>
      <For each={props.results.leftOut} keyed={false}>
        {(out) => <p class="service-note" role="note">{t(`plan.leftOut.${out().reason}`, { names: out().names.join(', ') })}</p>}
      </For>
      <For each={props.results.itineraries} keyed={false}>
        {(it, index) => (
          <>
            {index > 0 && index === props.results.sure ? <h3 class="planner-check-title">{t('plan.toCheck')}</h3> : null}
            <ItineraryCard it={it()} index={index} selected={planner.active() === index} originName={props.results.originName}
              destName={props.results.destName} onSelect={planner.select} onGuide={planner.startGuide} onShare={planner.share} />
          </>
        )}
      </For>
    </>
  );
}

const beforeOf = (view: View) => ('before' in view ? view.before : undefined);
const asOf = (view: View) => ('asked' in view ? view.asked : undefined);

export function Results(props: { planner: Planner }) {
  const view = () => props.planner.view();
  const as = <K extends View['kind']>(...kinds: K[]) => {
    const current = view();
    return (kinds as string[]).includes(current.kind) ? (current as Extract<View, { kind: K }>) : null;
  };
  return (
    <Switch>
      <Match when={view().kind === 'empty'}>
        <div class="plan-empty-state">
          <CompassLargeIcon />
          <div class="plan-empty-title">{t('plan.emptyTitle')}</div>
          <div class="plan-empty-desc">{t('plan.emptyDesc')}</div>
        </div>
      </Match>
      <Match when={view().kind === 'loading'}>
        <div class="planner-loading-state">
          <div class="planner-loading-spinner" />
          <div class="planner-loading-label">{t('plan.calculating')}</div>
        </div>
      </Match>
      <Match when={as('results')}>
        {(results) => <RouteList planner={props.planner} results={results() as ResultsView} />}
      </Match>
      <Match when={as('not_found')}>
        {(failure) => (
          <div class="planner-state-card">
            <div class="planner-state-badge planner-state-badge--danger">!</div>
            <div class="planner-state-title">{failureText(failure()).title}</div>
            <div class="planner-state-desc">{failureText(failure()).desc}</div>
            <div class="planner-state-hint">{t('plan.notFoundHint')}</div>
          </div>
        )}
      </Match>
      <Match when={as('no_routes')}>
        {(failure) => (
          <div class="planner-state-card planner-state-card--muted">
            <div class="planner-state-badge planner-state-badge--muted">?</div>
            <div class="planner-state-title">{failureText(failure()).title}</div>
            <div class="planner-state-desc--tight">{failureText(failure()).desc}</div>
            <Show when={asOf(failure())}>{(asked) => <WishNote planner={props.planner} asked={asked()} />}</Show>
            <Show when={beforeOf(failure())}>
              {(before) => <button type="button" class="btn btn-secondary btn-sm" id="plan-go-back" onClick={() => props.planner.goBack(before())}>{t('plan.goBack')}</button>}
            </Show>
          </div>
        )}
      </Match>
      <Match when={as('network_error')}>
        {(failure) => (
          <div class="planner-error-card">
            <div class="planner-error-icon">!</div>
            <div class="planner-error-title planner-error-title--lg">{failureText(failure() as NetworkFailure).title}</div>
            <div class="planner-error-desc planner-error-desc--spaced">{failureText(failure() as NetworkFailure).desc}</div>
            <button type="button" class="btn-primary plan-retry-btn" onClick={() => void props.planner.search()}>
              <span>{t('plan.retryConn')}</span>
            </button>
          </div>
        )}
      </Match>
    </Switch>
  );
}
