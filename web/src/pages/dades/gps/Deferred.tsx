/** The GPS section: its code, the map and Leaflet load when it comes near the screen. */
import { createSignal, Loading, onSettled, Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { lazyView } from '../../../shared/ui/lazyView';
import { SignalOffIcon } from '../shell/icons';

const GpsSection = lazyView(() => import('./Section'));

export interface GpsProps {
  hours: number;
  /** The operator the page's scope locks the map to, or null. */
  locked: string | null;
}

export function Placeholder(props: { ref?: (el: HTMLElement) => void }) {
  return (
    <section class="gps-gaps-card" id="gps-gaps-section" role="tabpanel" aria-labelledby="tab-dades-signal" ref={props.ref}>
      <div class="gps-gaps-head">
        <div class="data-health-header-left">
          <SignalOffIcon />
          <div>
            <h3 id="gps-gaps-title" class="gps-gaps-title">{t('dades.gpsTitle')}</h3>
            <p class="gps-gaps-subtitle" id="gps-gaps-subtitle">{t('dades.gpsSubtitle')}</p>
          </div>
        </div>
      </div>
      <p class="gps-gaps-summary" id="gps-gaps-summary">{t('dades.gpsLoading')}</p>
    </section>
  );
}

export function GpsDeferred(props: GpsProps) {
  const [near, setNear] = createSignal(false);
  let target: HTMLElement | undefined;
  onSettled(() => {
    if (!target || typeof IntersectionObserver !== 'function') {
      setNear(true);
      return undefined;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          observer.disconnect();
          setNear(true);
        }
      },
      { rootMargin: '200px' },
    );
    observer.observe(target);
    return () => observer.disconnect();
  });
  return (
    <Show when={near()} fallback={<Placeholder ref={(el) => (target = el)} />}>
      <Loading fallback={<Placeholder />}>
        <GpsSection hours={props.hours} locked={props.locked} />
      </Loading>
    </Show>
  );
}
