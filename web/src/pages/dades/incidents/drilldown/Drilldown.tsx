/** The panel that investigates one delay record: what happened, and the evidence for it. */
import { createEffect, createSignal, Match, onSettled, Show, Switch } from 'solid-js';
import type { Episode, IncidentTrip, InspectResponse } from '../../../../shared/api/gaps';
import { ModalFocusManager } from '../../../../shared/a11y/modal';
import { isAbortError, LatestRequest } from '../../../../shared/api/client';
import { t } from '../../../../shared/i18n/runtime';
import type { InspectTarget } from '../parts';
import { Facts } from './Facts';
import { contextDetail, hhmm, matchTrip, runOf, sampleRows } from './model';
import { Notes } from './Notes';
import { Samples } from './Samples';
import { TripCard } from './TripCard';
import { codeOf } from '../../common/colors';
import { Rich } from '../../common/Rich';

type Status =
  | { kind: 'loading' }
  | { kind: 'missing'; error: string }
  | { kind: 'failed'; error: string }
  | { kind: 'ready'; data: InspectResponse; episode: Episode };

interface Props {
  target: InspectTarget;
  trips: readonly IncidentTrip[] | undefined;
  onClose: () => void;
  onTrips: () => void;
}

function Body(props: Props & { data: InspectResponse; episode: Episode }) {
  let jump = () => {};
  const context = () => {
    const rows = sampleRows(props.episode);
    const clicked = rows.find((row) => row.isClicked);
    const below =
      runOf(props.episode) && rows.length
        ? t('dades.invContextBelow', { from: hhmm(rows[0]!.time), to: hhmm(rows[rows.length - 1]!.time) })
        : '';
    return t('dades.invContextStop', {
      stop: (clicked ? clicked.stopName : props.data.stopName || props.target.stop) ?? '',
      at: clicked?.time ? t('dades.invContextAt', { time: hhmm(clicked.time) }) : '',
      detail: contextDetail(props.episode),
      below,
    });
  };
  return (
    <>
      <Notes episode={props.episode} onJump={() => jump()} />
      <p class="drilldown-context"><Rich text={context()} /></p>
      <Show when={matchTrip(props.episode, props.trips)}>{(trip) => <TripCard trip={trip()} onTrips={props.onTrips} />}</Show>
      <Samples episode={props.episode} jumpRef={(fn) => (jump = fn)} />
      <p class="drilldown-legend">{t('dades.invLegend')}</p>
    </>
  );
}

export default function Drilldown(props: Props) {
  const [status, setStatus] = createSignal<Status>({ kind: 'loading' });
  const request = new LatestRequest();
  let panel!: HTMLDivElement;
  let title!: HTMLHeadingElement;

  createEffect(
    () => props.target,
    (target) => {
      setStatus({ kind: 'loading' });
      const params = new URLSearchParams({ line: target.line, stop: target.stop });
      if (target.at > 0) params.set('at', String(target.at));
      if (target.vehicle) params.set('vehicle', target.vehicle);
      panel.scrollIntoView?.({ behavior: 'smooth' });
      title.focus({ preventScroll: true });
      request.json<InspectResponse>(`/api/analytics/incidents/inspect?${params}`).then(
        (data) => {
          if (!data || data.found === false) setStatus({ kind: 'missing', error: data?.error || '' });
          else setStatus({ kind: 'ready', data, episode: data.episode ?? {} });
        },
        (err: unknown) => {
          if (!isAbortError(err)) setStatus({ kind: 'failed', error: (err as Error).message });
        },
      );
    },
  );

  onSettled(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented || ModalFocusManager.isOpen()) return;
      event.preventDefault();
      props.onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('keydown', onKey);
      request.dispose();
    };
  });

  const ready = () => {
    const s = status();
    return s.kind === 'ready' ? s : null;
  };
  const error = (kind: 'missing' | 'failed') => {
    const s = status();
    return s.kind === kind ? s : null;
  };

  return (
    <div id="incident-drilldown-panel" class="drilldown-panel" ref={panel}>
      <div class="drilldown-layout">
        <div class="drilldown-main">
          <div class="drilldown-header">
            <h3 class="drilldown-title" id="incident-drilldown-title" tabindex="-1" ref={title}>{t('dades.invPanelTitle')}</h3>
            <button
              type="button"
              class="btn-icon drilldown-close-btn"
              id="btn-close-incident-drilldown"
              aria-label={t('dades.modalCloseAria')}
              onClick={() => props.onClose()}
            >
              ×
            </button>
          </div>
          <div id="drilldown-content">
            <Switch>
              <Match when={status().kind === 'loading'}>
                <span class="u-text-muted">{t('dades.invLoading')}</span>
              </Match>
              <Match when={error('missing')}>
                {(s) => <span class="u-text-danger">{t('dades.invLoadError', { err: s().error })}</span>}
              </Match>
              <Match when={error('failed')}>
                {(s) => <span class="u-text-danger">{t('dades.invError', { err: s().error })}</span>}
              </Match>
              <Match when={ready()}>{(s) => <Body {...props} data={s().data} episode={s().episode} />}</Match>
            </Switch>
          </div>
        </div>
        <aside class="drilldown-aside" aria-label={t('dades.invAsideAria')}>
          <h4 class="drilldown-aside-title">{t('dades.invAsideAria')}</h4>
          <div id="drilldown-summary">
            <Switch>
              <Match when={error('missing')}>
                <p class="drilldown-no-samples">{t('dades.invNoSamples60', { line: codeOf(props.target.line), stop: props.target.stop })}</p>
              </Match>
              <Match when={ready()}>{(s) => <Facts episode={s().episode} />}</Match>
            </Switch>
          </div>
        </aside>
      </div>
    </div>
  );
}
