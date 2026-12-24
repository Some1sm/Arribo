/** `#map-card`: the map of the open line with its title, counters, traffic and size controls. */
import { createEffect, createMemo, createSignal, For, onSettled, Show } from 'solid-js';
import type { LineMap, VehicleCard } from '../../../map/types';
import { ApiError, isAbortError, LatestRequest } from '../../../shared/api/client';
import type { SpeedsResponse } from '../../../shared/api/compare';
import { stopId } from '../../../shared/api/line';
import { isRailLineId } from '../../../shared/colors';
import { t } from '../../../shared/i18n/runtime';
import { currentTheme, nerdMode, theme } from '../../../shared/settings';
import { LoadFailed, loadModule } from '../../../shared/ui/lazyView';
import { showToast } from '../../../shared/ui/toast';
import { catalog, catalogLine } from '../state/catalog';
import { inspectStop } from '../state/dialogs';
import { explore, toggleExplore } from '../state/explore';
import { lineFailed, lineView, lineViewNow, onVehicles, selectedVehicle, targetStopId, vehicleCounts, vehiclesNow, type LineView } from '../state/line';
import { connectLineMap } from '../state/lineMap';
import { activeLine, direction, routeNow } from '../state/route';
import { lineOnMap, SECOND_COLOR, showsBoth } from './map/lineOnMap';
import { MapResize } from './map/MapResize';
import { measuredStretches, MIN_RUNS, SPEED_DAYS, speedColor, speedScale } from './map/speeds';
import { pickVehicle, shareVehicle } from '../state/vehicleActions';
import { VehicleDialog } from '../VehicleDialog';
import { lineLabel } from '../../../shared/lineCode';

/** Operator and code of a line id: `moventis:C-10`, or `3` for a town line. */
function splitLineId(id: string): { agency: string; line: string } {
  const at = isRailLineId(id) ? id.indexOf(':') : -1;
  return at < 0 ? { agency: 'mataro', line: id } : { agency: id.slice(0, at), line: id.slice(at + 1) };
}

export function MapCard(props: { active: boolean }) {
  const [map, setMap] = createSignal<LineMap | null>(null);
  const [speedsOn, setSpeeds] = createSignal(false);
  /** Some stretch on the map has too few trips for an average. */
  const [fewTrips, setFewTrips] = createSignal(false);
  const [card, setCard] = createSignal<VehicleCard | null>(null);
  const [opened, setOpened] = createSignal(false);
  const [broken, setBroken] = createSignal(false);
  let container: HTMLDivElement | undefined;
  let resize: { reset: () => void } | undefined;
  /** The view the map has drawn: vehicles of another one wait for it. */
  let drawn: LineView | null = null;

  const code = () => {
    const data = lineView()?.data;
    const line = activeLine();
    return String(data?.code || data?.id || catalogLine(line, catalog())?.code || line || '');
  };

  function counter(): string | null {
    const view = lineView();
    if (!view) return lineFailed() ? '—' : null;
    const { live, estimated, predicted } = vehicleCounts();
    const total = live + estimated;
    const mode = view.data['mode'];
    if (mode && mode !== 'Bus' && total) return t(live ? 'map.railPlaced' : 'map.railEstimated', { n: total });
    if (live && estimated) return t(estimated === 1 ? 'map.mixedOne' : 'map.mixedMany', { live, est: estimated, total });
    if (live) return t(live === 1 ? 'map.liveOne' : 'map.liveMany', { n: live });
    if (estimated) {
      return predicted
        ? t(estimated === 1 ? 'map.estPredOne' : 'map.estPredMany', { n: estimated })
        : t(estimated === 1 ? 'map.estOne' : 'map.estMany', { n: estimated });
    }
    // An operator that publishes no bus positions: say so, not "no buses in service".
    const operator = catalog().operators.find((o) => o.id === String(view.data.agencyId ?? ''));
    if (operator?.positions === 'none') return t('map.noPositions', { op: operator.shortName || operator.name });
    // We only know what we see, not whether they are running.
    return t('map.noneSeen');
  }

  /** Both directions of a line, from the answer or, before it, from the catalogue. */
  function legend(): Array<{ name: string; color: string }> | null {
    const line = activeLine();
    if (!line) return null;
    const view = lineView();
    const known = catalogLine(line, catalog());
    const data = view?.data;
    if (data ? !showsBoth(data, view.direction) : direction() !== 'both') return null;
    const dirs = data ? (data.allDirections && data.allDirections.length >= 2 ? data.allDirections : data.directions ?? []) : known?.directions ?? [];
    if (dirs.length < 2 && !data?.secondaryStops?.length && !data?.secondaryCoords?.length) return null;
    return [
      { name: dirs[0]?.name || t('app.dirN', { id: 1 }), color: data?.color || known?.color || 'var(--c10-primary)' },
      { name: dirs[1]?.name || t('app.dirN', { id: 2 }), color: data?.secondaryColor || SECOND_COLOR },
    ];
  }

  const close = () => setCard(null);

  function show(ready: LineMap, view: LineView): void {
    const next = lineOnMap(view, targetStopId());
    drawn = view;
    ready.showLine(next, { fit: view.fit });
    ready.setVehicles(vehiclesNow());
  }

  onSettled(() => {
    let alive = true;
    let made: LineMap | null = null;
    let disconnect = () => {};
    const off = onVehicles((vehicles) => {
      const now = lineViewNow();
      if (drawn && now?.line === drawn.line && now.direction === drawn.direction) made?.setVehicles(vehicles);
    });
    void loadModule(() => import('../../../map/lineMap')).then(({ createLineMap }) => {
      if (!alive || !container) return;
      made = createLineMap(container, {
        theme: currentTheme(),
        handlers: {
          onStop: (stop) => inspectStop({ id: stopId(stop), name: stop.name, seq: stop.seq ?? null, direction: routeNow().direction }),
          onVehicle: (vehicle, html) => {
            pickVehicle(vehicle);
            setOpened(true);
            setCard({ html: () => html });
          },
          onVehicleNews: (html) => setCard((open) => open && (html === null ? { ...open, gone: true } : { html: () => html })),
        },
      });
      const view = lineViewNow();
      if (view) show(made, view);
      disconnect = connectLineMap(made);
      setMap(made);
    }).catch((err: unknown) => {
      console.error('Error initializing map:', err);
      if (alive) setBroken(true);
    });
    return () => {
      alive = false;
      off();
      disconnect();
      made?.destroy();
    };
  });

  createEffect(
    () => [map(), lineView()] as const,
    ([ready, view]) => {
      if (!ready || view === drawn) return;
      if (!view) {
        drawn = null;
        ready.clear();
        close();
      } else {
        if (drawn?.line !== view.line) close();
        show(ready, view);
      }
    },
  );
  // A new target stop only restyles: the map sees the same route.
  createEffect(
    () => targetStopId(),
    (id) => {
      const ready = map();
      if (ready && drawn) ready.showLine(lineOnMap(drawn, id), { fit: false });
    },
  );
  createEffect(() => [map(), selectedVehicle()] as const, ([ready, id]) => { ready?.selectVehicle(id); });
  createEffect(() => [map(), theme()] as const, ([ready]) => { ready?.setTheme(currentTheme()); });

  // Entering the line view: the height is the stylesheet's again and, once the layout has
  // settled, the route is fitted into what the panels leave free.
  createEffect(
    () => (props.active ? activeLine() : null),
    (line) => {
      if (!line) {
        close();
        return undefined;
      }
      resize?.reset();
      const settle = () => {
        const ready = map();
        ready?.refreshSize();
        ready?.fitRoute();
      };
      const timers = [setTimeout(settle, 100), setTimeout(settle, 350)];
      return () => timers.forEach(clearTimeout);
    },
  );
  createEffect(
    explore,
    (_, previous) => {
      if (previous === undefined) return undefined;
      // The line panel moves first; then the map measures itself again.
      const frame = requestAnimationFrame(() => {
        map()?.refreshSize();
        map()?.fitRoute();
      });
      return () => cancelAnimationFrame(frame);
    },
  );

  /**
   * The speeds are for those who turned the technical data on. Operators that publish no positions leave nothing
   * to measure, unless another source follows some of their lines.
   */
  const offersSpeeds = () => {
    const line = activeLine();
    if (!line || !nerdMode()) return false;
    const { agency } = splitLineId(line);
    const operator = catalog().operators.find((o) => o.id === agency);
    return operator?.positions !== 'none' || Boolean(operator.someLinesLive);
  };
  const speeds = () => speedsOn() && offersSpeeds();
  const scale = () => speedScale(lineView()?.data['mode']);

  const request = new LatestRequest();
  onSettled(() => () => request.dispose());
  /** What to ask for, as text: a refresh of the same view does not ask again. */
  const wanted = createMemo(() => {
    const view = speeds() ? lineView() : null;
    return view ? `${view.line} ${view.direction}` : '';
  });
  createEffect(
    () => [map(), wanted()] as const,
    ([ready, asked]) => {
      if (!ready) return;
      ready.setSpeeds(null);
      const line = lineViewNow()?.line;
      if (!asked || !line) {
        request.cancel();
        return;
      }
      const { agency, line: lineCode } = splitLineId(line);
      const off = (message: string) => {
        setSpeeds(false);
        showToast(message);
      };
      request.json<SpeedsResponse>(`/api/analytics/speeds?agency=${encodeURIComponent(agency)}&line=${encodeURIComponent(lineCode)}&days=${SPEED_DAYS}`).then(
        (answer) => {
          const view = lineViewNow();
          if (!view || view.line !== line) return;
          const { path, secondaryPath } = lineOnMap(view, null);
          const stretches = measuredStretches([path, secondaryPath], answer.directions ?? []);
          setFewTrips(stretches.some((s) => s.few));
          if (stretches.length) ready.setSpeeds(stretches.map((s) => ({ ...s, color: speedColor(s.kmh, speedScale(view.data['mode'])) })));
          else off(t('line.speedNone'));
        },
        (err: unknown) => {
          if (isAbortError(err)) return;
          // An operator or line that is not followed answers 400 or 404.
          const status = err instanceof ApiError ? err.status : 0;
          if (status !== 400 && status !== 404) console.warn('Speed fetch error:', err);
          off(t(status === 400 || status === 404 ? 'line.speedNone' : 'line.speedFailed'));
        },
      );
    },
  );

  return (
    <div class="map-card" id="map-card" data-workspace-card="map">
      <div class="map-header">
        <div>
          <h3 class="card-title map-card-title">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6" /><line x1="8" y1="2" x2="8" y2="18" /><line x1="16" y1="6" x2="16" y2="22" /></svg>
            <span id="map-line-title">{activeLine() ? t('map.lineTitle', { code: lineLabel({ code: code(), name: lineView()?.data.name ?? catalogLine(activeLine(), catalog())?.name }) }) : ''}</span>
          </h3>
          <span class="map-header-hint">{t('line.mapHint')}</span>
        </div>
        <div class="map-controls-group">
          <span class="map-bus-counter-tag" id="map-bus-counter-tag">
            <Show
              when={counter()}
              fallback={<><svg class="u-icon-inline" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3" /><path d="M9.3 17.5h5.4" /><path d="M2 11.6h20" /><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4" /><circle cx="7" cy="17.5" r="2.3" /><circle cx="17" cy="17.5" r="2.3" /></svg>…</>}
            >
              {(text) => <>{text()}</>}
            </Show>
          </span>
          <button
            type="button"
            class={['btn-map-control btn-traffic-toggle', { active: speeds() }]}
            aria-pressed={speeds() ? 'true' : 'false'}
            id="btn-map-toggle-traffic"
            title={t('line.trafficTitle')}
            hidden={!offersSpeeds()}
            onClick={() => setSpeeds((on) => !on)}
          >
            <span class="traffic-dot" />
            <span>{t('line.traffic')}</span>
          </button>
          <button
            type="button"
            class={['btn-map-control', { active: explore() }]}
            id="btn-map-expand-width"
            aria-pressed={explore() ? 'true' : 'false'}
            title={t(explore() ? 'map.showPanelTitle' : 'map.exploreTitle')}
            onClick={() => toggleExplore()}
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="15 3 21 3 21 9" /><polyline points="9 21 3 21 3 15" /><line x1="21" y1="3" x2="14" y2="10" /><line x1="3" y1="21" x2="10" y2="14" /></svg>
            <span id="map-expand-label">{t(explore() ? 'map.showPanel' : 'map.wide')}</span>
          </button>
        </div>
      </div>

      <div class="map-direction-legend" id="map-direction-legend" role="region" aria-label={t(speeds() ? 'line.speedKeyAria' : 'map.dirLegendAria')} hidden={!speeds() && !legend()}>
        <Show when={speeds()}>
          <span class="map-dir-legend-label map-speed-key">{t('line.speedKey', { n: SPEED_DAYS })}</span>
          <div class="map-dir-legend-items" id="map-speed-legend">
            <For each={[['speed-dot-slow', `< ${scale().slow}`], ['speed-dot-middle', `${scale().slow}–${scale().fast}`], ['speed-dot-fast', `> ${scale().fast}`]] as const}>
              {([band, text]) => (
                <span class="map-dir-legend-item">
                  <span class={['map-dir-legend-dot', band]} aria-hidden="true" />
                  <span>{text}</span>
                </span>
              )}
            </For>
            <Show when={fewTrips()}>
              <span class="map-dir-legend-item" id="map-speed-few">
                <span class="map-dir-legend-dot speed-dot-few" aria-hidden="true" />
                <span>{t('line.speedFew', { n: MIN_RUNS })}</span>
              </span>
            </Show>
          </div>
        </Show>
        <Show when={!speeds() && legend()}>
          {(items) => (
            <>
              <span class="map-dir-legend-label">{t('map.dirLegendLabel')}</span>
              <div class="map-dir-legend-items">
                <For each={items()} keyed={false}>
                  {(item) => (
                    <span class="map-dir-legend-item">
                      <span class="map-dir-legend-dot" aria-hidden="true" style={{ '--dir-dot-color': item().color }} />
                      <span>{item().name}</span>
                    </span>
                  )}
                </For>
              </div>
            </>
          )}
        </Show>
      </div>

      <Show when={broken()}><LoadFailed /></Show>
      <div id="map-container" role="group" aria-label={t('map.canvasAria')} hidden={broken()} ref={(el) => { container = el; }} />

      <MapResize target={() => container} onResize={() => map()?.refreshSize()} ref={(api) => { resize = api; }} />

      <Show when={opened()}>
        <VehicleDialog id="vehicle-modal" card={card()} onShare={shareVehicle} onClose={close} />
      </Show>
    </div>
  );
}
