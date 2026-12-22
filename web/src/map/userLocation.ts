/**
 * The visitor on a map: a blue dot with its accuracy. The position is read at once only when
 * that was allowed before; otherwise a small button asks for it, and only a press does.
 */
import L from 'leaflet';
import { geolocationPermission } from '../shared/geolocation';
import { LANG_EVENT, t } from '../shared/i18n/runtime';
import { esc } from '../shared/text';

const DISMISSED_KEY = 'arribo_loc_hint_dismissed';
type Problem = 'denied' | 'insecure' | 'unsupported' | 'error';

export function createUserLocation(map: L.Map): { destroy: () => void } {
  let marker: L.Marker | null = null;
  let circle: L.Circle | null = null;
  let badge: HTMLDivElement | null = null;
  let shown: Problem | null = null;
  let alive = true;

  const hide = () => {
    shown = null;
    if (badge) badge.style.display = 'none';
  };

  function hint(problem: Problem): void {
    shown = problem;
    if (!badge) {
      badge = document.createElement('div');
      badge.id = 'user-location-badge';
      badge.className = 'user-location-badge';
      badge.setAttribute('role', 'status');
      badge.addEventListener('click', (e) => {
        const target = e.target as Element;
        if (target.closest('.user-location-badge-close')) {
          try { sessionStorage.setItem(DISMISSED_KEY, '1'); } catch { /* this page only */ }
          hide();
        } else if (target.closest('.user-location-badge-retry')) {
          hide();
          request();
        }
      });
      L.DomEvent.disableClickPropagation(badge);
      map.getContainer().appendChild(badge);
    }
    badge.innerHTML = `<button type="button" class="user-location-badge-retry">${esc(t(`map.loc.${problem}`))}</button>` +
      `<button type="button" class="user-location-badge-close" aria-label="${esc(t('map.loc.closeAria'))}">✕</button>`;
    badge.style.display = 'flex';
  }

  function show(lat: number, lon: number, accuracy: number): void {
    const radius = Number.isFinite(accuracy) && accuracy > 0 ? Math.min(accuracy, 500) : 0;
    if (!marker) {
      const icon = L.divIcon({ html: '<div class="user-location-dot"><div class="user-location-pulse"></div></div>', className: 'user-location-marker', iconSize: [22, 22], iconAnchor: [11, 11] });
      marker = L.marker([lat, lon], { icon, zIndexOffset: 6000, interactive: false, keyboard: false }).addTo(map);
    } else {
      marker.setLatLng([lat, lon]);
    }
    if (!radius) {
      circle?.remove();
      circle = null;
    } else if (circle) {
      circle.setLatLng([lat, lon]).setRadius(radius);
    } else {
      circle = L.circle([lat, lon], { radius, color: '#3b82f6', weight: 1, opacity: 0.35, fillColor: '#3b82f6', fillOpacity: 0.08, interactive: false }).addTo(map);
    }
  }

  function request(): void {
    if (!navigator.geolocation || !window.isSecureContext) {
      hint(window.isSecureContext ? 'unsupported' : 'insecure');
      return;
    }
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        if (!alive) return;
        hide();
        show(pos.coords.latitude, pos.coords.longitude, pos.coords.accuracy);
      },
      // 1 = denied: browsers never ask again; it is unblocked in the address bar.
      (err) => { if (alive) hint(err?.code === 1 ? 'denied' : 'error'); },
      { enableHighAccuracy: true, timeout: 10000, maximumAge: 60000 },
    );
  }

  const relabel = () => { if (shown) hint(shown); };
  document.addEventListener(LANG_EVENT, relabel);

  let dismissed = false;
  try { dismissed = sessionStorage.getItem(DISMISSED_KEY) === '1'; } catch { /* ask */ }
  if (!dismissed) {
    void geolocationPermission().then((state) => {
      if (!alive) return;
      if (state === 'granted') request();
      else if (state === 'prompt') hint('error');
    });
  }

  return {
    destroy() {
      alive = false;
      document.removeEventListener(LANG_EVENT, relabel);
      badge?.remove();
      marker?.remove();
      circle?.remove();
    },
  };
}
