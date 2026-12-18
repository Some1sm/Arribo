/**
 * Modal focus management for Arribo!: focus trapping, inert background toggling,
 * Escape dismissal, and focus preservation across dynamic DOM updates.
 * Attaches ModalFocusManager to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});
  const MODAL_INERT_EXEMPT_ATTR = 'data-modal-inert-exempt';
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
        shared.OverlayCoordinator?.dismissAll?.();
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

  shared.ModalFocusManager = createModalFocusManager();
})(typeof window !== 'undefined' ? window : globalThis);
