/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  setupMapResizeControls() {
    const expandWidthBtn = document.getElementById('btn-map-expand-width');
    const expandLabel = document.getElementById('map-expand-label') || expandWidthBtn?.querySelector('span');
    const mapContainer = document.getElementById('map-container');
    const explorerGrid = document.querySelector('.explorer-grid');
    const resizeBar = document.getElementById('map-resize-bar');
    const decreaseHeightBtn = document.getElementById('btn-map-height-decrease');
    const increaseHeightBtn = document.getElementById('btn-map-height-increase');

    const MIN_HEIGHT = 260;
    const MAX_HEIGHT = 900;
    const DEFAULT_HEIGHT = 480;
    const EXPANDED_HEIGHT = 560;
    const KEY_STEP = 40;
    const PAGE_STEP = 120;
    const BUTTON_STEP = 80;
    const DRAG_THRESHOLD_PX = 4;
    const HEIGHT_PRESETS = [260, 480, 700, 900];

    const clampHeight = (heightPx) => Math.max(MIN_HEIGHT, Math.min(MAX_HEIGHT, Math.round(heightPx)));

    const getCurrentHeight = () => {
      const inline = parseInt(mapContainer?.style?.height, 10);
      if (Number.isFinite(inline) && inline > 0) return clampHeight(inline);
      const measured = Math.round(mapContainer?.getBoundingClientRect?.().height || mapContainer?.offsetHeight || 0);
      if (measured > 0) return clampHeight(measured);
      const ariaNow = parseInt(resizeBar?.getAttribute?.('aria-valuenow'), 10);
      if (Number.isFinite(ariaNow) && ariaNow > 0) return clampHeight(ariaNow);
      return DEFAULT_HEIGHT;
    };

    const syncResizeState = (heightPx) => {
      const clamped = clampHeight(heightPx);
      if (resizeBar) {
        resizeBar.setAttribute('aria-valuenow', String(clamped));
        resizeBar.setAttribute('aria-valuetext', `${clamped} px`);
      }
      if (decreaseHeightBtn) {
        decreaseHeightBtn.disabled = clamped <= MIN_HEIGHT;
      }
      if (increaseHeightBtn) {
        increaseHeightBtn.disabled = clamped >= MAX_HEIGHT;
      }
      return clamped;
    };

    const applyMapHeight = (heightPx) => {
      const clamped = clampHeight(heightPx);
      if (mapContainer) {
        mapContainer.style.height = `${clamped}px`;
        mapContainer.style.minHeight = `${Math.min(MIN_HEIGHT, clamped)}px`;
        mapContainer.style.maxHeight = 'none';
      }
      syncResizeState(clamped);
      this.mapController?.invalidateSize();
      return clamped;
    };

    const animateResize = (durationMs = 400) => {
      const startTime = performance.now();
      const tick = (now) => {
        this.mapController?.invalidateSize();
        if (now - startTime < durationMs) {
          requestAnimationFrame(tick);
        } else {
          this.mapController?.invalidateSize();
        }
      };
      requestAnimationFrame(tick);
    };

    let isExpanded = false;
    // Label and title follow the state and the language (also redrawn on arribo:lang).
    const applyExpandLabels = () => {
      const expanded = explorerGrid ? explorerGrid.classList.contains('expanded-width') : isExpanded;
      if (expandLabel) expandLabel.textContent = expanded ? window.TransitUtils.t('map.normal') : window.TransitUtils.t('map.wide');
      if (expandWidthBtn) expandWidthBtn.title = expanded ? window.TransitUtils.t('map.shrinkTitle') : window.TransitUtils.t('map.expandTitle');
    };
    this._applyMapExpandLabels = applyExpandLabels;
    applyExpandLabels();
    expandWidthBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      isExpanded = !isExpanded;

      const performToggle = () => {
        explorerGrid?.classList.toggle('expanded-width', isExpanded);
        expandWidthBtn.classList.toggle('active', isExpanded);
        this.syncSchedulePlacement();
        applyExpandLabels();
        if (mapContainer) {
          mapContainer.style.height = isExpanded ? `${EXPANDED_HEIGHT}px` : '';
          if (!isExpanded) {
            mapContainer.style.minHeight = '';
            mapContainer.style.maxHeight = '';
          }
        }
        syncResizeState(isExpanded ? EXPANDED_HEIGHT : DEFAULT_HEIGHT);
      };

      if (typeof document.startViewTransition === 'function' && !window.TransitUtils?.prefersReducedMotion?.()) {
        const transition = document.startViewTransition(() => {
          performToggle();
        });
        animateResize(480);
        transition.finished.finally(() => {
          this.mapController?.invalidateSize();
        });
      } else {
        performToggle();
        animateResize(480);
      }
    });

    mapContainer?.addEventListener('transitionend', () => {
      this.mapController?.invalidateSize();
    });

    explorerGrid?.addEventListener('transitionend', () => {
      this.mapController?.invalidateSize();
    });

    if (resizeBar && mapContainer) {
      let isDragging = false;
      let didDrag = false;
      let suppressClick = false;
      let suppressClickTimer = null;
      let startY = 0;
      let startHeight = 0;

      syncResizeState(getCurrentHeight());

      const onStart = (e) => {
        if (e.type === 'mousedown') e.preventDefault();
        isDragging = true;
        didDrag = false;
        startY = (e.touches && e.touches.length > 0) ? e.touches[0].clientY : e.clientY;
        startHeight = getCurrentHeight();
        resizeBar.classList.add('dragging');
        mapContainer.classList.add('is-resizing');
        document.body.style.cursor = 'ns-resize';
        document.body.style.userSelect = 'none';
        window.addEventListener('mousemove', onMove);
        window.addEventListener('touchmove', onMove, { passive: false });
        window.addEventListener('mouseup', onEnd);
        window.addEventListener('touchend', onEnd);
        window.addEventListener('touchcancel', onEnd);
      };

      const onMove = (e) => {
        if (!isDragging) return;
        if (e.cancelable) e.preventDefault();
        const clientY = (e.touches && e.touches.length > 0) ? e.touches[0].clientY : e.clientY;
        if (typeof clientY !== 'number') return;

        const delta = clientY - startY;
        if (Math.abs(delta) >= DRAG_THRESHOLD_PX) {
          didDrag = true;
        }
        if (didDrag) {
          applyMapHeight(startHeight + delta);
        }
      };

      const onEnd = () => {
        if (isDragging) {
          isDragging = false;
          if (didDrag) {
            suppressClick = true;
            if (suppressClickTimer) clearTimeout(suppressClickTimer);
            suppressClickTimer = setTimeout(() => {
              suppressClick = false;
              suppressClickTimer = null;
            }, 0);
          }
          didDrag = false;
          resizeBar.classList.remove('dragging');
          mapContainer.classList.remove('is-resizing');
          document.body.style.cursor = '';
          document.body.style.userSelect = '';
          this.mapController?.invalidateSize();
          window.removeEventListener('mousemove', onMove);
          window.removeEventListener('touchmove', onMove);
          window.removeEventListener('mouseup', onEnd);
          window.removeEventListener('touchend', onEnd);
          window.removeEventListener('touchcancel', onEnd);
        }
      };

      resizeBar.addEventListener('mousedown', onStart);
      resizeBar.addEventListener('touchstart', onStart, { passive: true });

      resizeBar.addEventListener('click', () => {
        if (suppressClick) {
          suppressClick = false;
          if (suppressClickTimer) {
            clearTimeout(suppressClickTimer);
            suppressClickTimer = null;
          }
          return;
        }
        const current = getCurrentHeight();
        const nextPreset = HEIGHT_PRESETS.find((preset) => preset > current) ?? HEIGHT_PRESETS[0];
        applyMapHeight(nextPreset);
      });

      resizeBar.addEventListener('keydown', (e) => {
        const current = getCurrentHeight();
        if (e.key === 'ArrowDown') {
          e.preventDefault();
          applyMapHeight(current + KEY_STEP);
        } else if (e.key === 'ArrowUp') {
          e.preventDefault();
          applyMapHeight(current - KEY_STEP);
        } else if (e.key === 'PageDown') {
          e.preventDefault();
          applyMapHeight(current + PAGE_STEP);
        } else if (e.key === 'PageUp') {
          e.preventDefault();
          applyMapHeight(current - PAGE_STEP);
        } else if (e.key === 'Home') {
          e.preventDefault();
          applyMapHeight(MIN_HEIGHT);
        } else if (e.key === 'End') {
          e.preventDefault();
          applyMapHeight(MAX_HEIGHT);
        }
      });

      decreaseHeightBtn?.addEventListener('click', () => {
        applyMapHeight(getCurrentHeight() - BUTTON_STEP);
      });

      increaseHeightBtn?.addEventListener('click', () => {
        applyMapHeight(getCurrentHeight() + BUTTON_STEP);
      });
    }
  }
  });
})();
