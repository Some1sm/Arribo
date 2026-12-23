/** `#map-card`: the map of the open line with its title, counters, traffic and size controls. */
import { createEffect, createSignal, For, onSettled, Show } from 'solid-js';
import type { LineMap, VehicleCard } from '../../../map/types';
import { LatestRequest, isAbortError } from '../../../shared/api/client';
import { stopId } from '../../../shared/api/line';
import { isRailLineId } from '../../../shared/colors';
import { t } from '../../../shared/i18n/runtime';
import { currentTheme, theme } from '../../../shared/settings';
import { LoadFailed, loadModule } from '../../../shared/ui/lazyView';
import { catalog, catalogLine } from '../state/catalog';
import { inspectStop } from '../state/dialogs';
import { explore, toggleExplore } from '../state/explore';
import { lineFailed, lineView, lineViewNow, onVehicles, selectedVehicle, selectVehicle, targetStopId, vehicleCounts, vehiclesNow, type LineView } from '../state/line';
import { connectLineMap } from '../state/lineMap';
import { activeLine, direction, routeNow } from '../state/route';
import { lineOnMap, SECOND_COLOR, showsBoth } from './map/lineOnMap';
import { MapResize } from './map/MapResize';
import { shareVehicle } from '../state/vehicleActions';
import { VehicleDialog } from '../VehicleDialog';

interface TrafficAnswer {
  success?: boolean;
  segments?: Record<string, unknown>[];
}

export function MapCard(props: { active: boolean }) {
  const [map, setMap] = createSignal<LineMap | null>(null);
  const [traffic, setTraffic] = createSignal(false);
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
            const id = String(vehicle.tripId || vehicle.vehicleId || '');
            selectVehicle(id || null);
            made?.selectVehicle(id || null);
            setOpened(true);
            setCard({ html: () => html });
          },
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

  const request = new LatestRequest();
  onSettled(() => () => request.dispose());
  createEffect(
    () => {
      const view = lineView();
      return [map(), traffic(), view?.line ?? null, view?.direction ?? null] as const;
    },
    ([ready, on, line, dir]) => {
      if (!ready) return;
      ready.setTraffic(null);
      if (line && isRailLineId(line)) {
        // Traffic is measured from the town's buses only.
        if (on) setTraffic(false);
        return;
      }
      if (!on || !line) {
        request.cancel();
        return;
      }
      request.json<TrafficAnswer>(`/api/mataro/line/${encodeURIComponent(line)}/traffic?direction=${encodeURIComponent(dir ?? '0')}`).then(
        (res) => { if (res.success && Array.isArray(res.segments)) ready.setTraffic(res.segments); },
        (err: unknown) => { if (!isAbortError(err)) console.warn('Traffic fetch error:', err); },
      );
    },
  );

  return (
    <div class="map-card" id="map-card" data-workspace-card="map">
      <div class="map-header">
        <div>
          <h3 class="card-title map-card-title">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6" /><line x1="8" y1="2" x2="8" y2="18" /><line x1="16" y1="6" x2="16" y2="22" /></svg>
            <span id="map-line-title">{activeLine() ? t('map.lineTitle', { code: code() }) : ''}</span>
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
            class={['btn-map-control btn-traffic-toggle', { active: traffic() }]}
            id="btn-map-toggle-traffic"
            title={t('line.trafficTitle')}
            hidden={isRailLineId(activeLine())}
            onClick={() => setTraffic((on) => !on)}
          >
            <span class="traffic-dot traffic-dot-live" />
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

      <div class="map-direction-legend" id="map-direction-legend" role="region" aria-label={t('map.dirLegendAria')} hidden={!legend()}>
        <Show when={legend()}>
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
