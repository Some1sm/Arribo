/**
 * Shared accessibility utilities for Arribo!: live regions (announceStatus),
 * sticky header offset tracking, OverlayCoordinator, and ModalFocusManager.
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

  function syncStickyHeaderOffset(options = {}) {
    const doc = options.document || global.document;
    const root = doc?.documentElement;
    if (!doc || !root || !root.style || typeof root.style.setProperty !== 'function' || typeof doc.querySelector !== 'function') {
      return { update() { return null; }, disconnect() {} };
    }

    const buffer = Number.isFinite(options.buffer) ? options.buffer : STICKY_OFFSET_BUFFER_PX;
    let observer = null, disconnected = false, mql = null;
    const observed = new Set();

    const observeTargets = () => {
      if (!observer || disconnected) return;
      for (const el of [doc.querySelector('.app-header'), doc.querySelector('.observatori-toolbar')]) {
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
      const toolbar = doc.querySelector('.observatori-toolbar');
      const toolbarHeight = (toolbar && isStickyOrFixed(toolbar)) ? measureElementHeight(toolbar) : 0;
      const stickyOffsetTop = headerHeight + toolbarHeight + buffer;
      root.style.setProperty('--header-height', `${headerHeight}px`);
      root.style.setProperty('--sticky-offset-top', `${stickyOffsetTop}px`);
      return { headerHeight, toolbarHeight, stickyOffsetTop };
    };

    if (typeof global.ResizeObserver === 'function') try { observer = new global.ResizeObserver(update); } catch { observer = null; }
    const useResizeFallback = !observer && typeof global.addEventListener === 'function';
    if (useResizeFallback) global.addEventListener('resize', update, { passive: true });
    try { mql = typeof global.matchMedia === 'function' ? global.matchMedia('(max-width: 768px)') : null; } catch {}
    if (mql) (mql.addEventListener ? mql.addEventListener('change', update) : mql.addListener?.(update));
    doc.addEventListener?.('arribo:lang', update);
    doc.fonts?.ready?.then?.(update)?.catch?.(() => {});
    update();

    return {
      update,
      disconnect() {
        disconnected = true;
        if (observer) { try { observer.disconnect(); } catch {} observer = null; }
        observed.clear();
        if (useResizeFallback) global.removeEventListener?.('resize', update);
        if (mql) { try { mql.removeEventListener ? mql.removeEventListener('change', update) : mql.removeListener?.(update); } catch {} mql = null; }
        doc.removeEventListener?.('arribo:lang', update);
      }
    };
  }

  let defaultStickyOffsetHandle = null;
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

  const MODAL_FOCUSABLE_SELECTOR = [
    'a[href]', 'area[href]', 'button:not([disabled])',
    'input:not([disabled]):not([type="hidden"])', 'select:not([disabled])',
    'textarea:not([disabled])', 'iframe', 'object', 'embed',
    '[contenteditable]:not([contenteditable="false"])', '[tabindex]:not([tabindex="-1"])'
  ].join(',');
  const NON_LANDMARK_TAGS = new Set(['SCRIPT', 'STYLE', 'LINK', 'NOSCRIPT', 'TEMPLATE']);

  function createModalFocusManager() {
    const stack = [];
    const savedInert = new Map();
    let keydownAttached = false;
    let openSeq = 0;

    const getDoc = () => global.document || null;

    const isVisibleFocusable = (el, root) => {
      if (!el || el.disabled || el.hidden) return false;
      if (typeof el.getAttribute === 'function') {
        if (el.getAttribute('aria-hidden') === 'true' || el.getAttribute('tabindex') === '-1') return false;
      }
      if (typeof el.closest === 'function') {
        const hiddenAncestor = el.closest('[hidden], [inert]');
        if (hiddenAncestor && (!root || root.contains(hiddenAncestor))) return false;
      }
      if (typeof global.getComputedStyle === 'function') {
        try {
          const cs = global.getComputedStyle(el);
          if (cs && (cs.display === 'none' || cs.visibility === 'hidden')) return false;
        } catch {}
      }
      if (typeof el.getClientRects === 'function') {
        try { if (el.getClientRects().length === 0) return false; } catch {}
      }
      return true;
    };

    const getFocusable = (container) => {
      if (!container || typeof container.querySelectorAll !== 'function') return [];
      return Array.from(container.querySelectorAll(MODAL_FOCUSABLE_SELECTOR))
        .filter(el => isVisibleFocusable(el, container));
    };

    const resolveTarget = (target, container) => {
      if (!target) return null;
      if (typeof target === 'function') { try { return target() || null; } catch { return null; } }
      if (typeof target === 'string') {
        const doc = getDoc();
        return container?.querySelector?.(target) || doc?.querySelector?.(target) || null;
      }
      return target;
    };

    const topLevelAncestor = (el, body) => {
      let cur = el;
      while (cur && cur.parentElement && cur.parentElement !== body) cur = cur.parentElement;
      return cur && cur.parentElement === body ? cur : el;
    };

    const syncInert = () => {
      const body = getDoc()?.body;
      if (!body || !body.children) return;
      if (stack.length === 0) {
        for (const [el, prev] of savedInert.entries()) {
          try { el.inert = prev; } catch {}
        }
        savedInert.clear();
        return;
      }
      const activeTop = topLevelAncestor(stack[stack.length - 1].backdrop, body);
      for (const child of Array.from(body.children)) {
        const tag = String(child.tagName || '').toUpperCase();
        if (NON_LANDMARK_TAGS.has(tag)) continue;
        if (child.getAttribute?.(MODAL_INERT_EXEMPT_ATTR) === 'true') continue;
        if (!savedInert.has(child)) savedInert.set(child, Boolean(child.inert));
        try { child.inert = (child !== activeTop); } catch {}
      }
    };

    const focusBackdropFallback = (backdrop) => {
      if (!backdrop || typeof backdrop.focus !== 'function') return;
      if (typeof backdrop.hasAttribute === 'function' && !backdrop.hasAttribute('tabindex')) {
        backdrop.setAttribute('tabindex', '-1');
      }
      try { backdrop.focus(); } catch {}
    };

    const focusInside = (entry) => {
      const { backdrop, initialFocus } = entry;
      const explicit = resolveTarget(initialFocus, backdrop);
      if (explicit && typeof explicit.focus === 'function' && (!backdrop.contains || backdrop.contains(explicit))) {
        if (isVisibleFocusable(explicit, backdrop)) {
          try { explicit.focus(); } catch {}
          return { target: explicit, settled: true };
        }
        if (!explicit.disabled && !explicit.hidden && typeof global.getComputedStyle === 'function') {
          try {
            const cs = global.getComputedStyle(explicit);
            if (cs && cs.display !== 'none' && cs.visibility === 'hidden') return { target: explicit, settled: false };
          } catch {}
        }
      }
      const focusables = getFocusable(backdrop);
      if (focusables.length > 0 && typeof focusables[0].focus === 'function') {
        try { focusables[0].focus(); } catch {}
        return { target: focusables[0], settled: true };
      }
      focusBackdropFallback(backdrop);
      return { target: backdrop, settled: true };
    };

    const onKeyDown = (e) => {
      if (stack.length === 0) return;
      const top = stack[stack.length - 1];
      if (!top || !top.backdrop) return;
      if (e.key === 'Escape') {
        if (e.defaultPrevented) return;
        const target = e.target;
        if (target?.getAttribute?.('role') === 'combobox' && target.getAttribute('aria-expanded') === 'true') return;
        e.preventDefault();
        if (typeof e.stopPropagation === 'function') e.stopPropagation();
        if (typeof top.onClose === 'function') top.onClose();
        else api.close(top.backdrop);
        return;
      }
      if (e.key === 'Tab') {
        const focusables = getFocusable(top.backdrop);
        if (focusables.length === 0) { e.preventDefault(); focusBackdropFallback(top.backdrop); return; }
        const first = focusables[0];
        const last = focusables[focusables.length - 1];
        const active = getDoc()?.activeElement;
        const inside = top.backdrop.contains ? top.backdrop.contains(active) : focusables.includes(active);
        if (!inside) { e.preventDefault(); (e.shiftKey ? last : first).focus(); }
        else if (e.shiftKey && active === first) { e.preventDefault(); last.focus(); }
        else if (!e.shiftKey && active === last) { e.preventDefault(); first.focus(); }
      }
    };

    const ensureKeydown = () => {
      const doc = getDoc();
      if (!doc || typeof doc.addEventListener !== 'function') return;
      if (stack.length > 0 && !keydownAttached) {
        doc.addEventListener('keydown', onKeyDown, true);
        keydownAttached = true;
      } else if (stack.length === 0 && keydownAttached) {
        doc.removeEventListener?.('keydown', onKeyDown, true);
        keydownAttached = false;
      }
    };

    const scheduleFrame = (fn) => {
      if (typeof global.requestAnimationFrame === 'function') global.requestAnimationFrame(fn);
      else setTimeout(fn, 0);
    };

    const containsElement = (root, target) => {
      if (!root || !target) return false;
      if (target === root) return true;
      if (typeof root.contains === 'function') {
        try { return Boolean(root.contains(target)); } catch {}
      }
      let cur = target.parentElement || target.parentNode || null;
      while (cur) {
        if (cur === root) return true;
        cur = cur.parentElement || cur.parentNode || null;
      }
      return false;
    };

    const hasHiddenOrInertAncestor = (el) => {
      let cur = el;
      while (cur) {
        if (cur.hidden || cur.inert) return true;
        if (typeof cur.getAttribute === 'function' && cur.getAttribute('aria-hidden') === 'true') return true;
        if (typeof global.getComputedStyle === 'function') {
          try {
            const cs = global.getComputedStyle(cur);
            if (cs && (cs.display === 'none' || cs.visibility === 'hidden')) return true;
          } catch {}
        }
        cur = cur.parentElement || cur.parentNode || null;
      }
      return false;
    };

    const isUsableFocusTarget = (el, root) => (
      Boolean(el)
      && el.isConnected !== false
      && typeof el.focus === 'function'
      && isVisibleFocusable(el, root)
      && !hasHiddenOrInertAncestor(el)
    );

    const api = {
      open(backdrop, options = {}) {
        if (!backdrop) return;
        OverlayCoordinator.dismissAll();
        const doc = getDoc();
        const activeClass = options.activeClass || 'active';
        const existingIdx = stack.findIndex(item => item.backdrop === backdrop);
        const seq = ++openSeq;
        let entry;
        if (existingIdx !== -1) {
          entry = stack.splice(existingIdx, 1)[0];
          if (options.initialFocus !== undefined) entry.initialFocus = options.initialFocus;
          if (options.onClose !== undefined) entry.onClose = options.onClose;
          if (options.fallbackFocus !== undefined) entry.fallbackFocus = options.fallbackFocus;
          entry.activeClass = activeClass;
          entry.seq = seq;
        } else {
          const activeEl = doc?.activeElement || null;
          const triggerEl = options.trigger || ((activeEl && activeEl !== doc?.body && activeEl !== doc?.documentElement) ? activeEl : null);
          entry = {
            backdrop, trigger: triggerEl, initialFocus: options.initialFocus || null,
            onClose: typeof options.onClose === 'function' ? options.onClose : null,
            fallbackFocus: options.fallbackFocus || null, activeClass, seq
          };
        }
        stack.push(entry);
        backdrop.classList?.add(activeClass);
        syncInert();
        ensureKeydown();
        const alreadyInside = existingIdx !== -1 && backdrop.contains && backdrop.contains(doc?.activeElement);
        if (!alreadyInside || options.initialFocus) {
          let attempts = 0;
          const tryFocus = () => {
            const top = stack[stack.length - 1];
            if (!top || top.backdrop !== backdrop || top.seq !== seq) return;
            const res = focusInside(top);
            const landed = res.settled && (!backdrop.contains || backdrop.contains(doc?.activeElement));
            if (!landed && attempts < 6) { attempts++; scheduleFrame(tryFocus); }
            else if (!landed) {
              const focusables = getFocusable(backdrop);
              if (focusables.length > 0 && typeof focusables[0].focus === 'function') {
                try { focusables[0].focus(); } catch {}
              } else focusBackdropFallback(backdrop);
            }
          };
          scheduleFrame(tryFocus);
        }
      },
      close(backdrop, options = {}) {
        if (!backdrop) return;
        const idx = stack.findIndex(item => item.backdrop === backdrop);
        if (idx === -1) { backdrop.classList?.remove(options.activeClass || 'active'); return; }
        const wasTop = idx === stack.length - 1;
        const [entry] = stack.splice(idx, 1);
        backdrop.classList?.remove(entry.activeClass || 'active');
        syncInert();
        ensureKeydown();
        if (!wasTop || options.restoreFocus === false) return;
        const nextTop = stack[stack.length - 1] || null;
        if (nextTop) {
          if (entry.trigger && entry.trigger.isConnected !== false && (!nextTop.backdrop.contains || nextTop.backdrop.contains(entry.trigger)) && typeof entry.trigger.focus === 'function') {
            try { entry.trigger.focus(); } catch {}
          } else focusInside(nextTop);
          return;
        }
        const trigger = entry.trigger;
        if (trigger && trigger.isConnected !== false && typeof trigger.focus === 'function') {
          try { trigger.focus(); } catch {}
          return;
        }
        const fallback = resolveTarget(options.fallbackFocus || entry.fallbackFocus, null);
        if (fallback && fallback.isConnected !== false && typeof fallback.focus === 'function') {
          try { fallback.focus(); } catch {}
        }
      },
      isOpen(backdrop) { return backdrop ? stack.some(item => item.backdrop === backdrop) : stack.length > 0; },
      getTop() { return stack.length > 0 ? stack[stack.length - 1].backdrop : null; },
      getFocusable,
      preserveFocus(container, mutateFn, fallbackTarget) {
        if (typeof mutateFn !== 'function') return undefined;
        const doc = getDoc();
        const containers = Array.isArray(container) ? container.filter(Boolean) : (container ? [container] : []);
        const primaryContainer = containers[0] || null;
        const activeBefore = doc?.activeElement || null;
        const hadFocus = Boolean(
          activeBefore
          && activeBefore !== doc?.body
          && activeBefore !== doc?.documentElement
          && containers.some(c => containsElement(c, activeBefore))
        );

        const result = mutateFn();
        if (!hadFocus) return result;

        const activeAfter = doc?.activeElement || null;
        const focusLost = !activeAfter
          || activeAfter === doc?.body
          || activeAfter === doc?.documentElement
          || !isUsableFocusTarget(activeAfter, null)
          || (activeAfter === activeBefore && !containers.some(c => containsElement(c, activeAfter)));

        if (!focusLost) return result;

        const activeModal = stack.length > 0 ? stack[stack.length - 1].backdrop : null;
        const resolveRoot = primaryContainer || activeModal;
        const resolved = resolveTarget(fallbackTarget, resolveRoot);
        if (isUsableFocusTarget(resolved, activeModal)) {
          try { resolved.focus(); } catch {}
          return result;
        }

        if (activeModal) {
          const modalFocusables = getFocusable(activeModal).filter(el => isUsableFocusTarget(el, activeModal));
          if (modalFocusables.length > 0) {
            try { modalFocusables[0].focus(); } catch {}
            return result;
          }
          focusBackdropFallback(activeModal);
          return result;
        }

        if (primaryContainer) {
          const containerFocusables = getFocusable(primaryContainer).filter(el => isUsableFocusTarget(el, primaryContainer));
          if (containerFocusables.length > 0) {
            try { containerFocusables[0].focus(); } catch {}
          }
        }
        return result;
      }
    };
    return Object.freeze(api);
  }

  const ModalFocusManager = createModalFocusManager();

  function escapeDisclosureAttr(value) {
    if (typeof shared.esc === 'function') return shared.esc(value);
    return String(value ?? '').replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  }

  function resolveDisclosureLabels(options, callerName) {
    const expandLabel = String(options?.expandLabel ?? '').trim();
    const collapseLabel = String(options?.collapseLabel ?? '').trim();
    if (!expandLabel || !collapseLabel) throw new Error(`${callerName} requires non-empty expandLabel and collapseLabel`);
    return { expandLabel, collapseLabel };
  }

  function syncDisclosureButton(button, options = {}) {
    if (!button || typeof button.setAttribute !== 'function') return false;
    const expanded = Boolean(options.expanded);
    const { expandLabel, collapseLabel } = resolveDisclosureLabels(options, 'syncDisclosureButton');
    const label = expanded ? collapseLabel : expandLabel;
    button.setAttribute('aria-expanded', String(expanded));
    button.setAttribute('aria-label', label);
    if (options.setTitle !== false) button.setAttribute('title', label);
    const controlsId = String(options.controlsId ?? '').trim();
    if (controlsId) button.setAttribute('aria-controls', controlsId);
    return expanded;
  }

  function disclosureAttrs(options = {}) {
    const expanded = Boolean(options.expanded);
    const { expandLabel, collapseLabel } = resolveDisclosureLabels(options, 'disclosureAttrs');
    const label = expanded ? collapseLabel : expandLabel;
    const parts = [`aria-expanded="${expanded ? 'true' : 'false'}"`, `aria-label="${escapeDisclosureAttr(label)}"`];
    if (options.setTitle !== false) parts.push(`title="${escapeDisclosureAttr(label)}"`);
    const controlsId = String(options.controlsId ?? '').trim();
    if (controlsId) parts.push(`aria-controls="${escapeDisclosureAttr(controlsId)}"`);
    return parts.join(' ');
  }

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
    if (marker && typeof marker === 'object') markerPopupDisclosureState.delete(marker);
  }

  function ensureMarkerPopupCleanup(marker) {
    if (!marker || typeof marker !== 'object' || markerPopupCleanupBound.has(marker) || typeof marker.on !== 'function') return;
    markerPopupCleanupBound.add(marker);
    const cleanup = () => clearMarkerPopupState(marker);
    try { marker.on('popupclose', cleanup); marker.on('remove', cleanup); } catch {}
  }

  function refreshMarkerPopup(marker, buildHtml, options = {}) {
    if (!marker || typeof buildHtml !== 'function' || typeof marker.setPopupContent !== 'function') return false;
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
        ghostNoticeOpen = Boolean(prevNotice?.classList?.contains('is-open') || prevToggle?.getAttribute?.('aria-expanded') === 'true');
        if (ghostNoticeOpen) markerPopupDisclosureState.set(marker, true);
        else markerPopupDisclosureState.delete(marker);
      } else {
        ghostNoticeOpen = Boolean(markerPopupDisclosureState.get(marker));
      }
      const activeEl = doc?.activeElement || null;
      toggleHadFocus = Boolean(prevToggle && activeEl && (activeEl === prevToggle || (typeof prevToggle.contains === 'function' && prevToggle.contains(activeEl))));
    }

    marker.setPopupContent(buildHtml({ ghostNoticeOpen }));
    if (isOpen && toggleHadFocus) {
      const nextToggle = getPopupRootElement(marker)?.querySelector?.(toggleSelector) || null;
      if (nextToggle && typeof nextToggle.focus === 'function') {
        try { nextToggle.focus({ preventScroll: true }); } catch { try { nextToggle.focus(); } catch {} }
      }
    }
    return true;
  }

  function renderScrollableRegion({ content = '', label = '', className = '', attrs = '' } = {}) {
    const cls = typeof className === 'string' ? className.trim() : '';
    const rawLabel = typeof label === 'string' ? label.trim() : '';
    let labelAttr = rawLabel ? escapeDisclosureAttr(rawLabel) : '';
    if (!labelAttr && typeof content === 'string') {
      const capMatch = content.match(/<caption\b[^>]*>([\s\S]*?)<\/caption>/i);
      const capText = capMatch ? capMatch[1].replace(/<[^>]+>/g, '').trim() : '';
      if (capText) labelAttr = capText.replace(/"/g, '&quot;');
    }
    if (!labelAttr) throw new Error('renderScrollableRegion requires a non-empty label or table <caption>');
    const classAttr = cls ? ` class="${escapeDisclosureAttr(cls)}"` : '';
    const extraAttrs = typeof attrs === 'string' && attrs.trim() ? ` ${attrs.trim()}` : '';
    return `<div${classAttr} tabindex="0" role="region" aria-label="${labelAttr}"${extraAttrs}>${content}</div>`;
  }

  Object.assign(shared, {
    announceStatus,
    syncStickyHeaderOffset,
    OverlayCoordinator,
    ModalFocusManager,
    syncDisclosureButton,
    disclosureAttrs,
    refreshMarkerPopup,
    clearMarkerPopupState,
    renderScrollableRegion
  });
})(typeof window !== 'undefined' ? window : globalThis);
