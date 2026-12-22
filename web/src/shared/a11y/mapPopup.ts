/**
 * Redraws a map popup that is open without losing its opened notice or the focus, and wires
 * the share button once. Knows nothing of Leaflet: src/map passes its markers in.
 */

export interface PopupMarker {
  getPopup?: () => unknown;
  isPopupOpen?: () => boolean;
  setPopupContent?: (html: string) => unknown;
  on?: (event: string, handler: () => void) => unknown;
}

const noticeOpen = new WeakMap<object, boolean>();
const cleanupBound = new WeakSet<object>();

function popupRoot(marker: PopupMarker): HTMLElement | null {
  const popup = marker.getPopup?.() as
    | { getElement?: () => HTMLElement | undefined; _contentNode?: HTMLElement; _container?: HTMLElement }
    | null
    | undefined;
  return popup?.getElement?.() || popup?._contentNode || popup?._container || null;
}

export function clearMarkerPopupState(marker: PopupMarker): void {
  noticeOpen.delete(marker);
}

export function refreshMarkerPopup(
  marker: PopupMarker | null | undefined,
  buildHtml: (state: { ghostNoticeOpen: boolean }) => string,
  options: { onlyIfOpen?: boolean; toggleSelector?: string; noticeSelector?: string } = {},
): boolean {
  if (!marker?.setPopupContent) return false;
  const isOpen = Boolean(marker.isPopupOpen?.());
  if (options.onlyIfOpen !== false && !isOpen) return false;
  const toggleSelector = options.toggleSelector || '[data-toggle-ghost-notice]';
  const noticeSelector = options.noticeSelector || '.map-popup-ghost-notice';
  let ghostNoticeOpen = false;
  let toggleHadFocus = false;

  if (isOpen) {
    if (marker.on && !cleanupBound.has(marker)) {
      cleanupBound.add(marker);
      marker.on('popupclose', () => noticeOpen.delete(marker));
      marker.on('remove', () => noticeOpen.delete(marker));
    }
    const root = popupRoot(marker);
    const toggle = root?.querySelector(toggleSelector) ?? null;
    const notice = root?.querySelector(noticeSelector) ?? null;
    if (notice || toggle) {
      ghostNoticeOpen = Boolean(notice?.classList.contains('is-open') || toggle?.getAttribute('aria-expanded') === 'true');
      if (ghostNoticeOpen) noticeOpen.set(marker, true);
      else noticeOpen.delete(marker);
    } else {
      ghostNoticeOpen = Boolean(noticeOpen.get(marker));
    }
    toggleHadFocus = Boolean(toggle && toggle.contains(document.activeElement));
  }

  marker.setPopupContent(buildHtml({ ghostNoticeOpen }));
  if (isOpen && toggleHadFocus) popupRoot(marker)?.querySelector<HTMLElement>(toggleSelector)?.focus({ preventScroll: true });
  return true;
}

const popupsBound = new WeakSet<HTMLElement>();

export function bindMapPopupHandlers(
  popupOrRoot: HTMLElement | { getElement: () => HTMLElement | undefined } | null | undefined,
  handlers: { share?: (vehicle: string, line: string) => void; click?: (event: MouseEvent) => void },
): boolean {
  const root = popupOrRoot && 'getElement' in popupOrRoot ? popupOrRoot.getElement() : popupOrRoot;
  if (!root || popupsBound.has(root)) return false;
  popupsBound.add(root);
  root.addEventListener('click', (event) => {
    const share = (event.target as Element | null)?.closest<HTMLElement>('[data-share-vehicle]');
    if (share && handlers.share) {
      handlers.share(share.dataset.shareVehicle ?? '', share.dataset.shareLine ?? '');
      return;
    }
    handlers.click?.(event);
  });
  return true;
}
