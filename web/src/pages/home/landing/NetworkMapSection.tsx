/** The live map of the whole network, with its filters, legend and full screen. */
import { createEffect, createSignal, For, onSettled, Show, untrack } from 'solid-js';
import type { LegendItem, NetworkCounts, NetworkFilter, NetworkMap, VehicleCard } from '../../../map/types';
import { openLineFrom } from '../../../shared/a11y/mapPopup';
import { OverlayCoordinator } from '../../../shared/a11y/overlays';
import { bindAccessibleTooltip } from '../../../shared/a11y/tooltip';
import { t } from '../../../shared/i18n/runtime';
import { theme } from '../../../shared/settings';
import { LoadFailed, loadModule } from '../../../shared/ui/lazyView';
import { catalog } from '../state/catalog';
import { onFleet, onWake } from '../state/fleet';
import { landingFilter } from '../state/landing';
import { openLine, route } from '../state/route';
import { VehicleDialog } from '../VehicleDialog';
import { badgeTexts } from './network/badge';
import { FilterDialog } from './network/FilterDialog';
import { filterCount, readFilter, saveFilter } from './network/filterStore';
import { isExploring, leaveMapWindow, onLanding, scrollToLandingTop, toggleExplore, watchMapWindow } from './network/landingScroll';
import { shareBus } from './network/share';

export { scrollToLandingTop };

const DESKTOP = '(min-width: 960px)';

export function NetworkMapSection(props: { active: boolean }) {
  const [map, setMap] = createSignal<NetworkMap | null>(null);
  const [near, setNear] = createSignal(false);
  const [counts, setCounts] = createSignal<NetworkCounts | null>(null);
  const [legend, setLegend] = createSignal<LegendItem[]>([]);
  const [filter, setFilter] = createSignal<NetworkFilter>(readFilter());
  const [filtering, setFiltering] = createSignal(false);
  const [vehicle, setVehicle] = createSignal<VehicleCard | null>(null);
  const [pressed, setPressed] = createSignal(false);
  const [busRoutes, setBusRoutes] = createSignal(false);
  const [zoomedIn, setZoomedIn] = createSignal(false);
  const [explore, setExplore] = createSignal(false);
  const [pillOpen, setPillOpen] = createSignal(false);
  const [hidden, setHidden] = createSignal(typeof document !== 'undefined' && document.hidden);

  let section!: HTMLElement;
  let container!: HTMLDivElement;
  let legendBox!: HTMLDivElement;
  let filterButton!: HTMLButtonElement;
  let helpButton!: HTMLButtonElement;
  let helpTooltip!: HTMLSpanElement;
  let instance: NetworkMap | null = null;
  const [broken, setBroken] = createSignal(false);

  /** Legend, buttons and wheel follow the window: background of the page, or full screen. */
  const syncWindow = () => {
    const exploring = isExploring();
    setExplore(exploring);
    const unreachable = onLanding() && !exploring;
    legendBox.inert = unreachable;
    legendBox.setAttribute('aria-hidden', String(unreachable));
    instance?.setWheelZoom(!unreachable);
    requestAnimationFrame(() => instance?.refreshSize());
  };

  /** Leaflet and the map code load only now: after the first content, when the section nears. */
  const load = async (gone: () => boolean) => {
    const { createNetworkMap } = await loadModule(() => import('../../../map/networkMap'));
    if (gone()) return;
    const created = createNetworkMap(container, {
      theme: untrack(theme),
      handlers: {
        onCounts: setCounts,
        onLegend: setLegend,
        onZoomedIn: (on) => setZoomedIn(on && onLanding()),
        openLine: (id) => openLine(id),
        openRailLine: (ref) => openLine(ref),
        onVehicle: (card) => {
          setPressed(true);
          setVehicle(card);
        },
      },
    });
    created.setUserFilter(untrack(filter));
    created.setLineFilter(untrack(landingFilter));
    instance = created;
    syncWindow();
    setMap(() => created);
  };

  onSettled(() => {
    let gone = false;
    let loading = false;
    document.body.classList.toggle('is-landing-view', !untrack(route).line);
    const unwatch = watchMapWindow(container, {
      changed: syncWindow,
      zoom: (event, direction) => instance?.zoomAt(event, direction),
    });
    const observer = typeof IntersectionObserver === 'undefined'
      ? null
      : new IntersectionObserver((entries) => setNear(entries[entries.length - 1]?.isIntersecting ?? false), { rootMargin: '200px 0px' });
    if (observer) observer.observe(section);
    else setNear(true);

    const visibility = () => setHidden(document.hidden);
    document.addEventListener('visibilitychange', visibility);
    const offFleet = onFleet((snapshot) => {
      if (running) instance?.applySnapshot(snapshot.vehicles);
    });
    const offWake = onWake(visibility);
    const desktop = window.matchMedia?.(DESKTOP);
    const widen = () => { if (desktop?.matches) setPillOpen(false); };
    desktop?.addEventListener('change', widen);
    const unbindTooltip = bindAccessibleTooltip(helpButton, helpTooltip, 'network-map-bus-routes-help');

    start = () => {
      if (loading) return;
      loading = true;
      // After the first content has been painted.
      requestAnimationFrame(() => { if (!gone) void load(() => gone).catch((err: unknown) => {
        console.error('Error initializing map:', err);
        loading = false;
        if (!gone) setBroken(true);
      }); });
    };
    if (untrack(wanted)) start();

    return () => {
      gone = true;
      start = () => {};
      unwatch();
      observer?.disconnect();
      document.removeEventListener('visibilitychange', visibility);
      offFleet();
      offWake();
      desktop?.removeEventListener('change', widen);
      unbindTooltip();
      instance?.destroy();
      instance = null;
    };
  });

  let start: () => void = () => {};
  let running = false;
  const wanted = () => props.active && near() && !hidden();

  createEffect(
    () => ({ on: wanted(), ready: map() }),
    ({ on, ready }) => {
      running = on;
      if (on) start();
      if (on) ready?.resume();
      else ready?.pause();
    },
  );

  createEffect(
    () => ({ ready: map(), all: catalog() }),
    ({ ready, all }) => ready?.setCatalog(all.all ?? all.available, all.operators),
  );
  createEffect(
    () => ({ ready: map(), value: theme() }),
    ({ ready, value }) => ready?.setTheme(value),
  );

  // The tab picked above the map: draw it and frame it. Not on the first look.
  let framed = untrack(landingFilter);
  createEffect(
    () => ({ ready: map(), value: landingFilter() }),
    ({ ready, value }) => {
      if (!ready) return;
      ready.setLineFilter(value);
      if (value !== framed) ready.fit();
      framed = value;
    },
  );

  // Going home scrolls to the map; leaving closes what belongs to it.
  let visit = untrack(route).visit;
  createEffect(route, (next) => {
    const moved = next.visit !== visit;
    visit = next.visit;
    if (next.line) {
      setFiltering(false);
      setZoomedIn(false);
      closeVehicle();
      OverlayCoordinator.dismissAll();
      leaveMapWindow();
    } else {
      document.body.classList.add('is-landing-view');
      if (moved) scrollToLandingTop();
      else syncWindow();
    }
  });

  const closeVehicle = () => {
    instance?.releaseVehicle();
    setVehicle(null);
  };

  const changeFilter = (next: NetworkFilter) => {
    setFilter(next);
    saveFilter(next);
    instance?.setUserFilter(next);
  };
  const toggleBusRoutes = () => {
    const on = !untrack(busRoutes);
    setBusRoutes(on);
    instance?.setAllBusRoutes(on);
  };
  const badge = () => badgeTexts(counts());

  return (
    <section class="landing-network-map-section" id="landing-network-map-section" aria-label={t('landing.networkMapLabel')} ref={(el) => { section = el; }}>
      <div class="landing-group-header">
        <div class="network-map-header-left">
          <h2>
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6" /><line x1="8" y1="2" x2="8" y2="18" /><line x1="16" y1="6" x2="16" y2="22" /></svg>
            <span>{t('landing.networkMap')}</span>
          </h2>
          <span class="landing-group-badge nerd-only" id="network-map-fleet-badge">{badge().full}</span>
          <button
            type="button"
            class={['network-map-fleet-pill nerd-only', { 'is-expanded': pillOpen() }]}
            id="network-map-fleet-pill"
            aria-expanded={pillOpen() ? 'true' : 'false'}
            aria-label={counts() ? undefined : t('netMap.fleetPillAria')}
            onClick={() => {
              if (!window.matchMedia?.(DESKTOP).matches) setPillOpen((open) => !open);
            }}
          >
            <span class="network-map-fleet-full" id="network-map-fleet-full">{badge().full}</span>
            <span class="network-map-fleet-compact" id="network-map-fleet-compact">{badge().compact}</span>
            <svg class="network-map-fleet-chevron" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
          </button>
        </div>
        <div class="network-map-header-tools">
          <button
            type="button"
            class="btn btn-ghost btn-sm network-map-reset-view-btn"
            id="network-map-reset-view"
            hidden={!zoomedIn()}
            aria-label={t('netMap.resetViewAria')}
            title={t('netMap.resetViewAria')}
            onClick={() => {
              setZoomedIn(false);
              instance?.resetView();
            }}
          >
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 12a9 9 0 1 0 3-6.7L3 8" /><path d="M3 3v5h5" /></svg>
            <span>{t('netMap.resetView')}</span>
          </button>
          <span class="network-map-bus-routes-wrap">
            <button
              type="button"
              class={['btn btn-ghost btn-sm', { active: busRoutes() }]}
              id="network-map-bus-routes-toggle"
              aria-pressed={busRoutes() ? 'true' : 'false'}
              onClick={toggleBusRoutes}
            >
              {busRoutes() ? t('netMap.hideBusRoutes') : t('netMap.showBusRoutes')}
            </button>
            <span class="network-map-help-wrap" id="network-map-bus-routes-help-wrap">
              <button
                type="button"
                class="network-map-help-btn"
                id="network-map-bus-routes-help"
                aria-label={t('netMap.busRoutesHelp')}
                aria-describedby="network-map-bus-routes-tooltip"
                ref={(el) => { helpButton = el; }}
              >
                ?
              </button>
              <span class="network-map-help-tooltip" id="network-map-bus-routes-tooltip" role="tooltip" hidden ref={(el) => { helpTooltip = el; }}>
                {t('netMap.busRoutesHelp')}
              </span>
            </span>
          </span>
          <div class="network-map-filter-wrap" id="network-map-filter-wrap">
            <button
              type="button"
              class={['btn btn-ghost btn-sm network-map-filter-btn', { active: filterCount(filter()) > 0 }]}
              id="network-map-filter-btn"
              aria-haspopup="dialog"
              aria-expanded={filtering() ? 'true' : 'false'}
              aria-controls="network-map-filter-menu"
              ref={(el) => { filterButton = el; }}
              onClick={(e) => {
                e.stopPropagation();
                setFiltering((open) => !open);
              }}
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="22 3 2 3 10 12.46 10 19 14 21 14 12.46 22 3" /></svg>
              <span>{t('netMap.filterBtn')}</span>
              <span class="network-map-filter-count" id="network-map-filter-count" hidden={filterCount(filter()) === 0}>{filterCount(filter())}</span>
            </button>
          </div>
        </div>
      </div>
      <div class="network-map-frame">
        <Show when={broken()}><LoadFailed /></Show>
        <div id="network-map-container" hidden={broken()} ref={(el) => { container = el; }} />
        <div class="network-map-legend" id="network-map-legend" hidden={legend().length === 0} ref={(el) => { legendBox = el; }}>
          <For each={legend()} keyed={false}>
            {(item) => (
              <span class="network-map-legend-item">
                <span class="network-map-legend-dot" style={{ background: item().color }} />
                {item().text}
              </span>
            )}
          </For>
        </div>
        <button
          type="button"
          class="btn-icon network-map-fullscreen-btn"
          id="network-map-fullscreen"
          aria-pressed={explore() ? 'true' : 'false'}
          title={explore() ? t('netMap.exitFullscreen') : t('netMap.fullscreen')}
          aria-label={explore() ? t('netMap.exitFullscreen') : t('netMap.fullscreen')}
          onClick={toggleExplore}
        >
          <svg class="fs-icon-enter" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 3H5a2 2 0 0 0-2 2v3" /><path d="M21 8V5a2 2 0 0 0-2-2h-3" /><path d="M3 16v3a2 2 0 0 0 2 2h3" /><path d="M16 21h3a2 2 0 0 0 2-2v-3" /></svg>
          <svg class="fs-icon-exit" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 3v3a2 2 0 0 1-2 2H3" /><path d="M21 8h-3a2 2 0 0 1-2-2V3" /><path d="M3 16h3a2 2 0 0 1 2 2v3" /><path d="M16 21v-3a2 2 0 0 1 2-2h3" /></svg>
        </button>
      </div>
      <FilterDialog
        open={filtering()}
        filter={filter()}
        onChange={changeFilter}
        onClose={() => setFiltering(false)}
        trigger={() => filterButton}
      />
      <Show when={pressed()}>
        <VehicleDialog
          id="network-vehicle"
          card={vehicle()}
          onShare={shareBus}
          onCardClick={(event) => { if (openLineFrom(event, { openLine, openRailLine: openLine })) closeVehicle(); }}
          onClose={closeVehicle}
        />
      </Show>
    </section>
  );
}
