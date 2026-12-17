/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  cancelLinePickerDebounce() {
    if (this.linePickerDebounceTimer) {
      clearTimeout(this.linePickerDebounceTimer);
      this.linePickerDebounceTimer = null;
    }
  },

  openLinePicker() {
    const backdrop = document.getElementById('line-picker-modal-backdrop');
    const input = document.getElementById('line-picker-search-input');
    if (!backdrop) return;
    this.cancelLinePickerDebounce();
    this.linePickerSearch = '';
    if (!this.linePickerExpandedGroups) this.linePickerExpandedGroups = new Set();
    else this.linePickerExpandedGroups.clear();
    if (input) input.value = '';
    const lines = this.pickerLines();
    const ops = this.catalogOperators();
    const groups = this.linesByOperator(lines, ops);
    this.renderLinePickerHeader({ lines, groups });
    this.renderLinePicker({ lines, ops, groups: (this.linePickerFilter || 'all') === 'all' ? groups : null });
    this._openModalBackdrop(backdrop, input, { onClose: () => this.closeLinePicker() });
  },

  setupEventListeners() {
    this.setupPageVisibility();

    // The technical telemetry card starts folded: most riders only need the
    // route below it. Each browser remembers whether it was opened.
    const telemetryToggle = document.getElementById('telemetry-toggle');
    if (telemetryToggle) {
      let telemetryOpen = false;
      try { telemetryOpen = localStorage.getItem('arribo_telemetry_open') === '1'; } catch { telemetryOpen = false; }
      this.setTelemetryExpanded(telemetryOpen);
      telemetryToggle.addEventListener('click', () => {
        const open = telemetryToggle.getAttribute('aria-expanded') !== 'true';
        this.setTelemetryExpanded(open);
        try { localStorage.setItem('arribo_telemetry_open', open ? '1' : '0'); } catch { /* storage unavailable: still toggles */ }
      });
    }

    // Delegated handler replacing inline onclick attributes (CSP compliance)
    document.addEventListener('click', (e) => {
      const websiteLink = e.target.closest('.line-website-link');
      if (websiteLink) {
        e.stopPropagation();
        return;
      }
      const lineRow = e.target.closest('[data-open-line]');
      if (lineRow) {
        this.switchLine(lineRow.dataset.openLine);
      }
    });

    // Timeline Horizontal Interaction (Mouse Wheel, Drag-to-Scroll, Arrow Navigation)
    const timelineContainer = document.getElementById('corridor-timeline-container');
    if (timelineContainer) {
      // 1. Mouse wheel horizontal scrolling (translates deltaY to scrollLeft)
      timelineContainer.addEventListener('wheel', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (!track) return;
        if (e.deltaY !== 0 && Math.abs(e.deltaY) >= Math.abs(e.deltaX)) {
          e.preventDefault();
          track.scrollLeft += e.deltaY * 1.2;
        }
      }, { passive: false });

      // 2. Mouse Drag-to-Scroll (Fluid pan)
      let isDragging = false;
      let startX = 0;
      let startScroll = 0;
      let activeTrack = null;

      const onMouseMove = (e) => {
        if (!isDragging || !activeTrack) return;
        const dx = e.pageX - startX;
        if (Math.abs(dx) > 4) {
          this._timelineDragged = true;
          e.preventDefault();
        }
        activeTrack.scrollLeft = startScroll - dx;
      };

      const onMouseUp = () => {
        if (isDragging && activeTrack) {
          activeTrack.classList.remove('is-dragging');
        }
        isDragging = false;
        activeTrack = null;
        window.removeEventListener('mousemove', onMouseMove);
        window.removeEventListener('mouseup', onMouseUp);
        setTimeout(() => { this._timelineDragged = false; }, 60);
      };

      timelineContainer.addEventListener('mousedown', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (!track || e.target.closest('button')) return;
        isDragging = true;
        activeTrack = track;
        startX = e.pageX;
        startScroll = track.scrollLeft;
        this._timelineDragged = false;
        track.classList.add('is-dragging');
        window.addEventListener('mousemove', onMouseMove);
        window.addEventListener('mouseup', onMouseUp);
      });

      // 3. Update arrow button states on scroll
      timelineContainer.addEventListener('scroll', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (track) this.updateTimelineScrollButtons(track);
      }, { capture: true, passive: true });
    }

    // Dynamic Direction buttons delegation
    const dirGroup = document.getElementById('direction-toggle-group');
    if (dirGroup) {
      dirGroup.addEventListener('click', (e) => {
        const btn = e.target.closest('.btn-direction');
        if (!btn) return;
        e.preventDefault();
        const dirId = btn.getAttribute('data-dir-id') || btn.getAttribute('data-direction');
        if (dirId && dirId !== this.activeDirection) {
          this.switchDirection(dirId);
        }
      });
    }

    // Global Event Delegation Dispatcher (AGENTS.md §8 compliant)
    document.addEventListener('click', (e) => {
      // 0. Timeline scroll navigation buttons (< and >)
      const timelineScrollBtn = e.target.closest('.btn-timeline-scroll');
      if (timelineScrollBtn) {
        e.preventDefault();
        const wrapper = timelineScrollBtn.closest('.corridor-timeline-wrapper');
        const track = wrapper?.querySelector('.corridor-timeline-track');
        if (track) {
          const isLeft = timelineScrollBtn.classList.contains('btn-timeline-scroll-left');
          track.scrollBy({ left: isLeft ? -260 : 260, behavior: 'smooth' });
        }
        return;
      }

      // 1. Corridor Steps Timeline delegation
      const step = e.target.closest('.corridor-step');
      if (step) {
        if (this._timelineDragged) {
          return;
        }
        e.preventDefault();
        const targetId = step.getAttribute('data-target-id');
        if (targetId) {
          this.setTargetStop(targetId);
        }
        return;
      }

      // 2. Direction selection action buttons delegation (from Stops Browser, Header Pills, Toolbar & Timeline)
      const dirBtn = e.target.closest('.btn-select-dir-view, .btn-timeline-select-dir, .btn-stops-card-pill, .btn-stops-dir-tab');
      if (dirBtn) {
        e.preventDefault();
        const dirId = dirBtn.getAttribute('data-dir-id');
        if (dirId && dirId !== this.activeDirection) {
          this.switchDirection(dirId);
        }
        return;
      }

      // 3. Direction Jump Navigator Buttons delegation (smooth scroll inside stops browser)
      const jumpBtn = e.target.closest('.btn-dir-jump');
      if (jumpBtn) {
        e.preventDefault();
        const targetId = jumpBtn.getAttribute('data-dir-target');
        if (targetId) {
          const targetEl = document.getElementById(targetId);
          if (targetEl) {
            targetEl.scrollIntoView({ behavior: 'smooth', block: 'start' });
          }
        }
        return;
      }

      // 4. Click departure item to focus bus on map delegation
      const depItem = e.target.closest('.departure-item.clickable-bus-dep');
      if (depItem) {
        e.preventDefault();
        const vId = depItem.getAttribute('data-vehicle-id');
        const lat = parseFloat(depItem.getAttribute('data-bus-lat'));
        const lon = parseFloat(depItem.getAttribute('data-bus-lon'));
        const stopSeq = parseInt(depItem.getAttribute('data-stop-seq'), 10) || null;
        const stopId = depItem.getAttribute('data-stop-id') || null;
        const depIdx = parseInt(depItem.getAttribute('data-dep-index'), 10) || 0;
        const coords = (lat && lon && !isNaN(lat) && !isNaN(lon)) ? { lat, lon } : null;

        this.focusBusOnMap(vId, coords, stopSeq, stopId, depIdx);
        return;
      }
    });

    // Keyboard activation for clickable departure cards
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' || e.key === ' ') {
        if (e.target.closest?.('input, textarea, select, button, a')) return;
        const depItem = e.target.closest?.('.departure-item.clickable-bus-dep');
        if (depItem) {
          e.preventDefault();
          depItem.click();
        }
      }
    });

    // Stops Browser List delegation
    const stopsList = document.getElementById('stops-list-scroll');
    if (stopsList) {
      stopsList.addEventListener('click', (e) => {
        // If clicking a direction action button or jump button, skip
        if (e.target.closest('.btn-select-dir-view') || e.target.closest('.btn-dir-jump')) return;
        
        const row = e.target.closest('.stop-row-item');
        if (!row) return;
        e.preventDefault();
        const stopId = row.getAttribute('data-stop-id');
        const stopName = row.getAttribute('data-stop-name');
        const dirId = row.getAttribute('data-dir-id');
        if (stopId) {
          this.inspectStop(stopId, stopName, null, dirId);
        }
      });
    }

    // Stops View Mode Switcher (List vs Schematic Thermometer)
    const modePills = document.getElementById('stops-view-mode-pills');
    if (modePills) {
      modePills.addEventListener('click', (e) => {
        const btn = e.target.closest('.btn-stops-view-mode');
        if (!btn) return;
        e.preventDefault();
        const mode = btn.getAttribute('data-mode') || 'schematic';
        this.setStopsViewMode(mode);
      });
      modePills.addEventListener('keydown', (e) => {
        if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return;
        const tabs = Array.from(modePills.querySelectorAll('.btn-stops-view-mode')).filter(el => !el.hidden);
        if (tabs.length < 2) return;
        const current = e.target.closest('.btn-stops-view-mode');
        const idx = tabs.indexOf(current);
        if (idx === -1) return;
        e.preventDefault();
        let nextIdx = idx;
        if (e.key === 'ArrowRight') nextIdx = (idx + 1) % tabs.length;
        else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + tabs.length) % tabs.length;
        else if (e.key === 'Home') nextIdx = 0;
        else if (e.key === 'End') nextIdx = tabs.length - 1;
        const nextBtn = tabs[nextIdx];
        if (nextBtn) {
          const mode = nextBtn.getAttribute('data-mode') || 'schematic';
          this.setStopsViewMode(mode);
          nextBtn.focus();
        }
      });
    }


    // Schematic Thermometer container delegation (AGENTS.md §8 compliant)
    const schematicContainer = document.getElementById('stops-schematic-scroll');
    if (schematicContainer) {
      schematicContainer.addEventListener('click', (e) => {
        // Share bus button clicked
        const shareBtn = e.target.closest('[data-share-bus]');
        if (shareBtn) {
          e.preventDefault();
          e.stopPropagation();
          const busId = shareBtn.getAttribute('data-share-bus');
          this.shareLiveBus(busId);
          return;
        }

        // Bus chip clicked -> focus bus on map
        const busChip = e.target.closest('.schematic-bus-chip');
        if (busChip) {
          e.preventDefault();
          const vId = busChip.getAttribute('data-vehicle-id');
          const coords = window.TransitUtils.parseCoordPair(busChip.getAttribute('data-lat'), busChip.getAttribute('data-lon'));
          if (coords) {
            this.focusBusOnMap(vId, coords);
          }
          return;
        }

        // Station node clicked -> inspect stop departures
        const node = e.target.closest('.schematic-station-item');
        if (node) {
          e.preventDefault();
          const stopId = node.getAttribute('data-stop-id');
          const stopName = node.getAttribute('data-stop-name');
          const dirId = node.getAttribute('data-dir-id');
          if (stopId) {
            this.inspectStop(stopId, stopName, null, dirId);
          }
        }
      });
    }

    // Target Stop Dropdown
    document.getElementById('target-stop-select')?.addEventListener('change', (e) => {
      if (e.target.value) this.setTargetStop(e.target.value);
    });

    // Target Stop Quick Action Buttons
    document.getElementById('btn-target-focus-map')?.addEventListener('click', (e) => {
      e.preventDefault();
      const stopObj = this.getCurrentTargetStop();

      // 1. Smoothly scroll directly down to the interactive map
      const mapCard = document.getElementById('map-card');
      if (mapCard) {
        mapCard.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }

      // 2. Focus and highlight stop on Leaflet map
      if (stopObj && stopObj.lat && stopObj.lon) {
        this.mapController?.focusTargetStop(stopObj.lat, stopObj.lon, stopObj.id || stopObj.code);
      } else if (this.mapController) {
        this.mapController.invalidateSize();
      }
    });

    document.getElementById('btn-target-toggle-fav')?.addEventListener('click', (e) => {
      e.preventDefault();
      const stopObj = this.getCurrentTargetStop();
      const sId = stopObj?.id || stopObj?.code;
      const sName = stopObj?.name || document.getElementById('target-stop-title')?.textContent || window.TransitUtils.t('stopFeat.stopFallback', { id: sId });
      if (sId) {
        this.toggleFavoriteStop(sId, sName, [this.activeLineId || 'L1']);
        this.updateTargetFavButton(sId);
      }
    });

    // Refresh Button
    document.getElementById('btn-refresh')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.refreshAllData(false); 
    });

    // Sound Alarm Button
    document.getElementById('btn-sound')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.toggleSound(); 
    });

    // Light / Dark Theme Toggle Button
    document.getElementById('btn-theme-toggle')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.toggleTheme();
    });

    // Modal Close Button & Backdrop
    document.getElementById('modal-close-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.closeStopModal();
    });

    document.getElementById('stop-modal-backdrop')?.addEventListener('click', (e) => {
      if (e.target.id === 'stop-modal-backdrop') {
        this.closeStopModal();
      }
    });

    // Filter Stops Browser Input (supporting both Thermometer and List modes)
    const searchInput = document.getElementById('stop-search-input');
    const clearSearchBtn = document.getElementById('btn-clear-stop-search');

    if (searchInput) {
      searchInput.addEventListener('input', (e) => {
        const q = (e.target.value || '').toLowerCase().trim();
        if (this.stopsViewMode === 'schematic') {
          this.filterSchematicStops(q);
        } else {
          this.filterListStops(q);
        }
      });

      searchInput.addEventListener('keydown', (e) => {
        if (e.key === 'Escape') {
          searchInput.value = '';
          if (this.stopsViewMode === 'schematic') {
            this.filterSchematicStops('');
          } else {
            this.filterListStops('');
          }
        }
      });
    }

    if (clearSearchBtn) {
      clearSearchBtn.addEventListener('click', () => {
        if (searchInput) {
          searchInput.value = '';
          searchInput.focus();
          if (this.stopsViewMode === 'schematic') {
            this.filterSchematicStops('');
          } else {
            this.filterListStops('');
          }
        }
      });
    }

    // Back to Landing / Home Navigation via Logo and Buttons
    const logoGroup = document.getElementById('header-logo-group');
    if (logoGroup) {
      logoGroup.addEventListener('click', (e) => {
        e.preventDefault();
        this.navigateToLanding();
      });
      logoGroup.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          this.navigateToLanding();
        }
      });
    }

    document.getElementById('btn-line-schedule')?.addEventListener('click', (e) => {
      e.preventDefault();
      if (this.isMapWidthExpanded()) {
        this.setStopsViewMode('schedule');
        const card = document.querySelector('.stops-browser-card');
        if (card) card.scrollIntoView({ behavior: 'smooth', block: 'start' });
      } else {
        this.loadLineSchedule();
        const card = document.getElementById('line-schedule-card');
        if (card) card.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }
    });
    document.getElementById('btn-back-to-landing')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.navigateToLanding();
    });

    // Footer Quick Links
    document.getElementById('footer-link-home')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.navigateToLanding(); 
    });
    document.getElementById('footer-link-lines')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.navigateToLanding(); 
    });
    document.getElementById('footer-link-incidents')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.openDisruptionsModal(''); 
    });
    document.getElementById('footer-link-journalism')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.openJournalismModal(24); 
    });

    // Window Hashchange & Popstate (Browser Back/Forward Navigation)
    const handleRouteNav = () => {
      this.parseUrlHash();
      if (this.activeLineId) {
        this.showActiveLineView();
        this.updateActiveLineFavButton();
        this.syncSchedulePlacement();
        if (!this.isMapWidthExpanded() || this.stopsViewMode === 'schedule') {
          this.loadLineSchedule();
        }
        this.refreshAllData(true);
      } else {
        this.showLandingView();
        this.renderLandingLines();
      }
    };

    window.addEventListener('hashchange', handleRouteNav);
    window.addEventListener('popstate', handleRouteNav);

    this.setupGlobalSearch();
    this.setupLinePicker();
    this.setupMapResizeControls();
    this.setupWorkspaceCardOrder();
    this.setupDisruptionsModal();
    this.setupTrafficEvents();
    this.setupProximityAlarmEvents();
  },

  setupWorkspaceCardOrder() {
    const grid = document.getElementById('view-explorer-grid');
    const toggleBtn = document.getElementById('btn-reorder-cards');
    const banner = document.getElementById('reorder-mode-banner');
    const doneBtn = document.getElementById('btn-reorder-done');
    const resetBtn = document.getElementById('btn-reorder-reset');
    if (!grid) return;

    const STORAGE_KEY = 'arribo_line_card_order_v2';
    const DEFAULT_ORDER = ['target', 'departures', 'map', 'schedule', 'telemetry', 'stops'];
    const LEFT_IDS = new Set(['target', 'departures', 'stops']);
    const RIGHT_IDS = new Set(['map', 'schedule', 'telemetry']);

    const loadOrder = () => {
      try {
        const raw = JSON.parse(localStorage.getItem(STORAGE_KEY) || 'null');
        if (Array.isArray(raw) && raw.length === DEFAULT_ORDER.length && DEFAULT_ORDER.every(id => raw.includes(id))) {
          return raw;
        }
      } catch {}
      return [...DEFAULT_ORDER];
    };

    let order = loadOrder();
    const cards = Array.from(grid.querySelectorAll('[data-workspace-card]'));
    const cardMap = new Map(cards.map(c => [c.getAttribute('data-workspace-card'), c]));
    const leftPanel = grid.querySelector('.line-workspace-panel');
    const rightPanel = grid.querySelector('.line-workspace-map');
    const mobileMq = typeof window.matchMedia === 'function' ? window.matchMedia('(max-width: 1080px)') : null;

    const isSingleCol = () => Boolean(
      typeof window.matchMedia === 'function' ? window.matchMedia('(max-width: 1080px)').matches : mobileMq?.matches
    );

    const isCardVisible = (id) => {
      const el = cardMap.get(id);
      if (!el || el.hidden) return false;
      const st = window.getComputedStyle(el);
      return st.display !== 'none' && st.visibility !== 'hidden';
    };

    const getGroupFor = (id) => {
      const singleCol = isSingleCol();
      const pool = singleCol ? order : order.filter(x => (LEFT_IDS.has(id) ? LEFT_IDS.has(x) : RIGHT_IDS.has(x)));
      return pool.filter(isCardVisible);
    };

    const moveCard = (parent, card, refNode) => {
      if (typeof parent.moveBefore === 'function') {
        try {
          parent.moveBefore(card, refNode);
          return;
        } catch {}
      }
      parent.insertBefore(card, refNode);
    };

    const syncParentOrder = (parent, orderedIds) => {
      if (!parent) return;
      let cursorIdx = 0;
      for (const id of orderedIds) {
        const card = cardMap.get(id);
        if (!card) continue;
        const currentAtCursor = parent.children?.[cursorIdx] || null;
        if (card.parentNode === parent && currentAtCursor === card) {
          cursorIdx += 1;
          continue;
        }
        moveCard(parent, card, currentAtCursor);
        cursorIdx += 1;
      }
    };

    const applyOrder = () => {
      const singleCol = isSingleCol();
      if (singleCol || !leftPanel || !rightPanel) {
        syncParentOrder(grid, order);
      } else {
        syncParentOrder(leftPanel, order.filter(id => LEFT_IDS.has(id)));
        syncParentOrder(rightPanel, order.filter(id => RIGHT_IDS.has(id)));
      }
      cards.forEach(card => {
        const id = card.getAttribute('data-workspace-card');
        if (card.style) card.style.order = '';
        const idx = order.indexOf(id);
        if (idx >= 0) {
          const group = getGroupFor(id);
          const gIdx = group.indexOf(id);
          const upBtn = card.querySelector('[data-reorder-dir="up"]');
          const downBtn = card.querySelector('[data-reorder-dir="down"]');
          if (upBtn) upBtn.disabled = gIdx <= 0;
          if (downBtn) downBtn.disabled = gIdx < 0 || gIdx >= group.length - 1;
        }
      });
      this.mapController?.invalidateSize();
    };

    const saveOrder = () => {
      try { localStorage.setItem(STORAGE_KEY, JSON.stringify(order)); } catch {}
    };

    const announce = (msg) => {
      window.TransitUtils?.announceStatus?.(msg, 'polite');
    };

    const resetOrder = () => {
      order = [...DEFAULT_ORDER];
      saveOrder();
      applyOrder();
      announce(window.TransitUtils.t('line.reorderResetDone'));
    };

    const labelFor = (id) => {
      const el = cardMap.get(id);
      const heading = el?.querySelector('h2, h3, strong')?.textContent?.replace(/\s+/g, ' ').trim();
      return heading || id;
    };

    const syncReorderI18n = () => {
      const active = grid.classList.contains('is-reordering');
      if (toggleBtn) {
        const label = toggleBtn.querySelector('span');
        if (label) label.textContent = window.TransitUtils.t(active ? 'line.reorderDone' : 'line.reorderBtn');
      }
      cards.forEach(c => {
        const id = c.getAttribute('data-workspace-card');
        const cardLabel = labelFor(id);
        const lbl = c.querySelector('.card-reorder-label');
        if (lbl) lbl.textContent = cardLabel;
        const upLabel = window.TransitUtils.t('line.moveUpCard', { card: cardLabel });
        const downLabel = window.TransitUtils.t('line.moveDownCard', { card: cardLabel });
        const resetLabel = window.TransitUtils.t('line.reorderResetCard', { card: cardLabel });
        const upBtn = c.querySelector('[data-reorder-dir="up"]');
        if (upBtn) {
          upBtn.setAttribute('title', upLabel);
          upBtn.setAttribute('aria-label', upLabel);
        }
        const downBtn = c.querySelector('[data-reorder-dir="down"]');
        if (downBtn) {
          downBtn.setAttribute('title', downLabel);
          downBtn.setAttribute('aria-label', downLabel);
        }
        const cardResetBtn = c.querySelector('[data-reorder-dir="reset"]');
        if (cardResetBtn) {
          cardResetBtn.setAttribute('title', resetLabel);
          cardResetBtn.setAttribute('aria-label', resetLabel);
        }
      });
    };

    const focusDoneOrFirstCardBtn = () => {
      if (doneBtn && !doneBtn.hidden && !doneBtn.disabled && typeof doneBtn.focus === 'function') {
        doneBtn.focus();
        return;
      }
      const firstEnabled = Array.from(grid.querySelectorAll('.card-reorder-btn')).find(btn => {
        if (btn.disabled) return false;
        const cardEl = btn.closest?.('[data-workspace-card]');
        const cid = cardEl?.getAttribute?.('data-workspace-card');
        return cid ? isCardVisible(cid) : true;
      });
      firstEnabled?.focus?.();
    };

    const setWorkspaceReordering = (active) => {
      const wasActive = grid.classList.contains('is-reordering');
      const isActive = Boolean(active);
      const settingsMenu = document.getElementById('header-settings-menu');
      const settingsBtn = document.getElementById('btn-header-settings');
      const reorderBars = Array.from(grid.querySelectorAll?.('.card-reorder-bar') || []);
      const activeEl = document.activeElement;
      const focusInReorderUi = Boolean(
        !isActive && activeEl && (
          (banner && banner.contains?.(activeEl)) ||
          (toggleBtn && (activeEl === toggleBtn || toggleBtn.contains?.(activeEl))) ||
          activeEl.closest?.('.card-reorder-bar')
        )
      );
      const focusContainer = isActive
        ? settingsMenu
        : [banner, toggleBtn, ...reorderBars].filter(Boolean);
      const fallbackTarget = isActive
        ? () => doneBtn || document.getElementById('btn-reorder-done')
        : () => settingsBtn || document.getElementById('btn-header-settings');
      const mutate = () => {
        grid.classList.toggle('is-reordering', isActive);
        if (toggleBtn) {
          toggleBtn.classList.toggle('active', isActive);
          toggleBtn.setAttribute('aria-pressed', isActive ? 'true' : 'false');
        }
        if (banner) {
          banner.hidden = !isActive;
        }
        reorderBars.forEach(bar => {
          bar.hidden = !isActive;
        });
        syncReorderI18n();
        if (isActive) {
          if (settingsMenu) settingsMenu.hidden = true;
          settingsBtn?.setAttribute?.('aria-expanded', 'false');
          applyOrder();
        }
      };
      const mfm = window.TransitUtils?.ModalFocusManager;
      if (typeof mfm?.preserveFocus === 'function') {
        mfm.preserveFocus(focusContainer, mutate, fallbackTarget);
      } else {
        mutate();
        if (!isActive && wasActive && focusInReorderUi) {
          (settingsBtn || document.getElementById('btn-header-settings'))?.focus?.();
        }
      }
      if (isActive) {
        focusDoneOrFirstCardBtn();
        if (!wasActive) {
          announce(window.TransitUtils.t('line.reorderEntered'));
        }
      } else if (wasActive) {
        announce(window.TransitUtils.t('line.reorderExited'));
      }
    };

    this._syncWorkspaceReorderI18n = syncReorderI18n;
    this._setWorkspaceReordering = setWorkspaceReordering;

    cards.forEach(card => {
      const id = card.getAttribute('data-workspace-card');
      if (!id || card.querySelector('.card-reorder-bar')) return;
      const cardLabel = labelFor(id);
      const upLabel = window.TransitUtils.t('line.moveUpCard', { card: cardLabel });
      const downLabel = window.TransitUtils.t('line.moveDownCard', { card: cardLabel });
      const resetLabel = window.TransitUtils.t('line.reorderResetCard', { card: cardLabel });
      const bar = document.createElement('div');
      bar.className = 'card-reorder-bar';
      bar.hidden = !grid.classList.contains('is-reordering');
      bar.innerHTML = `
        <span class="card-reorder-label">${this.esc(cardLabel)}</span>
        <div class="card-reorder-btns">
          <button type="button" class="card-reorder-btn" data-reorder-dir="up" title="${this.esc(upLabel)}" aria-label="${this.esc(upLabel)}">↑</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="down" title="${this.esc(downLabel)}" aria-label="${this.esc(downLabel)}">↓</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="reset" title="${this.esc(resetLabel)}" aria-label="${this.esc(resetLabel)}">↺</button>
        </div>
      `;
      bar.addEventListener('click', (e) => {
        const btn = e.target.closest('[data-reorder-dir]');
        if (!btn) return;
        const dir = btn.getAttribute('data-reorder-dir');
        if (dir === 'reset') {
          resetOrder();
          if (!btn.disabled && typeof btn.focus === 'function') {
            btn.focus();
          } else {
            focusDoneOrFirstCardBtn();
          }
          return;
        }
        const group = getGroupFor(id);
        const gIdx = group.indexOf(id);
        const neighborId = dir === 'up' ? group[gIdx - 1] : (dir === 'down' ? group[gIdx + 1] : null);
        if (!neighborId) return;
        const a = order.indexOf(id);
        const b = order.indexOf(neighborId);
        if (a < 0 || b < 0) return;
        [order[a], order[b]] = [order[b], order[a]];
        saveOrder();
        applyOrder();
        if (!btn.disabled && typeof btn.focus === 'function') {
          btn.focus();
        } else {
          const oppositeDir = dir === 'up' ? 'down' : 'up';
          const oppositeBtn = bar.querySelector(`[data-reorder-dir="${oppositeDir}"]`);
          if (oppositeBtn && !oppositeBtn.disabled && typeof oppositeBtn.focus === 'function') {
            oppositeBtn.focus();
          } else {
            focusDoneOrFirstCardBtn();
          }
        }
        const nextGroup = getGroupFor(id);
        const newPos = nextGroup.indexOf(id) + 1;
        if (newPos > 0) {
          announce(window.TransitUtils.t('line.reorderMoved', { card: labelFor(id), pos: newPos, total: nextGroup.length }));
        }
      });
      card.prepend(bar);
    });

    if (toggleBtn) {
      toggleBtn.addEventListener('click', () => {
        setWorkspaceReordering(!grid.classList.contains('is-reordering'));
      });
    }

    if (doneBtn) {
      doneBtn.addEventListener('click', () => {
        setWorkspaceReordering(false);
      });
    }

    if (resetBtn) {
      resetBtn.addEventListener('click', () => {
        resetOrder();
      });
    }

    document.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      if (!grid.classList.contains('is-reordering')) return;
      const settingsMenu = document.getElementById('header-settings-menu');
      if (settingsMenu && !settingsMenu.hidden) return;
      if (window.TransitUtils?.ModalFocusManager?.isOpen?.() || document.querySelector?.('.modal-backdrop.active')) return;
      e.preventDefault();
      setWorkspaceReordering(false);
    });

    if (banner) {
      banner.hidden = !grid.classList.contains('is-reordering');
    }

    const handleViewportChange = () => {
      applyOrder();
    };
    if (mobileMq?.addEventListener) {
      mobileMq.addEventListener('change', handleViewportChange);
    } else if (mobileMq?.addListener) {
      mobileMq.addListener(handleViewportChange);
    }

    window.addEventListener('resize', () => {
      if (grid.classList.contains('is-reordering')) applyOrder();
    });

    applyOrder();
  },

  setupDisruptionsModal() {
    const openBtn = document.getElementById('btn-open-incidents');
    const backdrop = document.getElementById('disruptions-modal-backdrop');
    const closeBtn = document.getElementById('disruptions-modal-close-btn');

    openBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openDisruptionsModal('');
    });

    closeBtn?.addEventListener('click', () => {
      this._closeModalBackdrop(backdrop);
    });

    backdrop?.addEventListener('click', (e) => {
      if (e.target === backdrop) {
        this._closeModalBackdrop(backdrop);
      }
    });
  }
  });
})();
