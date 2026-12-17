/**
 * planner-bindings.js — DOM event wiring controller for the planner screen.
 */
import { TransitUtils } from '../../shared/utils.js';

export class PlannerBindingsController {
  constructor({ app, store }) {
    this.app = app;
    this.store = store;
  }

  bindEvents() {
    const app = this.app;
    const store = this.store;
    const originInput = document.getElementById('page-planner-origin');
    const destInput = document.getElementById('page-planner-dest');
    const searchBtn = document.getElementById('btn-page-planner-search');
    const swapBtn = document.getElementById('btn-page-planner-swap');
    const gpsBtn = document.getElementById('btn-page-planner-gps');

    if (originInput) {
      app.setupAutocomplete(originInput, document.getElementById('page-planner-origin-dropdown'));
      originInput.addEventListener('input', () => {
        if (originInput.value.trim()) {
          app.clearFieldError('page-planner-origin', 'page-planner-origin-error');
        }
      });
      originInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && !e.defaultPrevented) app.runSearch();
      });
    }

    if (destInput) {
      app.setupAutocomplete(destInput, document.getElementById('page-planner-dest-dropdown'));
      destInput.addEventListener('input', () => {
        if (destInput.value.trim()) {
          app.clearFieldError('page-planner-dest', 'page-planner-dest-error');
        }
      });
      destInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && !e.defaultPrevented) app.runSearch();
      });
    }

    if (searchBtn) {
      searchBtn.addEventListener('click', () => app.runSearch());
    }

    if (swapBtn) {
      swapBtn.addEventListener('click', () => {
        if (!originInput || !destInput) return;
        const tmp = originInput.value;
        originInput.value = destInput.value;
        destInput.value = tmp;
        for (const key of ['stopId', 'lat', 'lon', 'direction']) {
          const origVal = originInput.dataset[key];
          const destVal = destInput.dataset[key];
          if (destVal !== undefined) originInput.dataset[key] = destVal;
          else delete originInput.dataset[key];
          if (origVal !== undefined) destInput.dataset[key] = origVal;
          else delete destInput.dataset[key];
        }
        if (originInput.value.trim()) app.clearFieldError('page-planner-origin', 'page-planner-origin-error');
        if (destInput.value.trim()) app.clearFieldError('page-planner-dest', 'page-planner-dest-error');
        if (originInput.value && destInput.value) {
          app.runSearch();
        }
      });
    }

    if (gpsBtn) {
      gpsBtn.addEventListener('click', () => app.handleGpsLocation());
    }

    const pickOriginBtn = document.getElementById('btn-page-planner-pick-origin');
    const pickDestBtn = document.getElementById('btn-page-planner-pick-dest');
    const pickCancelBtn = document.getElementById('btn-plan-map-pick-cancel');
    if (pickOriginBtn) {
      pickOriginBtn.addEventListener('click', () => {
        app.setMapPickMode(store.get('mapPickMode') === 'origin' ? null : 'origin');
      });
    }
    if (pickDestBtn) {
      pickDestBtn.addEventListener('click', () => {
        app.setMapPickMode(store.get('mapPickMode') === 'dest' ? null : 'dest');
      });
    }
    if (pickCancelBtn) {
      pickCancelBtn.addEventListener('click', () => app.setMapPickMode(null));
    }
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && store.get('mapPickMode') && !TransitUtils?.ModalFocusManager?.isOpen?.()) {
        app.setMapPickMode(null);
      }
    });

    const presetsContainer = document.querySelector('.plan-presets');
    if (presetsContainer) {
      presetsContainer.addEventListener('click', (e) => {
        const btn = e.target.closest('.plan-preset-chip');
        if (!btn) return;
        const stopName = btn.getAttribute('data-stop');
        if (destInput) {
          destInput.value = stopName;
          delete destInput.dataset.stopId;
          delete destInput.dataset.lat;
          delete destInput.dataset.lon;
          delete destInput.dataset.direction;
          app.clearFieldError('page-planner-dest', 'page-planner-dest-error');
          if (originInput && originInput.value.trim()) {
            app.runSearch();
          } else if (originInput) {
            originInput.focus();
          }
        }
      });
    }

    const prefsGroup = document.getElementById('planner-prefs-group');
    if (prefsGroup) {
      prefsGroup.addEventListener('click', (e) => {
        const pill = e.target.closest('.plan-pref-pill');
        if (!pill) return;
        document.querySelectorAll('.plan-pref-pill').forEach(p => p.classList.remove('active'));
        pill.classList.add('active');
        store.set('selectedPreference', pill.dataset.pref || 'fastest');
        if (originInput && originInput.value.trim() && destInput && destInput.value.trim()) {
          app.runSearch();
        }
      });
    }

    const timeTabs = document.getElementById('planner-time-tabs');
    const timeInputs = document.getElementById('planner-time-inputs');
    const timeInputVal = document.getElementById('plan-time-val');
    const dateInputVal = document.getElementById('plan-date-val');

    const nowD = new Date();
    if (timeInputVal && !timeInputVal.value) {
      const hh = String(nowD.getHours()).padStart(2, '0');
      const mm = String(nowD.getMinutes()).padStart(2, '0');
      timeInputVal.value = `${hh}:${mm}`;
    }
    if (dateInputVal && !dateInputVal.value) {
      const yyyy = nowD.getFullYear();
      const mm = String(nowD.getMonth() + 1).padStart(2, '0');
      const dd = String(nowD.getDate()).padStart(2, '0');
      dateInputVal.value = `${yyyy}-${mm}-${dd}`;
    }

    if (timeTabs) {
      timeTabs.addEventListener('click', (e) => {
        const tab = e.target.closest('.plan-time-tab');
        if (!tab) return;
        document.querySelectorAll('.plan-time-tab').forEach(t => t.classList.remove('active'));
        tab.classList.add('active');
        const nextMode = tab.dataset.timeMode || 'now';
        store.set('timeMode', nextMode);
        if (timeInputs) {
          timeInputs.style.display = nextMode === 'future' ? 'block' : 'none';
        }
        if (originInput && originInput.value.trim() && destInput && destInput.value.trim()) {
          app.runSearch();
        }
      });
    }

    if (timeInputVal) {
      timeInputVal.addEventListener('change', () => {
        if (store.get('timeMode') === 'future' && originInput && originInput.value.trim() && destInput && destInput.value.trim()) {
          app.runSearch();
        }
      });
    }
    if (dateInputVal) {
      dateInputVal.addEventListener('change', () => {
        if (store.get('timeMode') === 'future' && originInput && originInput.value.trim() && destInput && destInput.value.trim()) {
          app.runSearch();
        }
      });
    }

    const toggleSecondaryBtn = document.getElementById('btn-toggle-secondary-options');
    if (toggleSecondaryBtn) {
      toggleSecondaryBtn.addEventListener('click', () => {
        const secondary = document.getElementById('planner-secondary-options');
        const isCollapsed = secondary?.classList.contains('is-collapsed');
        app.setSecondaryOptionsVisibility(isCollapsed);
        if (isCollapsed) {
          if (typeof app.setSheetState === 'function') {
            app.setSheetState('expanded');
          }
          if (secondary && typeof secondary.scrollIntoView === 'function') {
            setTimeout(() => {
              secondary.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
            }, 60);
          }
        }
      });
    }

    const btnCloseGuide = document.getElementById('btn-close-nav-guide');
    const btnNavPrev = document.getElementById('btn-nav-prev');
    const btnNavNext = document.getElementById('btn-nav-next');
    const guideModal = document.getElementById('nav-guide-modal');

    if (btnCloseGuide) {
      btnCloseGuide.addEventListener('click', () => app.closeGuidedNavigation());
    }
    if (btnNavPrev) {
      btnNavPrev.addEventListener('click', () => app.prevGuideStep());
    }
    if (btnNavNext) {
      btnNavNext.addEventListener('click', () => app.nextGuideStep());
    }
    if (guideModal) {
      guideModal.addEventListener('click', (e) => {
        if (e.target === guideModal) app.closeGuidedNavigation();
      });
    }

    const resultsContainer = document.getElementById('page-planner-results');
    if (resultsContainer) {
      resultsContainer.addEventListener('click', (e) => {
        if (e.target.closest('.plan-retry-btn')) {
          app.runSearch();
          return;
        }
        if (e.target.closest('a')) return;
        const btnGuide = e.target.closest('.btn-start-guided-nav');
        if (btnGuide) {
          e.stopPropagation();
          const idx = parseInt(btnGuide.getAttribute('data-itinerary-index'), 10);
          if (!isNaN(idx)) {
            app.startGuidedNavigation(idx);
          }
          return;
        }

        const card = e.target.closest('.planner-itinerary-card');
        if (!card) return;
        const idx = parseInt(card.getAttribute('data-itinerary-index'), 10);
        if (!isNaN(idx)) {
          app.selectItinerary(idx);
        }
      });
    }

    this._bindSheetControls();
  }

  _bindSheetControls() {
    const app = this.app;
    const store = this.store;
    const btnSheetMap = document.getElementById('btn-sheet-map');
    const btnSheetSplit = document.getElementById('btn-sheet-split');
    const btnSheetRoutes = document.getElementById('btn-sheet-routes');
    const sheetBar = document.getElementById('plan-sheet-bar');
    const floatingRoutesBtn = document.getElementById('btn-floating-routes');

    if (btnSheetMap) {
      btnSheetMap.addEventListener('click', (e) => {
        e.stopPropagation();
        app.setSheetState('peek');
      });
    }

    if (btnSheetSplit) {
      btnSheetSplit.addEventListener('click', (e) => {
        e.stopPropagation();
        app.setSheetState('split');
      });
    }

    if (btnSheetRoutes) {
      btnSheetRoutes.addEventListener('click', (e) => {
        e.stopPropagation();
        app.setSheetState('expanded');
      });
    }

    if (sheetBar) {
      const sidebar = document.getElementById('plan-sidebar') || sheetBar.closest?.('.plan-sidebar');
      let dragActive = false;
      let dragMoved = false;
      let suppressNextClick = false;
      let startY = 0;
      let startHeight = 0;
      let lastDeltaY = 0;

      const finishDrag = () => {
        if (!dragActive) return;
        dragActive = false;
        sheetBar.classList?.remove?.('is-dragging');
        if (sidebar) {
          sidebar.style.transition = '';
          sidebar.style.height = '';
        }
        if (dragMoved) {
          suppressNextClick = true;
          setTimeout(() => { suppressNextClick = false; }, 120);
          const cur = store.get('currentSheetState') || 'split';
          if (lastDeltaY <= -140) {
            app.setSheetState('expanded');
          } else if (lastDeltaY >= 140) {
            app.setSheetState('peek');
          } else if (lastDeltaY <= -30) {
            app.setSheetState(cur === 'peek' ? 'split' : 'expanded');
          } else if (lastDeltaY >= 30) {
            app.setSheetState(cur === 'expanded' ? 'split' : 'peek');
          } else {
            app.setSheetState(cur);
          }
        }
        dragMoved = false;
      };

      sheetBar.addEventListener('pointerdown', (e) => {
        if (e.target?.closest?.('.sheet-toggle-btn')) return;
        if (e.button !== undefined && e.button !== 0) return;
        dragActive = true;
        dragMoved = false;
        startY = e.clientY;
        lastDeltaY = 0;
        startHeight = sidebar?.getBoundingClientRect ? sidebar.getBoundingClientRect().height : 0;
        sheetBar.classList?.add?.('is-dragging');
        sheetBar.setPointerCapture?.(e.pointerId);
        if (sidebar && startHeight > 0) {
          sidebar.style.transition = 'none';
        }
      });

      sheetBar.addEventListener('pointermove', (e) => {
        if (!dragActive) return;
        const dy = e.clientY - startY;
        lastDeltaY = dy;
        if (Math.abs(dy) >= 8) dragMoved = true;
        if (dragMoved && sidebar && startHeight > 0) {
          const parentH = sidebar.parentElement?.getBoundingClientRect?.().height || window.innerHeight || 700;
          const nextH = Math.max(54, Math.min(parentH * 0.92, startHeight - dy));
          sidebar.style.height = `${Math.round(nextH)}px`;
        }
      });

      sheetBar.addEventListener('pointerup', finishDrag);
      sheetBar.addEventListener('pointercancel', finishDrag);

      sheetBar.addEventListener('click', (e) => {
        if (suppressNextClick) return;
        if (e.target.closest('.sheet-toggle-btn')) return;
        const cur = store.get('currentSheetState');
        if (cur === 'peek') {
          app.setSheetState('split');
        } else if (cur === 'split') {
          app.setSheetState('expanded');
        } else {
          app.setSheetState('split');
        }
      });
    }

    if (floatingRoutesBtn) {
      floatingRoutesBtn.addEventListener('click', () => {
        app.setSheetState('expanded');
      });
    }

    const btnTripEdit = document.getElementById('btn-trip-edit');
    const btnExpandSearch = document.getElementById('btn-expand-search');
    if (btnTripEdit) {
      btnTripEdit.addEventListener('click', () => app.toggleSearchForm(true));
    }
    if (btnExpandSearch) {
      btnExpandSearch.addEventListener('click', () => app.toggleSearchForm(true));
    }

    const resultsArea = document.getElementById('page-planner-results');
    if (resultsArea) {
      resultsArea.addEventListener('scroll', () => {
        const hint = document.getElementById('plan-scroll-hint');
        if (hint && resultsArea.scrollTop > 30) {
          hint.style.opacity = '0';
        }
      }, { passive: true });
    }
  }
}
