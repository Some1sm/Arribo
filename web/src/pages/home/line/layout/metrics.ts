/**
 * What the stylesheets cannot know by themselves: how far down the floating panels start on a
 * desktop, and on a phone the header height and where the map's controls sit.
 */
const DESKTOP = '(min-width: 1081px)';
const PHONE = '(max-width: 1080px)';
const BANNERS = ['upstream-outage-banner', 'route-disruption-banner', 'reorder-mode-banner'];
const DIRECTION_BAR = '#view-active-line .direction-bar';
export const MAP_WINDOW = '--mobile-map-window';

const body = () => document.body.classList;
export const isLineView = () => body().contains('is-active-line-view');
export const isDesktopLine = () => Boolean(window.matchMedia?.(DESKTOP).matches) && isLineView();
export const isPhoneLine = () => Boolean(window.matchMedia?.(PHONE).matches) && isLineView();

/** Writes only changes: a custom property restyles everything below it. */
function setVar(style: CSSStyleDeclaration | undefined, name: string, value: string): void {
  if (style && style.getPropertyValue(name) !== value) style.setProperty(name, value);
}

export function syncBannerOffset(): void {
  const style = document.body.style;
  if (!isDesktopLine() || body().contains('is-line-map-explore')) {
    style.removeProperty('--line-banner-offset');
    return;
  }
  const header = document.querySelector('.app-header')?.getBoundingClientRect().bottom || 56;
  let bottom = header;
  for (const id of BANNERS) {
    const el = document.getElementById(id);
    if (!el || el.hidden || el.classList.contains('u-hidden') || el.style.display === 'none') continue;
    const rect = el.getBoundingClientRect();
    if (rect.height > 0 && rect.bottom > bottom) bottom = rect.bottom;
  }
  setVar(style, '--line-banner-offset', `${Math.max(0, Math.round(bottom - header))}px`);
}

/** The class of a phone's line view, without measuring anything. */
export function markPhone(): boolean {
  const phone = isPhoneLine();
  body().toggle('is-mobile-line-view', phone);
  return phone;
}

export function syncPhoneMetrics(): void {
  const style = document.body.style;
  const phone = markPhone();
  // Only the map's controls read their offset, so it lives on the map and not on <body>.
  const map = document.getElementById('map-container')?.style;
  if (!phone) {
    // Back on the landing page both stay: only the line view reads them, and writing them again
    // when the next line opens would restyle the whole page.
    if (!isLineView() && window.matchMedia?.(PHONE).matches) {
      style.removeProperty(MAP_WINDOW);
      return;
    }
    style.removeProperty('--mobile-header-h');
    style.removeProperty(MAP_WINDOW);
    map?.removeProperty('--mobile-map-ctrl-top');
    return;
  }
  const header = Math.max(0, Math.round(document.querySelector('.app-header')?.getBoundingClientRect().bottom || 56));
  const bar = body().contains('is-line-map-explore') ? null : document.querySelector(DIRECTION_BAR)?.getBoundingClientRect();
  setVar(style, '--mobile-header-h', `${header}px`);
  setVar(map, '--mobile-map-ctrl-top', `${bar && bar.height > 0 ? Math.round(bar.bottom - header + 12) : 12}px`);
}

/**
 * Follows the window, the banners and the header. Returns the cleanup. The first measure is taken
 * by the observer, once the browser has laid the page out and before it paints.
 */
export function watchMetrics(onColumnsChange: () => void): () => void {
  const sync = () => {
    syncBannerOffset();
    syncPhoneMetrics();
  };
  let frame = 0;
  const onScroll = () => {
    frame ||= requestAnimationFrame(() => {
      frame = 0;
      if (isPhoneLine()) syncPhoneMetrics();
      // A banner scrolls away: the room kept for it goes with it, or the timetable floats that high.
      else syncBannerOffset();
    });
  };
  const desktop = window.matchMedia?.(DESKTOP);
  const onColumns = () => {
    // A height dragged on one layout does not fit the other.
    if (isDesktopLine()) {
      const map = document.getElementById('map-container')?.style;
      for (const name of ['position', 'height', 'min-height', 'max-height']) map?.removeProperty(name);
    }
    sync();
    onColumnsChange();
  };
  desktop?.addEventListener?.('change', onColumns);
  window.addEventListener('resize', sync);
  window.addEventListener('scroll', onScroll, { passive: true });
  const observer = typeof ResizeObserver === 'function' ? new ResizeObserver(sync) : null;
  for (const el of [document.querySelector('.app-header'), document.querySelector(DIRECTION_BAR), ...BANNERS.map((id) => document.getElementById(id))]) {
    if (el) observer?.observe(el);
  }
  if (!observer) sync();
  return () => {
    cancelAnimationFrame(frame);
    desktop?.removeEventListener?.('change', onColumns);
    window.removeEventListener('resize', sync);
    window.removeEventListener('scroll', onScroll);
    observer?.disconnect();
  };
}
