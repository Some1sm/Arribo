import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export const networkControlsMethods = {
  setupEventListeners() {
    this.setupPageVisibility();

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

    const timelineContainer = document.getElementById('corridor-timeline-container');
    if (timelineContainer) {
      timelineContainer.addEventListener('wheel', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (!track) return;
        if (e.deltaY !== 0 && Math.abs(e.deltaY) >= Math.abs(e.deltaX)) {
          e.preventDefault();
          track.scrollLeft += e.deltaY * 1.2;
        }
      }, { passive: false });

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

      timelineContainer.addEventListener('scroll', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (track) this.updateTimelineScrollButtons(track);
      }, { capture: true, passive: true });
    }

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

    document.addEventListener('click', (e) => {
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

      const dirBtn = e.target.closest('.btn-select-dir-view, .btn-timeline-select-dir, .btn-stops-card-pill, .btn-stops-dir-tab');
      if (dirBtn) {
        e.preventDefault();
        const dirId = dirBtn.getAttribute('data-dir-id');
        if (dirId && dirId !== this.activeDirection) {
          this.switchDirection(dirId);
        }
        return;
      }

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

    const stopsList = document.getElementById('stops-list-scroll');
    if (stopsList) {
      stopsList.addEventListener('click', (e) => {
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

    const schematicContainer = document.getElementById('stops-schematic-scroll');
    if (schematicContainer) {
      schematicContainer.addEventListener('click', (e) => {
        const shareBtn = e.target.closest('[data-share-bus]');
        if (shareBtn) {
          e.preventDefault();
          e.stopPropagation();
          const busId = shareBtn.getAttribute('data-share-bus');
          this.shareLiveBus(busId);
          return;
        }

        const busChip = e.target.closest('.schematic-bus-chip');
        if (busChip) {
          e.preventDefault();
          const vId = busChip.getAttribute('data-vehicle-id');
          const coords = TransitUtils.parseCoordPair(busChip.getAttribute('data-lat'), busChip.getAttribute('data-lon'));
          if (coords) {
            this.focusBusOnMap(vId, coords);
          }
          return;
        }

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

    document.getElementById('target-stop-select')?.addEventListener('change', (e) => {
      if (e.target.value) this.setTargetStop(e.target.value);
    });

    document.getElementById('btn-target-focus-map')?.addEventListener('click', (e) => {
      e.preventDefault();
      const stopObj = this.getCurrentTargetStop();

      const mapCard = document.getElementById('map-card');
      if (mapCard) {
        mapCard.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }

      if (stopObj && stopObj.lat && stopObj.lon) {
        this.mapController?.focusTargetStop(stopObj.lat, stopObj.lon, stopObj.id || stopObj.code);
      } else if (this.mapController) {
        this.mapController.invalidateSize();
      }
    });

    document.getElementById('btn-target-toggle-fav')?.addEventListener('click', (e) => {
      e.preventDefault();
      const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
      const stopObj = this.getCurrentTargetStop();
      const sId = stopObj?.id || stopObj?.code;
      const sName = stopObj?.name || document.getElementById('target-stop-title')?.textContent || t('stopFeat.stopFallback', { id: sId });
      if (sId) {
        this.toggleFavoriteStop(sId, sName, [this.activeLineId || 'L1']);
        this.updateTargetFavButton(sId);
      }
    });

    document.getElementById('btn-refresh')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.refreshAllData(false);
    });

    document.getElementById('btn-sound')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.toggleSound();
    });

    document.getElementById('btn-theme-toggle')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.toggleTheme();
    });

    document.getElementById('modal-close-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.closeStopModal();
    });

    document.getElementById('stop-modal-backdrop')?.addEventListener('click', (e) => {
      if (e.target.id === 'stop-modal-backdrop') {
        this.closeStopModal();
      }
    });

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
    this.setupPlannerEvents();
    this.setupTrafficEvents();
    this.setupProximityAlarmEvents();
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
};
