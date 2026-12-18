/**
 * Leaflet marker popup accessibility helpers for Arribo!:
 * preserves ghost-notice disclosure state and focus across live popup refreshes.
 * Attaches helpers to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});
  const markerPopupDisclosureState = new WeakMap();
  const markerPopupCleanupBound = new WeakSet();

  function getPopupRootElement(marker) {
    const popup = typeof marker?.getPopup === 'function' ? marker.getPopup() : null;
    if (!popup) return null;
    if (typeof popup.getElement === 'function') {
      const el = popup.getElement();
      if (el) return el;
    }
    return popup._contentNode || popup._container || null;
  }

  function clearMarkerPopupState(marker) {
    if (marker && typeof marker === 'object') {
      markerPopupDisclosureState.delete(marker);
    }
  }

  function ensureMarkerPopupCleanup(marker) {
    if (!marker || typeof marker !== 'object' || markerPopupCleanupBound.has(marker)) return;
    if (typeof marker.on !== 'function') return;
    markerPopupCleanupBound.add(marker);
    const cleanup = () => clearMarkerPopupState(marker);
    try {
      marker.on('popupclose', cleanup);
      marker.on('remove', cleanup);
    } catch {}
  }

  function refreshMarkerPopup(marker, buildHtml, options = {}) {
    if (!marker || typeof buildHtml !== 'function' || typeof marker.setPopupContent !== 'function') {
      return false;
    }
    const onlyIfOpen = options.onlyIfOpen !== false;
    const isOpen = typeof marker.isPopupOpen === 'function' ? Boolean(marker.isPopupOpen()) : false;
    if (onlyIfOpen && !isOpen) return false;

    const toggleSelector = options.toggleSelector || '[data-toggle-ghost-notice]';
    const noticeSelector = options.noticeSelector || '.map-popup-ghost-notice';
    const doc = options.document || global.document || null;

    let ghostNoticeOpen = false;
    let toggleHadFocus = false;

    if (isOpen) {
      ensureMarkerPopupCleanup(marker);
      const prevPopupEl = getPopupRootElement(marker);
      const prevToggle = prevPopupEl?.querySelector?.(toggleSelector) || null;
      const prevNotice = prevPopupEl?.querySelector?.(noticeSelector) || null;

      if (prevNotice || prevToggle) {
        ghostNoticeOpen = Boolean(
          prevNotice?.classList?.contains('is-open') ||
          prevToggle?.getAttribute?.('aria-expanded') === 'true'
        );
        if (ghostNoticeOpen) markerPopupDisclosureState.set(marker, true);
        else markerPopupDisclosureState.delete(marker);
      } else {
        ghostNoticeOpen = Boolean(markerPopupDisclosureState.get(marker));
      }

      const activeEl = doc?.activeElement || null;
      toggleHadFocus = Boolean(
        prevToggle && activeEl && (activeEl === prevToggle || (typeof prevToggle.contains === 'function' && prevToggle.contains(activeEl)))
      );
    }

    const nextHtml = buildHtml({ ghostNoticeOpen });
    marker.setPopupContent(nextHtml);

    if (isOpen && toggleHadFocus) {
      const nextPopupEl = getPopupRootElement(marker);
      const nextToggle = nextPopupEl?.querySelector?.(toggleSelector) || null;
      if (nextToggle && typeof nextToggle.focus === 'function') {
        try { nextToggle.focus({ preventScroll: true }); }
        catch { try { nextToggle.focus(); } catch {} }
      }
    }

    return true;
  }

  Object.assign(shared, {
    refreshMarkerPopup,
    clearMarkerPopupState
  });
})(typeof window !== 'undefined' ? window : globalThis);
