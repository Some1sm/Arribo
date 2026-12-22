/** Keeps --header-height and --sticky-offset-top equal to the sticky header and toolbar. */
import { LANG_EVENT } from '../i18n/runtime';

const BUFFER_PX = 16;

const height = (el: Element | null) => (el ? Math.max(0, Math.ceil(el.getBoundingClientRect().height)) : 0);

export interface StickyOffset {
  headerHeight: number;
  toolbarHeight: number;
  stickyOffsetTop: number;
}

export function syncStickyHeaderOffset(opts: { buffer?: number } = {}): { update: () => StickyOffset | null; disconnect: () => void } {
  const root = document.documentElement;
  const buffer = opts.buffer ?? BUFFER_PX;
  let observer: ResizeObserver | null = null;
  let disconnected = false;
  const observed = new Set<Element>();

  const update = (): StickyOffset | null => {
    if (disconnected) return null;
    const header = document.querySelector('.app-header');
    const toolbar = document.querySelector('.observatori-toolbar');
    for (const el of [header, toolbar]) {
      if (el && observer && !observed.has(el)) {
        observer.observe(el);
        observed.add(el);
      }
    }
    const headerHeight = height(header);
    if (headerHeight <= 0) return null;
    let toolbarHeight = 0;
    if (toolbar) {
      const style = getComputedStyle(toolbar);
      const stuck = style.position === 'sticky' || style.position === 'fixed';
      if (stuck && style.display !== 'none' && style.visibility !== 'hidden') toolbarHeight = height(toolbar);
    }
    const stickyOffsetTop = headerHeight + toolbarHeight + buffer;
    root.style.setProperty('--header-height', `${headerHeight}px`);
    root.style.setProperty('--sticky-offset-top', `${stickyOffsetTop}px`);
    return { headerHeight, toolbarHeight, stickyOffsetTop };
  };

  if (typeof ResizeObserver === 'function') observer = new ResizeObserver(() => update());
  else window.addEventListener('resize', update, { passive: true });
  const media = window.matchMedia?.('(max-width: 768px)');
  media?.addEventListener('change', update);
  document.addEventListener(LANG_EVENT, update);
  document.fonts?.ready?.then(update).catch(() => {});
  update();

  return {
    update,
    disconnect() {
      disconnected = true;
      observer?.disconnect();
      observed.clear();
      window.removeEventListener('resize', update);
      media?.removeEventListener('change', update);
      document.removeEventListener(LANG_EVENT, update);
    },
  };
}
