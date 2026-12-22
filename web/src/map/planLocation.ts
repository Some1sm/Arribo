/**
 * The visitor on the planner map: a blue dot when the position is already allowed, else a
 * hint whose button asks for it. Nothing opens the browser's dialog by itself.
 */
import L from 'leaflet';
import { geolocationPermission } from '../shared/geolocation';
import { t } from '../shared/i18n/runtime';
import { esc } from '../shared/text';

const DISMISSED_KEY = 'arribo_loc_hint_dismissed';
type HintState = 'denied' | 'insecure' | 'unsupported' | 'error';

const dismissed = (): boolean => {
  try { return window.sessionStorage.getItem(DISMISSED_KEY) === '1'; } catch { return false; }
};

export function createPlanLocation(map: L.Map) {
  let hint: HintState | null = null;
  let badge: HTMLDivElement | null = null;
  let dot: L.Marker | null = null;
  let circle: L.Circle | null = null;
  let suspended = false;
  let hidden = false;
  let gone = false;

  const hideBadge = () => {
    if (badge) badge.style.display = 'none';
  };

  function showHint(state: HintState): void {
    hint = state;
    if (!badge) {
      badge = document.createElement('div');
      badge.id = 'user-location-badge';
      badge.className = 'user-location-badge';
      badge.setAttribute('role', 'status');
      map.getContainer().appendChild(badge);
      badge.addEventListener('click', (e) => {
        const target = e.target as Element;
        if (target.closest('.user-location-badge-close')) {
          try { window.sessionStorage.setItem(DISMISSED_KEY, '1'); } catch { /* this page only */ }
          hideBadge();
          hint = null;
        } else if (target.closest('.user-location-badge-retry')) {
          hideBadge();
          request();
        }
      });
    }
    const message = t(`map.loc.${state}`);
    badge.innerHTML = `<button type="button" class="user-location-badge-retry">${esc(message)}</button>`
      + `<button type="button" class="user-location-badge-close" aria-label="${esc(t('map.loc.closeAria'))}">✕</button>`;
    badge.style.display = hidden ? 'none' : 'flex';
  }

  function showDot(lat: number, lon: number, accuracy: number): void {
    const radius = Number.isFinite(accuracy) && accuracy > 0 ? Math.min(accuracy, 500) : 0;
    if (!dot) {
      const icon = L.divIcon({
        html: '<div class="user-location-dot"><div class="user-location-pulse"></div></div>',
        className: 'user-location-marker',
        iconSize: [22, 22],
        iconAnchor: [11, 11],
      });
      dot = L.marker([lat, lon], { icon, zIndexOffset: 6000, interactive: false, keyboard: false }).addTo(map);
      if (radius) {
        circle = L.circle([lat, lon], { radius, color: '#3b82f6', weight: 1, opacity: 0.35, fillColor: '#3b82f6', fillOpacity: 0.08, interactive: false }).addTo(map);
      }
      return;
    }
    dot.setLatLng([lat, lon]);
    if (circle && radius) circle.setLatLng([lat, lon]).setRadius(radius);
    else if (circle) {
      circle.remove();
      circle = null;
    }
  }

  function request(): void {
    if (!navigator.geolocation || !window.isSecureContext) {
      showHint(!window.isSecureContext ? 'insecure' : 'unsupported');
      return;
    }
    navigator.geolocation.getCurrentPosition(
      (position) => {
        if (gone) return;
        hint = null;
        hideBadge();
        showDot(position.coords.latitude, position.coords.longitude, position.coords.accuracy);
      },
      // 1 = denied: browsers never ask again; it is unblocked in the address bar.
      (error) => { if (!gone) showHint(error.code === 1 ? 'denied' : 'error'); },
      { enableHighAccuracy: true, timeout: 10000, maximumAge: 60000 },
    );
  }

  if (!dismissed()) {
    void geolocationPermission().then((state) => {
      if (gone) return;
      if (state === 'granted') request();
      else if (state === 'prompt') showHint('error');
    });
  }

  return {
    /** Picking a point on the map: the hint would cover it. */
    setSuspended(on: boolean): void {
      hidden = on;
      if (on) {
        if (badge && badge.style.display !== 'none') {
          suspended = true;
          hideBadge();
          badge.setAttribute('aria-hidden', 'true');
        }
        return;
      }
      if (badge && !dismissed() && (suspended || hint)) {
        badge.style.display = 'flex';
        badge.removeAttribute('aria-hidden');
      }
      suspended = false;
    },
    relabel(): void {
      if (hint && badge && badge.style.display !== 'none') showHint(hint);
    },
    destroy(): void {
      gone = true;
    },
  };
}
