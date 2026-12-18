/**
 * Shared accessibility utilities for Arribo!: live regions (announceStatus),
 * sticky header offset tracking, OverlayCoordinator, and disclosure helpers.
 * Attaches helpers to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});

  function createOverlayCoordinator() {
    const overlays = new Map();
    return Object.freeze({
      register(id, controller) {
        if (!id || !controller || typeof controller.isOpen !== 'function' || typeof controller.close !== 'function') {
          return () => {};
        }
        overlays.set(id, controller);
        return () => { if (overlays.get(id) === controller) overlays.delete(id); };
      },
      unregister(id) { if (id) overlays.delete(id); },
      dismissAll(exceptId = null) {
        for (const [id, ctrl] of overlays.entries()) {
          if (exceptId && id === exceptId) continue;
          try { if (ctrl.isOpen()) ctrl.close(); } catch {}
        }
      },
      hasOpen(exceptId = null) {
        for (const [id, ctrl] of overlays.entries()) {
          if (exceptId && id === exceptId) continue;
          try { if (ctrl.isOpen()) return true; } catch {}
        }
        return false;
      }
    });
  }

  const OverlayCoordinator = createOverlayCoordinator();

  const LIVE_REGION_IDS = { polite: 'arribo-live-polite', assertive: 'arribo-live-assertive' };
  const MODAL_INERT_EXEMPT_ATTR = 'data-modal-inert-exempt';
  const liveRegionTimers = { polite: null, assertive: null };

  function ensureLiveRegion(priority) {
    const doc = global.document;
    if (!doc || !doc.body || typeof doc.createElement !== 'function') return null;
    const mode = priority === 'assertive' ? 'assertive' : 'polite';
    const id = LIVE_REGION_IDS[mode];
    let el = typeof doc.getElementById === 'function' ? doc.getElementById(id) : null;
    if (!el) {
      el = doc.createElement('div');
      el.id = id;
      el.className = 'sr-only';
      el.setAttribute('role', mode === 'assertive' ? 'alert' : 'status');
      el.setAttribute('aria-live', mode);
      el.setAttribute('aria-atomic', 'true');
      el.setAttribute(MODAL_INERT_EXEMPT_ATTR, 'true');
      doc.body.appendChild(el);
    }
    return el;
  }

  function mountLiveRegions() { ensureLiveRegion('polite'); ensureLiveRegion('assertive'); }

  function announceStatus(message, priority = 'polite') {
    const text = String(message ?? '').trim();
    if (!text) return;
    const mode = priority === 'assertive' ? 'assertive' : 'polite';
    const region = ensureLiveRegion(mode);
    if (!region) return;

    const pending = liveRegionTimers[mode];
    if (pending) {
      if (pending.type === 'raf' && typeof global.cancelAnimationFrame === 'function') {
        global.cancelAnimationFrame(pending.id);
      } else if (pending.type === 'timeout') {
        clearTimeout(pending.id);
      }
      liveRegionTimers[mode] = null;
    }

    // Clear and re-insert on the next animation frame so identical messages re-announce.
    region.textContent = '';
    const commit = () => { liveRegionTimers[mode] = null; region.textContent = text; };
    if (typeof global.requestAnimationFrame === 'function') {
      liveRegionTimers[mode] = { type: 'raf', id: global.requestAnimationFrame(commit) };
    } else {
      liveRegionTimers[mode] = { type: 'timeout', id: setTimeout(commit, 0) };
    }
  }

  const STICKY_OFFSET_BUFFER_PX = 16;

  function measureElementHeight(el) {
    if (!el) return 0;
    let h = 0;
    if (typeof el.getBoundingClientRect === 'function') {
      try {
        const rect = el.getBoundingClientRect();
        if (rect && Number.isFinite(rect.height)) h = rect.height;
      } catch {}
    }
    if ((!h || h <= 0) && Number.isFinite(el.offsetHeight)) h = el.offsetHeight;
    return h > 0 ? Math.ceil(h) : 0;
  }

  function isStickyOrFixed(el) {
    if (!el) return false;
    if (typeof global.getComputedStyle !== 'function') return true;
    try {
      const cs = global.getComputedStyle(el);
      if (!cs) return true;
      if (cs.display === 'none' || cs.visibility === 'hidden') return false;
      return cs.position === 'sticky' || cs.position === 'fixed';
    } catch { return true; }
  }

  let defaultStickyOffsetHandle = null;

  function syncStickyHeaderOffset(options = {}) {
    const doc = options.document || global.document;
    const root = doc?.documentElement;
    if (!doc || !root || !root.style || typeof root.style.setProperty !== 'function' || typeof doc.querySelector !== 'function') {
      return { update() { return null; }, disconnect() {} };
    }

    const extraSelectors = Array.isArray(options.selectors)
      ? options.selectors.filter(s => typeof s === 'string' && s && s !== '.app-header')
      : [];
    const buffer = Number.isFinite(options.buffer) ? options.buffer : STICKY_OFFSET_BUFFER_PX;
    let observer = null;
    const observed = new Set();
    let disconnected = false;

    const observeTargets = () => {
      if (!observer || disconnected) return;
      const targets = [doc.querySelector('.app-header'), ...extraSelectors.map(sel => doc.querySelector(sel))];
      for (const el of targets) {
        if (el && !observed.has(el)) {
          try { observer.observe(el); observed.add(el); } catch {}
        }
      }
    };

    const update = () => {
      if (disconnected) return null;
      observeTargets();
      const headerHeight = measureElementHeight(doc.querySelector('.app-header'));
      if (headerHeight <= 0) return null;
      let toolbarHeight = 0;
      for (const sel of extraSelectors) {
        const el = doc.querySelector(sel);
        if (el && isStickyOrFixed(el)) toolbarHeight += measureElementHeight(el);
      }
      const stickyOffsetTop = headerHeight + toolbarHeight + buffer;
      root.style.setProperty('--header-height', `${headerHeight}px`);
      root.style.setProperty('--sticky-offset-top', `${stickyOffsetTop}px`);
      return { headerHeight, toolbarHeight, stickyOffsetTop };
    };

    if (typeof global.ResizeObserver === 'function') {
      try { observer = new global.ResizeObserver(() => { update(); }); } catch { observer = null; }
    }
    const useResizeFallback = !observer && typeof global.addEventListener === 'function';
    if (useResizeFallback) global.addEventListener('resize', update, { passive: true });
    const onLangChange = () => { update(); };
    if (typeof doc.addEventListener === 'function') doc.addEventListener('arribo:lang', onLangChange);
    if (doc.fonts?.ready && typeof doc.fonts.ready.then === 'function') {
      doc.fonts.ready.then(() => { update(); }).catch(() => {});
    }
    update();

    const handle = {
      update,
      disconnect() {
        disconnected = true;
        if (observer) { try { observer.disconnect(); } catch {} observer = null; }
        observed.clear();
        if (useResizeFallback) global.removeEventListener?.('resize', update);
        doc.removeEventListener?.('arribo:lang', onLangChange);
      }
    };

    if (extraSelectors.length > 0 && (!options.document || options.document === global.document)) {
      if (defaultStickyOffsetHandle && defaultStickyOffsetHandle !== handle) {
        defaultStickyOffsetHandle.disconnect();
      }
      defaultStickyOffsetHandle = handle;
    }

    return handle;
  }

  function initStickyHeaderOffset() {
    if (defaultStickyOffsetHandle) {
      defaultStickyOffsetHandle.update();
      return defaultStickyOffsetHandle;
    }
    defaultStickyOffsetHandle = syncStickyHeaderOffset();
    return defaultStickyOffsetHandle;
  }

  if (global.document && typeof global.document.addEventListener === 'function') {
    const onReady = () => { mountLiveRegions(); initStickyHeaderOffset(); };
    if (global.document.readyState === 'loading') {
      global.document.addEventListener('DOMContentLoaded', onReady, { once: true });
    } else {
      onReady();
    }
  }

  function escapeDisclosureAttr(value) {
    if (typeof shared.esc === 'function') return shared.esc(value);
    return String(value ?? '')
      .replace(/&/g, '&amp;')
      .replace(/"/g, '&quot;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;');
  }

  function resolveDisclosureLabels(options, callerName) {
    const expandLabel = String(options?.expandLabel ?? '').trim();
    const collapseLabel = String(options?.collapseLabel ?? '').trim();
    if (!expandLabel || !collapseLabel) {
      throw new Error(`${callerName} requires non-empty expandLabel and collapseLabel`);
    }
    return { expandLabel, collapseLabel };
  }

  function syncDisclosureButton(button, options = {}) {
    if (!button || typeof button.setAttribute !== 'function') return false;
    const expanded = Boolean(options.expanded);
    const { expandLabel, collapseLabel } = resolveDisclosureLabels(options, 'syncDisclosureButton');
    const label = expanded ? collapseLabel : expandLabel;
    button.setAttribute('aria-expanded', String(expanded));
    button.setAttribute('aria-label', label);
    if (options.setTitle !== false) {
      button.setAttribute('title', label);
    }
    const controlsId = String(options.controlsId ?? '').trim();
    if (controlsId) {
      button.setAttribute('aria-controls', controlsId);
    }
    return expanded;
  }

  function disclosureAttrs(options = {}) {
    const expanded = Boolean(options.expanded);
    const { expandLabel, collapseLabel } = resolveDisclosureLabels(options, 'disclosureAttrs');
    const label = expanded ? collapseLabel : expandLabel;
    const parts = [
      `aria-expanded="${expanded ? 'true' : 'false'}"`,
      `aria-label="${escapeDisclosureAttr(label)}"`
    ];
    if (options.setTitle !== false) {
      parts.push(`title="${escapeDisclosureAttr(label)}"`);
    }
    const controlsId = String(options.controlsId ?? '').trim();
    if (controlsId) {
      parts.push(`aria-controls="${escapeDisclosureAttr(controlsId)}"`);
    }
    return parts.join(' ');
  }

  Object.assign(shared, {
    announceStatus,
    syncStickyHeaderOffset,
    OverlayCoordinator,
    syncDisclosureButton,
    disclosureAttrs
  });
})(typeof window !== 'undefined' ? window : globalThis);
