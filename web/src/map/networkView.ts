/** Framing, theme colours and popups of the network map that need the page around it. */
import type L from 'leaflet';
import { refreshMarkerPopup } from '../shared/a11y/mapPopup';
import { prefersReducedMotion } from '../shared/settings';
import type { Tokens } from './networkFleet';

export function readTokens(): Tokens {
  const style = getComputedStyle(document.documentElement);
  const token = (name: string) => style.getPropertyValue(name).trim();
  return { neutral: token('--text-muted'), ring: token('--bg-surface'), live: token('--accent-live'), estimated: token('--accent-warning') };
}

/** Catalonia below the landing page's hero card and above its bottom sheet. */
export function frameCatalonia(map: L.Map): void {
  const desktop = (window.innerWidth || 1280) >= 960;
  map.fitBounds([[40.52, 0.16], [42.86, 3.33]], {
    paddingTopLeft: [24, desktop ? 360 : 280], paddingBottomRight: [24, desktop ? 70 : 190], maxZoom: 9, animate: false,
  });
}

/** Pans so that an opened popup is not hidden under the hero card or the bottom sheet. */
export function panPopupIntoView(map: L.Map, popup: L.Popup): void {
  const body = document.body.classList;
  if (!body.contains('is-landing-view') || body.contains('is-map-explore')) return;
  requestAnimationFrame(() => {
    const element = popup.getElement();
    if (!element || !popup.isOpen()) return;
    const box = element.getBoundingClientRect();
    const view = map.getContainer().getBoundingClientRect();
    if (!box.width || !box.height || !view.width || !view.height) return;
    const pad = 16;
    let top = view.top + pad;
    let bottom = view.bottom - pad;
    const left = view.left + pad;
    const right = view.right - pad;
    const hero = document.querySelector('#view-landing .landing-hero-card')?.getBoundingClientRect();
    if (hero && box.right > hero.left && box.left < hero.right && hero.bottom > top && hero.top < view.bottom) {
      top = Math.max(top, hero.bottom + 14);
    }
    const sheet = document.getElementById('landing-discovery-sheet')?.getBoundingClientRect();
    if (sheet && box.right > sheet.left && box.left < sheet.right && sheet.top < bottom && sheet.top > view.top) {
      bottom = Math.min(bottom, sheet.top - 14);
    }
    let dx = 0;
    let dy = 0;
    if (box.left < left) dx = box.left - left;
    else if (box.right > right) dx = box.right - right;
    if (box.top < top) dy = box.top - top;
    else if (box.bottom > bottom) dy = Math.min(box.bottom - bottom, Math.max(0, box.top - top));
    if (Math.abs(dx) >= 2 || Math.abs(dy) >= 2) {
      map.panBy([Math.round(dx), Math.round(dy)], { animate: !prefersReducedMotion(), duration: 0.25 });
    }
  });
}

/** Redraws an open popup, keeping its opened notices and the focus on the toggle. */
export function refreshPopup(popup: L.Popup, build: (notices: { ghostNoticeOpen: boolean; sourceNoticeOpen: boolean }) => string): void {
  const before = popup.getElement();
  const sourceNoticeOpen = Boolean(before?.querySelector('.map-popup-source-notice.is-open'));
  const sourceFocused = before?.querySelector('[data-toggle-source-notice]') === document.activeElement;
  refreshMarkerPopup(
    { isPopupOpen: () => popup.isOpen(), getPopup: () => popup, setPopupContent: (html) => popup.setContent(html) },
    ({ ghostNoticeOpen }) => build({ ghostNoticeOpen, sourceNoticeOpen }),
  );
  if (sourceFocused) popup.getElement()?.querySelector<HTMLElement>('[data-toggle-source-notice]')?.focus({ preventScroll: true });
}
