/**
 * planner-bindings.js — every DOM listener the planner page installs.
 *
 * Kept apart from planner-core.js so neither file grows into a catch-all:
 * core owns state and layout, this owns the event wiring.
 */

(() => {
  'use strict';
  Object.assign(globalThis.PlannerPageApp.prototype, {
  bindEvents() {
    const originInput = document.getElementById('page-planner-origin');
    const destInput = document.getElementById('page-planner-dest');
    const searchBtn = document.getElementById('btn-page-planner-search');
    const swapBtn = document.getElementById('btn-page-planner-swap');
    const gpsBtn = document.getElementById('btn-page-planner-gps');

    if (originInput) {
      this.setupAutocomplete(originInput, document.getElementById('page-planner-origin-dropdown'));
      originInput.addEventListener('input', () => {
        if (originInput.value.trim()) {
          this.clearFieldError('page-planner-origin', 'page-planner-origin-error');
        }
      });
      originInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && !e.defaultPrevented) this.runSearch();
      });
    }

    if (destInput) {
      this.setupAutocomplete(destInput, document.getElementById('page-planner-dest-dropdown'));
      destInput.addEventListener('input', () => {
        if (destInput.value.trim()) {
          this.clearFieldError('page-planner-dest', 'page-planner-dest-error');
        }
      });
      destInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && !e.defaultPrevented) this.runSearch();
      });
    }

    if (searchBtn) {
      searchBtn.addEventListener('click', () => this.runSearch());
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
        if (originInput.value.trim()) this.clearFieldError('page-planner-origin', 'page-planner-origin-error');
        if (destInput.value.trim()) this.clearFieldError('page-planner-dest', 'page-planner-dest-error');
        if (originInput.value && destInput.value) {
          this.runSearch();
        }
      });
    }

    if (gpsBtn) {
      gpsBtn.addEventListener('click', () => this.handleGpsLocation());
    }

    const pickOriginBtn = document.getElementById('btn-page-planner-pick-origin');
    const pickDestBtn = document.getElementById('btn-page-planner-pick-dest');
    const pickCancelBtn = document.getElementById('btn-plan-map-pick-cancel');
    if (pickOriginBtn) {
      pickOriginBtn.addEventListener('click', () => {
        this.setMapPickMode(this.mapPickMode === 'origin' ? null : 'origin');
      });
    }
    if (pickDestBtn) {
      pickDestBtn.addEventListener('click', () => {
        this.setMapPickMode(this.mapPickMode === 'dest' ? null : 'dest');
      });
    }
    if (pickCancelBtn) {
      pickCancelBtn.addEventListener('click', () => this.setMapPickMode(null));
    }
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && this.mapPickMode && !window.TransitUtils?.ModalFocusManager?.isOpen?.()) {
        this.setMapPickMode(null);
      }
    });

    // Presets delegation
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
          this.clearFieldError('page-planner-dest', 'page-planner-dest-error');
          if (originInput && originInput.value.trim()) {
            this.runSearch();
          } else if (originInput) {
            originInput.focus();
          }
        }
      });
    }

    // Preferences pills delegation
    const prefsGroup = document.getElementById('planner-prefs-group');
    if (prefsGroup) {
      prefsGroup.addEventListener('click', (e) => {
        const pill = e.target.closest('.plan-pref-pill');
        if (!pill) return;
        document.querySelectorAll('.plan-pref-pill').forEach(p => p.classList.remove('active'));
        pill.classList.add('active');
        this.selectedPreference = pill.dataset.pref || 'fastest';
        if (originInput && originInput.value.trim() && destInput && destInput.value.trim()) {
          this.runSearch();
        }
      });
    }

    // Departure time mode tabs
    const timeTabs = document.getElementById('planner-time-tabs');
    const timeInputs = document.getElementById('planner-time-inputs');
    const timeInputVal = document.getElementById('plan-time-val');
    const dateInputVal = document.getElementById('plan-date-val');

    // Default time & date inputs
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
        this.timeMode = tab.dataset.timeMode || 'now';
        if (timeInputs) {
          timeInputs.style.display = this.timeMode === 'future' ? 'block' : 'none';
        }
        if (originInput && originInput.value.trim() && destInput && destInput.value.trim()) {
          this.runSearch();
        }
      });
    }

    if (timeInputVal) {
      timeInputVal.addEventListener('change', () => {
        if (this.timeMode === 'future' && originInput && originInput.value.trim() && destInput && destInput.value.trim()) {
          this.runSearch();
        }
      });
    }
    if (dateInputVal) {
      dateInputVal.addEventListener('change', () => {
        if (this.timeMode === 'future' && originInput && originInput.value.trim() && destInput && destInput.value.trim()) {
          this.runSearch();
        }
      });
    }

    // Secondary options toggle (Horari, a peu, trajectes desats)
    const toggleSecondaryBtn = document.getElementById('btn-toggle-secondary-options');
    if (toggleSecondaryBtn) {
      toggleSecondaryBtn.addEventListener('click', () => {
        const secondary = document.getElementById('planner-secondary-options');
        const isCollapsed = secondary?.classList.contains('is-collapsed');
        this.setSecondaryOptionsVisibility(isCollapsed);
        if (isCollapsed) {
          if (typeof this.setSheetState === 'function') {
            this.setSheetState('expanded');
          }
          if (secondary && typeof secondary.scrollIntoView === 'function') {
            setTimeout(() => {
              secondary.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
            }, 60);
          }
        }
      });
    }

    // Guided Navigation Sheet controls
    const btnCloseGuide = document.getElementById('btn-close-nav-guide');
    const btnNavPrev = document.getElementById('btn-nav-prev');
    const btnNavNext = document.getElementById('btn-nav-next');
    const guideModal = document.getElementById('nav-guide-modal');

    if (btnCloseGuide) {
      btnCloseGuide.addEventListener('click', () => this.closeGuidedNavigation());
    }
    if (btnNavPrev) {
      btnNavPrev.addEventListener('click', () => this.prevGuideStep());
    }
    if (btnNavNext) {
      btnNavNext.addEventListener('click', () => this.nextGuideStep());
    }
    if (guideModal) {
      guideModal.addEventListener('click', (e) => {
        if (e.target === guideModal) this.closeGuidedNavigation();
      });
    }

    // Itinerary cards container delegation (AGENTS.md §8 compliant)
    const resultsContainer = document.getElementById('page-planner-results');
    if (resultsContainer) {
      resultsContainer.addEventListener('click', (e) => {
        if (e.target.closest('.plan-retry-btn')) {
          this.runSearch();
          return;
        }
        const recoveryBtn = e.target.closest('[data-plan-recovery]');
        if (recoveryBtn) {
          const action = recoveryBtn.getAttribute('data-plan-recovery');
          if (action === 'swap') {
            swapBtn?.click();
          } else if (action === 'pick-map') {
            const pickTarget = (!originInput?.value?.trim() || (destInput?.value?.trim() && !originInput?.dataset?.stopId)) ? 'origin' : 'dest';
            this.setMapPickMode(pickTarget);
          } else if (action === 'adjust-time') {
            if (typeof this.setSecondaryOptionsVisibility === 'function') {
              this.setSecondaryOptionsVisibility(true);
            }
            const futureTab = document.getElementById('btn-time-future');
            if (futureTab) {
              document.querySelectorAll('.plan-time-tab').forEach(t => t.classList.remove('active'));
              futureTab.classList.add('active');
            }
            this.timeMode = 'future';
            if (timeInputs) timeInputs.style.display = 'block';
            if (timeInputVal && typeof timeInputVal.focus === 'function') timeInputVal.focus();
          }
          return;
        }
        if (e.target.closest('[data-open-report-drawer]')) return;
        if (e.target.closest('a')) return;
        const btnGuide = e.target.closest('.btn-start-guided-nav');
        if (btnGuide) {
          e.stopPropagation();
          const idx = parseInt(btnGuide.getAttribute('data-itinerary-index'), 10);
          if (!isNaN(idx)) {
            this.startGuidedNavigation(idx);
          }
          return;
        }

        const card = e.target.closest('.planner-itinerary-card');
        if (!card) return;
        const idx = parseInt(card.getAttribute('data-itinerary-index'), 10);
        if (!isNaN(idx)) {
          this.selectItinerary(idx);
        }
      });
    }

    // Mobile Bottom Sheet Toggles
    const btnSheetMap = document.getElementById('btn-sheet-map');
    const btnSheetSplit = document.getElementById('btn-sheet-split');
    const btnSheetRoutes = document.getElementById('btn-sheet-routes');
    const sheetBar = document.getElementById('plan-sheet-bar');
    const floatingRoutesBtn = document.getElementById('btn-floating-routes');

    if (btnSheetMap) {
      btnSheetMap.addEventListener('click', (e) => {
        e.stopPropagation();
        this.setSheetState('peek');
      });
    }

    if (btnSheetSplit) {
      btnSheetSplit.addEventListener('click', (e) => {
        e.stopPropagation();
        this.setSheetState('split');
      });
    }

    if (btnSheetRoutes) {
      btnSheetRoutes.addEventListener('click', (e) => {
        e.stopPropagation();
        this.setSheetState('expanded');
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
          const cur = this.currentSheetState || 'split';
          if (lastDeltaY <= -140) {
            this.setSheetState('expanded');
          } else if (lastDeltaY >= 140) {
            this.setSheetState('peek');
          } else if (lastDeltaY <= -30) {
            this.setSheetState(cur === 'peek' ? 'split' : 'expanded');
          } else if (lastDeltaY >= 30) {
            this.setSheetState(cur === 'expanded' ? 'split' : 'peek');
          } else {
            this.setSheetState(cur);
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
        if (this.currentSheetState === 'peek') {
          this.setSheetState('split');
        } else if (this.currentSheetState === 'split') {
          this.setSheetState('expanded');
        } else {
          this.setSheetState('split');
        }
      });
    }

    if (floatingRoutesBtn) {
      floatingRoutesBtn.addEventListener('click', () => {
        this.setSheetState('expanded');
      });
    }

    // Edit Trip Summary Button
    const btnTripEdit = document.getElementById('btn-trip-edit');
    const btnExpandSearch = document.getElementById('btn-expand-search');
    if (btnTripEdit) {
      btnTripEdit.addEventListener('click', () => this.toggleSearchForm(true));
    }
    if (btnExpandSearch) {
      btnExpandSearch.addEventListener('click', () => this.toggleSearchForm(true));
    }

    // Hide scroll hint when scrolled
    const resultsArea = document.getElementById('page-planner-results');
    if (resultsArea) {
      resultsArea.addEventListener('scroll', () => {
        const hint = document.getElementById('plan-scroll-hint');
        if (hint && resultsArea.scrollTop > 30) {
          hint.classList.add('is-dismissed');
        }
      }, { passive: true });
    }
  },

  resetAutocompleteDropdown(dropdownElem) {
    if (!dropdownElem) return;
    dropdownElem.classList?.remove?.('is-mobile-overlay', 'is-flipped-above');
    if (dropdownElem.style && typeof dropdownElem.style.removeProperty === 'function') {
      dropdownElem.style.removeProperty('--dropdown-top');
      dropdownElem.style.removeProperty('--dropdown-left');
      dropdownElem.style.removeProperty('--dropdown-width');
      dropdownElem.style.removeProperty('--dropdown-max-height');
    }
  },

  positionAutocompleteDropdown(inputElem, dropdownElem) {
    if (!inputElem || !dropdownElem) return;
    if (window.innerWidth > 768) {
      this.resetAutocompleteDropdown(dropdownElem);
      return;
    }
    const anchor = (typeof inputElem.closest === 'function' ? inputElem.closest('.planner-input-wrapper') : null) || inputElem;
    if (!anchor || typeof anchor.getBoundingClientRect !== 'function') return;
    const rect = anchor.getBoundingClientRect();
    if (!rect || (rect.width <= 0 && rect.height <= 0)) return;

    const vv = window.visualViewport;
    const vw = (vv && vv.width > 0) ? vv.width : (window.innerWidth || 360);
    const vh = (vv && vv.height > 0) ? vv.height : (window.innerHeight || 800);
    const vTop = (vv && Number.isFinite(vv.offsetTop)) ? vv.offsetTop : 0;
    const margin = 8;
    const gap = 4;

    const headerEl = typeof document.querySelector === 'function' ? document.querySelector('.app-header') : null;
    const headerBottom = (headerEl && typeof headerEl.getBoundingClientRect === 'function')
      ? Math.max(0, headerEl.getBoundingClientRect().bottom)
      : 0;
    const topBound = Math.max(vTop + margin, headerBottom + 4);
    const bottomBound = vTop + vh - margin;

    const spaceBelow = Math.max(0, bottomBound - (rect.bottom + gap));
    const spaceAbove = Math.max(0, (rect.top - gap) - topBound);
    const naturalH = Math.min(260, Math.max(120, dropdownElem.scrollHeight || 220));
    const flipAbove = spaceBelow < Math.min(naturalH, 150) && spaceAbove > spaceBelow;

    const maxH = Math.max(88, Math.min(260, Math.floor(flipAbove ? spaceAbove : spaceBelow)));
    const width = Math.min(Math.round(rect.width), Math.max(180, Math.round(vw - margin * 2)));
    const left = Math.max(margin, Math.min(Math.round(rect.left), Math.round(vw - width - margin)));

    dropdownElem.classList?.add?.('is-mobile-overlay');
    dropdownElem.classList?.toggle?.('is-flipped-above', flipAbove);

    if (dropdownElem.style && typeof dropdownElem.style.setProperty === 'function') {
      dropdownElem.style.setProperty('--dropdown-left', `${left}px`);
      dropdownElem.style.setProperty('--dropdown-width', `${width}px`);
      dropdownElem.style.setProperty('--dropdown-max-height', `${maxH}px`);
      const renderedH = Math.min(dropdownElem.scrollHeight || maxH, maxH);
      const top = flipAbove
        ? Math.max(Math.round(topBound), Math.round(rect.top - gap - renderedH))
        : Math.max(Math.round(topBound), Math.min(Math.round(rect.bottom + gap), Math.round(bottomBound - Math.min(renderedH, maxH))));
      dropdownElem.style.setProperty('--dropdown-top', `${top}px`);
    }
  },

  repositionOpenAutocompletes() {
    if (!Array.isArray(this._autocompleteControllers)) return;
    for (const ctrl of this._autocompleteControllers) {
      const isOpen = ctrl.combobox
        ? (typeof ctrl.combobox.isOpen === 'function' ? ctrl.combobox.isOpen() : ctrl.dropdownElem.style.display === 'block')
        : ctrl.dropdownElem.style.display === 'block';
      if (!isOpen) continue;
      this.positionAutocompleteDropdown(ctrl.inputElem, ctrl.dropdownElem);
    }
  },

  closeOpenAutocompletes() {
    if (!Array.isArray(this._autocompleteControllers)) return;
    for (const ctrl of this._autocompleteControllers) {
      ctrl.closeDropdown(false);
    }
  }
  });
})();
