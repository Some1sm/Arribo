/** The landing page: search, network map, favourites, nearby stops and the list of lines. */
import { onSettled } from 'solid-js';
import { createNearby } from '../../../shared/stops/nearby';
import { t } from '../../../shared/i18n/runtime';
import { Favorites } from './Favorites';
import { Hero } from './Hero';
import { LineList } from './LineList';
import { NearbyStops, NearbyZoneDialog } from './NearbyStops';
import { NetworkMapSection } from './NetworkMapSection';
import { Stats } from './Stats';

export function Landing(props: { active: boolean }) {
  const nearby = createNearby();
  onSettled(() => () => nearby.dispose());
  return (
    <>
      <div class={['page-view', { active: props.active }]} id="view-landing">
        <Hero />
        <NetworkMapSection active={props.active} />
        {/* A window onto the map behind, between the hero and the sheet (desktop). */}
        <div class="landing-map-window">
          {/* On a phone the map's own credit would sit under a card: it is written here, in the gap. */}
          <p class="landing-map-credit">© <a href="https://carto.com/">CARTO</a> © <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a></p>
        </div>
        <div class="landing-discovery-sheet" id="landing-discovery-sheet">
          <div class="landing-sheet-handle" aria-hidden="true" />
          <button type="button" class="landing-sheet-expand-map-btn" id="btn-landing-expand-map" aria-label={t('netMap.showMapWindow')}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6" /><line x1="8" y1="2" x2="8" y2="18" /><line x1="16" y1="6" x2="16" y2="22" /></svg>
            <span>{t('netMap.showMapWindow')}</span>
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
          </button>
          <Favorites active={props.active} />
          <NearbyStops nearby={nearby} active={props.active} />
          <LineList />
          <Stats />
        </div>
      </div>
      <NearbyZoneDialog nearby={nearby} />
    </>
  );
}
