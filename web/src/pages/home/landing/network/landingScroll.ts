/**
 * The map behind the landing page: it folds away when the page scrolls down, comes back on a
 * pull at the top, zooms with the wheel rolled up there, and opens full screen.
 */
import { ModalFocusManager } from '../../../../shared/a11y/modal';
import { OverlayCoordinator } from '../../../../shared/a11y/overlays';
import { prefersReducedMotion } from '../../../../shared/settings';
import { isSideways } from '../../../../shared/sideways';

const OVERSCROLL_BLOCK = '.modal-backdrop.active, .landing-search-results-dropdown, .landing-op-row.is-expanded, .network-map-filter-menu';

export interface MapWindowHooks {
  /** The window changed size or role: full screen, collapsed. */
  changed(): void;
  /** One wheel step over the map while the page is at the top. */
  zoom(event: WheelEvent, direction: 1 | -1): void;
}

const has = (name: string) => document.body.classList.contains(name);
export const onLanding = () => has('is-landing-view');
export const isExploring = () => onLanding() && has('is-map-explore');
export const isCollapsed = () => onLanding() && has('is-map-collapsed') && !has('is-map-explore');

const focusQuietly = (el: HTMLElement | null | undefined): boolean => {
  if (!el || el.inert || el.hidden) return false;
  el.focus({ preventScroll: true });
  return document.activeElement === el;
};
const byId = (id: string) => document.getElementById(id);

/** Makes inert what is behind the map (full screen) or the map itself (folded away). */
function syncInert(): void {
  const explore = isExploring();
  const foreground = document.querySelectorAll<HTMLElement>('#view-landing .landing-hero-card, #landing-discovery-sheet, .app-footer');
  let trapped = false;
  for (const element of foreground) {
    if (explore && element.contains(document.activeElement)) trapped = true;
    element.inert = explore;
  }
  if (trapped) focusQuietly(byId('network-map-fullscreen'));
  const container = byId('network-map-container');
  if (!container) return;
  const collapsed = isCollapsed();
  if (collapsed && container.contains(document.activeElement)) {
    if (!focusQuietly(byId('btn-landing-expand-map'))) focusQuietly(byId('landing-hero-search-input'));
  }
  container.inert = collapsed;
  if (collapsed) container.setAttribute('aria-hidden', 'true');
  else container.removeAttribute('aria-hidden');
}

let guard = false;
let lastY = 0;
let apply: () => void = syncInert;

/** Back to the top with the map showing: the visitor went home, or asked for the map. */
export function scrollToLandingTop(): void {
  document.body.classList.remove('is-map-collapsed');
  apply();
  const y = window.scrollY;
  const smooth = !prefersReducedMotion();
  lastY = y;
  guard = smooth && y > 0;
  window.scrollTo({ top: 0, behavior: smooth ? 'smooth' : 'auto' });
  if (!smooth || window.scrollY <= 0) {
    guard = false;
    lastY = 0;
  }
}

export function toggleExplore(): void {
  if (!onLanding()) return;
  if (document.body.classList.toggle('is-map-explore')) document.body.classList.remove('is-map-collapsed');
  apply();
}

/** Returns the cleanup, which also gives back the page it found. */
export function watchMapWindow(container: HTMLElement, hooks: MapWindowHooks): () => void {
  // eslint-disable-next-line no-restricted-syntax -- not a request: it removes the listeners
  const controller = new AbortController();
  const { signal } = controller;
  const passive = { signal, passive: true } as const;
  apply = () => {
    syncInert();
    hooks.changed();
  };
  lastY = window.scrollY;
  guard = false;

  window.addEventListener('scroll', () => {
    const y = window.scrollY;
    const down = y > lastY;
    lastY = y;
    if (!onLanding()) {
      guard = false;
      return;
    }
    if (y <= 0) guard = false;
    if (guard) {
      if (!down) return;
      guard = false;
    }
    // Sideways the map stays beside the column: scrolling it does not cover the map.
    if (has('is-map-explore') || has('is-map-collapsed') || isSideways()) return;
    if (down && y > 40) {
      document.body.classList.add('is-map-collapsed');
      apply();
    }
  }, passive);
  window.addEventListener('scrollend', () => {
    guard = false;
    lastY = window.scrollY;
  }, passive);

  // ---- a pull or a wheel up at the top unfolds the map (no focus is moved)
  const canExpand = (target: EventTarget | null) =>
    isCollapsed() && !ModalFocusManager.isOpen() && !(target instanceof Element && target.closest(OVERSCROLL_BLOCK)) && window.scrollY <= 0;
  const expand = () => {
    document.body.classList.remove('is-map-collapsed');
    guard = false;
    lastY = 0;
    apply();
  };
  let touchStart: number | null = null;
  let pulled = 0;
  let pullTimer: ReturnType<typeof setTimeout> | undefined;
  const forgetTouch = () => { touchStart = null; };
  const forgetWheel = () => {
    pulled = 0;
    clearTimeout(pullTimer);
  };
  window.addEventListener('touchstart', (e) => {
    const touch = e.touches[0];
    touchStart = touch && canExpand(e.target) ? touch.clientY : null;
  }, passive);
  window.addEventListener('touchmove', (e) => {
    const touch = e.touches[0];
    if (!touch || !canExpand(e.target)) return forgetTouch();
    if (touchStart === null) touchStart = touch.clientY;
    else if (touch.clientY - touchStart >= 36) {
      forgetTouch();
      expand();
    }
  }, passive);
  window.addEventListener('touchend', forgetTouch, passive);
  window.addEventListener('touchcancel', forgetTouch, passive);
  window.addEventListener('wheel', (e) => {
    if (!(e.deltaY < 0) || !canExpand(e.target)) return forgetWheel();
    pulled -= e.deltaY;
    clearTimeout(pullTimer);
    pullTimer = setTimeout(forgetWheel, 300);
    if (pulled >= 40) {
      forgetWheel();
      expand();
    }
  }, passive);

  // ---- the wheel over the map zooms in (Shift and down: out) without taking over the page scroll
  let turned = 0;
  let turning = 0;
  let stepped = 0;
  let turnTimer: ReturnType<typeof setTimeout> | undefined;
  const forgetTurn = () => {
    turned = 0;
    turning = 0;
    clearTimeout(turnTimer);
  };
  container.addEventListener('wheel', (e) => {
    const dy = e.shiftKey && e.deltaY === 0 ? e.deltaX : e.deltaY;
    const direction = dy < 0 ? 1 : dy > 0 && e.shiftKey ? -1 : 0;
    const target = e.target as Element | null;
    if (!direction || e.ctrlKey || e.metaKey || !onLanding() || has('is-map-explore') || has('is-map-collapsed')
      || window.scrollY > 0 || ModalFocusManager.isOpen() || target?.closest?.('.leaflet-popup, .network-map-filter-menu')) {
      forgetTurn();
      return;
    }
    e.preventDefault();
    if (turning !== direction) {
      turned = 0;
      turning = direction;
    }
    turned += Math.abs(dy) * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1);
    clearTimeout(turnTimer);
    turnTimer = setTimeout(forgetTurn, 250);
    const now = Date.now();
    if (turned < 40 || now - stepped < 180) return;
    forgetTurn();
    stepped = now;
    hooks.zoom(e, direction);
  }, { signal, passive: false });

  // ---- full screen
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape' || e.defaultPrevented || ModalFocusManager.isOpen() || OverlayCoordinator.hasOpen() || !has('is-map-explore')) return;
    document.body.classList.remove('is-map-explore');
    apply();
    focusQuietly(byId('network-map-fullscreen'));
  }, { signal });
  window.matchMedia?.('(min-width: 960px)').addEventListener('change', () => apply(), { signal });

  // The button lives in the sheet over the map.
  document.addEventListener('click', (e) => {
    const button = e.target instanceof Element ? e.target.closest<HTMLElement>('#btn-landing-expand-map') : null;
    if (!button) return;
    const hadFocus = button.contains(document.activeElement);
    scrollToLandingTop();
    if (hadFocus && !focusQuietly(byId('network-map-fullscreen'))) focusQuietly(byId('landing-hero-search-input'));
  }, { signal });

  apply();
  return () => {
    controller.abort();
    clearTimeout(pullTimer);
    clearTimeout(turnTimer);
    document.body.classList.remove('is-map-explore', 'is-map-collapsed');
    syncInert();
    apply = syncInert;
  };
}

/** The line view took over: nothing of the map window stays. */
export function leaveMapWindow(): void {
  document.body.classList.remove('is-map-explore', 'is-map-collapsed');
  guard = false;
  apply();
}
