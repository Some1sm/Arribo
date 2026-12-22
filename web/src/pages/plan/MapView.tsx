/** The map side of the page. Leaflet loads after the first content. */
import { createEffect, createSignal, onSettled, Show, untrack } from 'solid-js';
import { lang, t } from '../../shared/i18n/runtime';
import { theme } from '../../shared/settings';
import { LoadFailed, loadModule } from '../../shared/ui/lazyView';
import type { ItineraryMap } from '../../map/itineraryMap';
import { FloatingListIcon } from './icons';
import type { Planner } from './planner';

export function MapView(props: { planner: Planner }) {
  const planner = untrack(() => props.planner);
  const { endpoints, sheet } = planner;
  let element!: HTMLDivElement;
  let map: ItineraryMap | null = null;
  const [broken, setBroken] = createSignal(false);

  onSettled(() => {
    let gone = false;
    void loadModule(() => import('../../map/itineraryMap')).then(({ createItineraryMap }) => {
      if (gone) return;
      map = createItineraryMap(element, { onClick: (lat, lon) => void endpoints.mapClicked(lat, lon) });
      planner.attachMap(map);
    }).catch((err: unknown) => {
      console.error('Error initializing map:', err);
      if (!gone) setBroken(true);
    });
    return () => {
      gone = true;
      map?.destroy();
    };
  });
  createEffect(theme, (value) => map?.setTheme(value));
  createEffect(lang, () => planner.relabel());

  const picking = () => endpoints.pickMode();

  return (
    <section class="plan-map-view" aria-label={t('plan.mapAria')}>
      <Show when={broken()}><LoadFailed /></Show>
      <div id="plan-map" hidden={broken()} ref={element} />
      <div class="plan-map-pick-banner" id="plan-map-pick-banner" role="status" aria-live="polite" hidden={!picking()}>
        <span class={['plan-map-pick-dot', { 'is-dest': picking() === 'dest' }]} id="plan-map-pick-dot" />
        <span id="plan-map-pick-text">{t(picking() === 'dest' ? 'plan.pickDestBanner' : 'plan.pickOriginBanner')}</span>
        <button type="button" class="plan-map-pick-cancel" id="btn-plan-map-pick-cancel" onClick={() => endpoints.setPickMode(null)}>
          {t('plan.pickCancel')}
        </button>
      </div>
      <button type="button" class="btn-floating-routes" id="btn-floating-routes" title={t('plan.floatingRoutesTitle')}
        style={sheet.state() === 'peek' && planner.view().kind === 'results' ? 'display:flex' : undefined} onClick={() => sheet.set('expanded')}>
        <FloatingListIcon />
        <span>{t('plan.floatingRoutes')}</span>
        <span class="floating-routes-badge" id="floating-routes-badge">{planner.routeCount() || ''}</span>
      </button>
    </section>
  );
}
