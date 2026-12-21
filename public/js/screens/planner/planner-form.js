/**
 * planner-form.js — endpoint inputs: autocomplete, map picking, GPS, validation.
 */

(() => {
  'use strict';
  Object.assign(globalThis.PlannerPageApp.prototype, {
  setupAutocomplete(inputElem, dropdownElem) {
    if (!inputElem || !dropdownElem) return null;
    let debounceTimer = null;
    const searchReq = new window.TransitRequest();

    const selectItem = (item) => {
      if (!item || !item.dataset.stopName) return;

      const isStreet = item.dataset.type === 'street';
      if (isStreet) {
        inputElem.value = item.dataset.stopName;
        inputElem.dataset.lat = item.dataset.lat || '';
        inputElem.dataset.lon = item.dataset.lon || '';
        inputElem.dataset.stopId = item.dataset.nearestId || '';
        delete inputElem.dataset.direction;
      } else {
        inputElem.value = item.dataset.direction
          ? `${item.dataset.stopName} (${item.dataset.direction})`
          : item.dataset.stopName;
        inputElem.dataset.stopId = item.dataset.stopId || '';
        if (item.dataset.lat && item.dataset.lon) {
          inputElem.dataset.lat = item.dataset.lat;
          inputElem.dataset.lon = item.dataset.lon;
        } else {
          delete inputElem.dataset.lat;
          delete inputElem.dataset.lon;
        }
        if (item.dataset.direction) {
          inputElem.dataset.direction = item.dataset.direction;
        }
      }
    };

    const combobox = window.TransitUtils?.attachCombobox({
      input: inputElem,
      listbox: dropdownElem,
      optionSelector: '.planner-dropdown-item[data-stop-name]',
      activeClass: 'is-active',
      useDisplayToggle: true,
      selectFirstOnEnter: false,
      onSelect: selectItem,
      onOpen: () => this.positionAutocompleteDropdown(inputElem, dropdownElem),
      onClose: () => this.resetAutocompleteDropdown(dropdownElem)
    });

    const closeDropdown = (clearStatus = false) => {
      if (combobox) combobox.close({ clearStatus });
      else dropdownElem.style.display = 'none';
      this.resetAutocompleteDropdown(dropdownElem);
    };

    const isDropdownOpen = () => (combobox && typeof combobox.isOpen === 'function'
      ? combobox.isOpen()
      : dropdownElem.style.display === 'block');

    const expandFromPeekIfNeeded = () => {
      if (window.innerWidth <= 768 && this.currentSheetState === 'peek' && typeof this.setSheetState === 'function') {
        this.setSheetState('split');
      }
    };

    if (!Array.isArray(this._autocompleteControllers)) {
      this._autocompleteControllers = [];
    }
    this._autocompleteControllers.push({ inputElem, dropdownElem, combobox, closeDropdown });

    inputElem.addEventListener('focus', () => {
      expandFromPeekIfNeeded();
      if (isDropdownOpen()) {
        this.positionAutocompleteDropdown(inputElem, dropdownElem);
      }
    });

    const handleViewportShift = () => {
      if (!isDropdownOpen()) return;
      if (window.innerWidth > 768) {
        this.resetAutocompleteDropdown(dropdownElem);
        return;
      }
      const searchBox = document.getElementById('plan-search-box');
      const anchor = (typeof inputElem.closest === 'function' ? inputElem.closest('.planner-input-wrapper') : null) || inputElem;
      if (searchBox && typeof searchBox.getBoundingClientRect === 'function' && typeof anchor.getBoundingClientRect === 'function') {
        const sbRect = searchBox.getBoundingClientRect();
        const aRect = anchor.getBoundingClientRect();
        if (aRect.bottom <= sbRect.top || aRect.top >= sbRect.bottom) {
          closeDropdown(false);
          return;
        }
      }
      this.positionAutocompleteDropdown(inputElem, dropdownElem);
    };

    const searchBox = document.getElementById('plan-search-box');
    if (searchBox && typeof searchBox.addEventListener === 'function') {
      searchBox.addEventListener('scroll', handleViewportShift, { passive: true });
    }
    if (typeof window.addEventListener === 'function') {
      window.addEventListener('resize', handleViewportShift, { passive: true });
    }
    if (window.visualViewport && typeof window.visualViewport.addEventListener === 'function') {
      window.visualViewport.addEventListener('resize', handleViewportShift, { passive: true });
      window.visualViewport.addEventListener('scroll', handleViewportShift, { passive: true });
    }

    inputElem.addEventListener('input', () => {
      expandFromPeekIfNeeded();
      clearTimeout(debounceTimer);
      searchReq.cancel();
      delete inputElem.dataset.stopId;
      delete inputElem.dataset.direction;
      delete inputElem.dataset.lat;
      delete inputElem.dataset.lon;
      const query = inputElem.value.trim();
      if (query.length < 2) {
        dropdownElem.innerHTML = '';
        closeDropdown(true);
        return;
      }

      debounceTimer = setTimeout(async () => {
        try {
          const data = await searchReq.json(`/api/search/stops?q=${encodeURIComponent(query)}`);
          if (inputElem.value.trim() !== query) return;
          const stops = Array.isArray(data.stops) ? data.stops.slice(0, 6) : [];
          const streets = Array.isArray(data.streets) ? data.streets.slice(0, 4) : [];

          if (stops.length === 0 && streets.length === 0) {
            const emptyMsg = this.t('plan.noStopsOrStreets');
            dropdownElem.innerHTML = `<div class="planner-dropdown-empty">${this.esc(emptyMsg)}</div>`;
            if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
            else dropdownElem.style.display = 'block';
            this.positionAutocompleteDropdown(inputElem, dropdownElem);
            return;
          }

          let html = '';

          // 1. Bus Stops
          if (stops.length > 0) {
            html += stops.map(s => `
              <div class="planner-dropdown-item" data-type="stop" data-stop-name="${this.esc(s.name)}" data-stop-id="${this.esc(s.id)}" data-direction="${this.esc(s.directionText || '')}" data-lat="${this.esc(s.lat ?? '')}" data-lon="${this.esc(s.lon ?? '')}">
                <div class="planner-item-main">
                  <div class="planner-item-title">
                    <span class="planner-item-dot planner-item-dot--stop" aria-hidden="true">•</span> <span>${this.esc(s.name)}</span>
                  </div>
                  ${s.directionText ? `
                    <div class="planner-dir-line">
                      <span aria-hidden="true">→</span> <span>${this.esc(s.directionText)}</span>
                    </div>
                  ` : ''}
                </div>
                <div class="planner-item-meta">
                  <span class="planner-item-code">#${this.esc(s.code || s.id)}</span>
                  <span class="planner-item-zone">${this.esc(s.zone || 'Mataró')}</span>
                </div>
              </div>
            `).join('');
          }

          // 2. Streets & Addresses
          if (streets.length > 0) {
            html += streets.map(st => `
              <div class="planner-dropdown-item" data-type="street" data-stop-name="${this.esc(st.name)}" data-lat="${Number(st.lat) || ''}" data-lon="${Number(st.lon) || ''}" data-nearest-id="${this.esc(st.nearestStop?.id || '')}">
                <div class="planner-item-main">
                  <div class="planner-item-title">
                    <span class="planner-item-dot planner-item-dot--street" aria-hidden="true">•</span> <span>${this.esc(st.name)}</span>
                  </div>
                  <div class="planner-item-sub">
                    ${this.esc(st.subtitle || this.t('plan.streetInCity', { city: st.cityName || 'Mataró' }))}
                  </div>
                </div>
                <div class="planner-item-meta">
                  <span class="planner-item-badge planner-item-badge--street">${this.esc(this.t('plan.streetBadge'))}</span>
                </div>
              </div>
            `).join('');
          }

          dropdownElem.innerHTML = html;
          if (combobox) combobox.open({ announce: true });
          else dropdownElem.style.display = 'block';
          this.positionAutocompleteDropdown(inputElem, dropdownElem);
        } catch (err) {
          if (err.name !== 'AbortError') closeDropdown();
        }
      }, 180);
    });

    return combobox;
  },

  setMapPickMode(target) {
    this.mapPickMode = target || null;
    const originBtn = document.getElementById('btn-page-planner-pick-origin');
    const destBtn = document.getElementById('btn-page-planner-pick-dest');
    const mapEl = document.getElementById('plan-map');
    const banner = document.getElementById('plan-map-pick-banner');
    const dot = document.getElementById('plan-map-pick-dot');
    const text = document.getElementById('plan-map-pick-text');
    const locBadge = document.getElementById('user-location-badge');

    if (originBtn) {
      originBtn.classList.toggle('is-picking', this.mapPickMode === 'origin');
      originBtn.setAttribute('aria-pressed', this.mapPickMode === 'origin' ? 'true' : 'false');
    }
    if (destBtn) {
      destBtn.classList.toggle('is-picking', this.mapPickMode === 'dest');
      destBtn.setAttribute('aria-pressed', this.mapPickMode === 'dest' ? 'true' : 'false');
    }
    if (mapEl) {
      mapEl.classList.toggle('is-map-picking', Boolean(this.mapPickMode));
    }
    if (banner) {
      banner.hidden = !this.mapPickMode;
    }
    if (dot) {
      dot.classList.toggle('is-dest', this.mapPickMode === 'dest');
    }
    if (text && this.mapPickMode) {
      text.textContent = this.t(this.mapPickMode === 'dest' ? 'plan.pickDestBanner' : 'plan.pickOriginBanner');
    }
    if (this.mapPickMode) {
      if (locBadge && locBadge.style.display !== 'none') {
        this._restoreLocBadgeAfterPick = true;
        locBadge.style.display = 'none';
        locBadge.setAttribute('aria-hidden', 'true');
      }
      if (window.innerWidth <= 768) {
        this.setSheetState('peek');
      }
    } else {
      let dismissed = false;
      try {
        dismissed = typeof sessionStorage !== 'undefined' && sessionStorage.getItem('arribo_loc_hint_dismissed') === '1';
      } catch {}
      if (!dismissed && locBadge && (this._restoreLocBadgeAfterPick || this.mapController?._lastLocHintState)) {
        locBadge.style.display = 'flex';
        locBadge.removeAttribute('aria-hidden');
      }
      this._restoreLocBadgeAfterPick = false;
    }
  },

  placePickMarker(target, lat, lon) {
    const map = this.mapController?.map;
    if (!map || typeof L === 'undefined') return;
    if (this.mapPickMarkers[target]) {
      try { map.removeLayer(this.mapPickMarkers[target]); } catch {}
    }
    const label = target === 'dest' ? 'B' : 'A';
    const icon = L.divIcon({
      className: '',
      html: `<div class="plan-pick-pin plan-pick-pin-${target}" aria-hidden="true">${label}</div>`,
      iconSize: [26, 26],
      iconAnchor: [13, 13],
    });
    this.mapPickMarkers[target] = L.marker([lat, lon], { icon, zIndexOffset: 600, interactive: false, keyboard: false }).addTo(map);
  },

  async handleMapPickClick(e) {
    if (!this.mapPickMode || !e?.latlng) return;
    const target = this.mapPickMode;
    const lat = Number(e.latlng.lat.toFixed(6));
    const lon = Number(e.latlng.lng.toFixed(6));
    const input = document.getElementById(target === 'dest' ? 'page-planner-dest' : 'page-planner-origin');
    if (!input) {
      this.setMapPickMode(null);
      return;
    }

    this.placePickMarker(target, lat, lon);
    input.dataset.lat = String(lat);
    input.dataset.lon = String(lon);
    delete input.dataset.stopId;
    delete input.dataset.direction;
    input.value = `${lat.toFixed(4)}, ${lon.toFixed(4)}`;
    this.clearFieldError(
      target === 'dest' ? 'page-planner-dest' : 'page-planner-origin',
      target === 'dest' ? 'page-planner-dest-error' : 'page-planner-origin-error'
    );

    this.setMapPickMode(null);
    if (window.innerWidth <= 768) {
      this.setSheetState('split');
    }

    try {
      if (!this._mapPickNearbyReq) this._mapPickNearbyReq = new window.TransitRequest();
      const data = await this._mapPickNearbyReq.json(`/api/stops/nearby?lat=${lat}&lon=${lon}&radius=150&departures=false&limit=1`);
      if (input.dataset.lat === String(lat) && input.dataset.lon === String(lon)) {
        const stops = data.data?.stops || data.stops || [];
        if (Array.isArray(stops) && stops.length > 0 && stops[0].name) {
          input.value = stops[0].name;
          if (stops[0].id && (Number(stops[0].distanceMeters) || 0) <= 60) {
            input.dataset.stopId = stops[0].id;
          }
        }
      }
    } catch {}

    const originInput = document.getElementById('page-planner-origin');
    const destInput = document.getElementById('page-planner-dest');
    if (originInput?.value.trim() && destInput?.value.trim()) {
      this.runSearch();
    }
  },

  clearPickMarkers() {
    const map = this.mapController?.map;
    if (!map) return;
    for (const key of ['origin', 'dest']) {
      if (this.mapPickMarkers[key]) {
        try { map.removeLayer(this.mapPickMarkers[key]); } catch {}
        this.mapPickMarkers[key] = null;
      }
    }
  },

  showGeoFieldError(message) {
    this.setFieldError('page-planner-origin', 'page-planner-origin-error', message);
    window.TransitUtils?.announceStatus?.(message, 'assertive');
    const originInput = document.getElementById('page-planner-origin');
    if (originInput && typeof originInput.focus === 'function') {
      originInput.focus();
    }
  },

  handleGpsLocation() {
    if (!navigator.geolocation) {
      this.showGeoFieldError(this.t('plan.geoUnavailable'));
      return;
    }

    const gpsBtn = document.getElementById('btn-page-planner-gps');
    if (gpsBtn?.disabled) return;
    const originalHtml = gpsBtn ? gpsBtn.innerHTML : '';
    const originalAriaLabel = gpsBtn ? gpsBtn.getAttribute('aria-label') : null;
    const loadingLabel = window.ArriboI18n?.t('plan.gpsLoading') || 'Localitzant...';
    if (gpsBtn) {
      gpsBtn.disabled = true;
      gpsBtn.setAttribute('aria-busy', 'true');
      gpsBtn.setAttribute('aria-label', loadingLabel);
      gpsBtn.innerHTML = `<span aria-hidden="true">⏳...</span>`;
    }
    const restoreBtn = () => {
      if (gpsBtn) {
        gpsBtn.disabled = false;
        gpsBtn.innerHTML = originalHtml;
        gpsBtn.removeAttribute('aria-busy');
        if (originalAriaLabel === null) gpsBtn.removeAttribute('aria-label');
        else gpsBtn.setAttribute('aria-label', originalAriaLabel);
      }
    };

    navigator.geolocation.getCurrentPosition(
      async (pos) => {
        try {
          const lat = pos.coords.latitude;
          const lon = pos.coords.longitude;
          const originInput = document.getElementById('page-planner-origin');
          if (originInput) {
            originInput.dataset.lat = String(lat);
            originInput.dataset.lon = String(lon);
          }
          const prevOriginVal = originInput ? originInput.value : '';
          if (!this._gpsReq) this._gpsReq = new window.TransitRequest();
          const data = await this._gpsReq.json(`/api/stops/nearby?lat=${lat}&lon=${lon}&departures=false&limit=1`);
          const stops = data.data?.stops || data.stops || [];
          if (Array.isArray(stops) && stops.length > 0) {
            const nearest = stops[0];
            if (originInput && originInput.value === prevOriginVal) {
              originInput.value = nearest.name;
              originInput.dataset.stopId = nearest.id;
              this.clearFieldError('page-planner-origin', 'page-planner-origin-error');
            }
          }
        } catch {}
        restoreBtn();
      },
      (err) => {
        const key = err?.code === 1
          ? 'plan.geoDenied'
          : err?.code === 3
            ? 'plan.geoTimeout'
            : 'plan.geoError';
        this.showGeoFieldError(this.t(key));
        restoreBtn();
      },
      { timeout: 8000, enableHighAccuracy: true }
    );
  },

  setFieldError(inputId, errorId, message) {
    const input = document.getElementById(inputId);
    const errorEl = document.getElementById(errorId);
    if (input) {
      input.setAttribute('aria-invalid', 'true');
      const existing = (input.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean);
      if (!existing.includes(errorId)) {
        existing.push(errorId);
        input.setAttribute('aria-describedby', existing.join(' '));
      }
    }
    if (errorEl) {
      errorEl.textContent = message;
      errorEl.hidden = false;
    }
  },

  clearFieldError(inputId, errorId) {
    const input = document.getElementById(inputId);
    const errorEl = document.getElementById(errorId);
    if (input) {
      input.removeAttribute('aria-invalid');
      const remaining = (input.getAttribute('aria-describedby') || '')
        .split(/\s+/)
        .filter((token) => token && token !== errorId);
      if (remaining.length > 0) {
        input.setAttribute('aria-describedby', remaining.join(' '));
      } else {
        input.removeAttribute('aria-describedby');
      }
    }
    if (errorEl) {
      errorEl.textContent = '';
      errorEl.hidden = true;
    }
  },

  validateEndpoints() {
    const originEl = document.getElementById('page-planner-origin');
    const destEl = document.getElementById('page-planner-dest');
    const originVal = originEl?.value.trim() || '';
    const destVal = destEl?.value.trim() || '';

    const missingOrigin = !originVal;
    const missingDest = !destVal;

    if (missingOrigin) {
      this.setFieldError('page-planner-origin', 'page-planner-origin-error', this.t('plan.originRequired'));
    } else {
      this.clearFieldError('page-planner-origin', 'page-planner-origin-error');
    }

    if (missingDest) {
      this.setFieldError('page-planner-dest', 'page-planner-dest-error', this.t('plan.destRequired'));
    } else {
      this.clearFieldError('page-planner-dest', 'page-planner-dest-error');
    }

    if (missingOrigin || missingDest) {
      const announcement = (missingOrigin && missingDest)
        ? this.t('plan.enterBothStops')
        : missingOrigin
          ? this.t('plan.originRequired')
          : this.t('plan.destRequired');
      window.TransitUtils?.announceStatus?.(announcement, 'assertive');
      return false;
    }
    return true;
  },

  _buildCurrentPlanUrl(selectIdx) {
    const o = document.getElementById('page-planner-origin'), d = document.getElementById('page-planner-dest');
    const idx = Number.isInteger(selectIdx) && selectIdx >= 0 ? selectIdx : (this.activeItineraryIndex || 0);
    const state = {
      from: o?.value?.trim() || '', to: d?.value?.trim() || '', fromId: o?.dataset?.stopId || '', toId: d?.dataset?.stopId || '',
      fromLat: o?.dataset?.lat, fromLon: o?.dataset?.lon, toLat: d?.dataset?.lat, toLon: d?.dataset?.lon,
      preference: this.selectedPreference || 'fastest', timeMode: this.timeMode || 'now',
      departureTime: document.getElementById('plan-time-val')?.value || '', departureDate: document.getElementById('plan-date-val')?.value || '', itin: idx
    };
    const base = window.location.pathname || '/plan';
    if (typeof window.TransitUtils?.buildPlanUrl === 'function') return window.TransitUtils.buildPlanUrl(base, state);
    const parts = [state.from && `from=${encodeURIComponent(state.from)}`, state.to && `to=${encodeURIComponent(state.to)}`, idx > 0 && `itin=${idx}`].filter(Boolean);
    return parts.length ? `${base}?${parts.join('&')}` : base;
  },

  shareCurrentPlan(btn = null) {
    const fromVal = document.getElementById('page-planner-origin')?.value?.trim() || this.t('plan.originFallback');
    const toVal = document.getElementById('page-planner-dest')?.value?.trim() || this.t('plan.destFallback');
    const mins = this.currentItineraries?.[this.activeItineraryIndex || 0]?.totalDurationMins ?? '?';
    const origin = window.location.origin || `${window.location.protocol}//${window.location.host}`;
    const fullUrl = `${origin}${this._buildCurrentPlanUrl(this.activeItineraryIndex || 0)}`;
    const summary = this.t('plan.shareText', { from: fromVal, to: toVal, mins });
    return window.TransitUtils?.shareContent?.({
      title: `Arribo! — ${fromVal} → ${toVal}`, text: summary, url: fullUrl, clipboardText: `${summary} ${fullUrl}`,
      button: btn, sharedMessage: this.t('plan.shareDone'), copiedMessage: this.t('plan.shareCopied')
    });
  }
  });
})();
