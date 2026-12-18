(function (global) {
  'use strict';

  Object.assign((global.TransitStopFeatures = global.TransitStopFeatures || {}), {
    handleNearbyStopsRequest() {
      this.openZonePicker();
    },

    formatZoneRadius(meters) {
      const m = Math.round(Number(meters) || 800);
      return m >= 1000 ? `${(m / 1000).toFixed(m % 1000 === 0 ? 0 : 1)} km` : `${m} m`;
    },

    openZonePicker() {
      const modal = document.getElementById('zone-picker-modal-backdrop');
      if (!modal) return;
      const initialFocus = document.getElementById('zone-address-input') || modal.querySelector('.modal-close-btn, button, input');
      if (global.TransitUtils?.ModalFocusManager) {
        global.TransitUtils.ModalFocusManager.open(modal, {
          initialFocus,
          onClose: () => this.closeZonePicker()
        });
      } else {
        modal.classList.add('active');
      }

      const defaultLat = this.activeNearbyZone?.lat ?? 41.5396;
      const defaultLon = this.activeNearbyZone?.lon ?? 2.4445;
      const defaultRadius = this.activeNearbyZone?.radius ?? 800;
      const defaultLabel = this.activeNearbyZone?.baseLabel || 'Mataró';

      this._zonePickerState = { lat: defaultLat, lon: defaultLon, radius: defaultRadius, label: defaultLabel };

      const slider = document.getElementById('zone-radius-slider');
      const valEl = document.getElementById('zone-radius-value');
      const pillsWrap = document.getElementById('zone-radius-pills');
      const cityWrap = document.getElementById('zone-city-chips');
      const applyBtn = document.getElementById('btn-zone-picker-apply');
      const gpsBtn = document.getElementById('btn-zone-picker-gps');
      const addrInput = document.getElementById('zone-address-input');
      const addrClear = document.getElementById('btn-zone-address-clear');
      const addrDropdown = document.getElementById('zone-address-dropdown');

      const closeAddrDropdown = () => {
        this._zoneAddrCombo?.close({ clearStatus: true });
        if (addrDropdown) {
          addrDropdown.innerHTML = '';
          addrDropdown.classList.remove('open');
        }
      };

      const syncRadiusUI = (r) => {
        this._zonePickerState.radius = r;
        if (slider) slider.value = String(r);
        if (valEl) valEl.textContent = global.TransitStopFeatures.formatZoneRadius(r);
        pillsWrap?.querySelectorAll('.zone-radius-pill').forEach(btn => {
          btn.classList.toggle('active', Number(btn.getAttribute('data-radius')) === r);
        });
        if (this._zoneCircle) this._zoneCircle.setRadius(r);
      };

      const setCenter = (lat, lon, label, pan = true) => {
        this._zonePickerState.lat = lat;
        this._zonePickerState.lon = lon;
        if (label !== undefined) this._zonePickerState.label = label;
        if (this._zoneMarker) this._zoneMarker.setLatLng([lat, lon]);
        if (this._zoneCircle) this._zoneCircle.setLatLng([lat, lon]);
        if (pan && this._zoneMap) {
          const zoom = this._zonePickerState.radius >= 3000 ? 12 : (this._zonePickerState.radius >= 1500 ? 13 : 14);
          this._zoneMap.setView([lat, lon], Math.max(this._zoneMap.getZoom(), zoom), { animate: !global.TransitUtils?.prefersReducedMotion?.() });
        }
        global.TransitStopFeatures.scheduleZonePreview.call(this);
      };

      // Bind controls once
      if (!this._zonePickerBound) {
        this._zonePickerBound = true;
        slider?.addEventListener('input', () => {
          const r = Number(slider.value) || 800;
          syncRadiusUI(r);
          global.TransitStopFeatures.scheduleZonePreview.call(this);
        });
        pillsWrap?.addEventListener('click', (e) => {
          const pill = e.target.closest('.zone-radius-pill');
          if (!pill) return;
          const r = Number(pill.getAttribute('data-radius')) || 800;
          syncRadiusUI(r);
          if (this._zoneMap && this._zoneCircle) {
            this._zoneMap.fitBounds(this._zoneCircle.getBounds(), { padding: [24, 24], maxZoom: 15, animate: !global.TransitUtils?.prefersReducedMotion?.() });
          }
          global.TransitStopFeatures.scheduleZonePreview.call(this);
        });
        cityWrap?.addEventListener('click', (e) => {
          const chip = e.target.closest('.zone-city-chip');
          if (!chip || chip.id === 'btn-zone-picker-gps') return;
          const lat = parseFloat(chip.getAttribute('data-lat'));
          const lon = parseFloat(chip.getAttribute('data-lon'));
          const name = chip.getAttribute('data-name') || '';
          if (Number.isFinite(lat) && Number.isFinite(lon)) {
            cityWrap.querySelectorAll('.zone-city-chip').forEach(c => c.classList.toggle('active', c === chip));
            setCenter(lat, lon, name, true);
          }
        });
        gpsBtn?.addEventListener('click', () => {
          if (!navigator?.geolocation || window.isSecureContext === false) return;
          navigator.geolocation.getCurrentPosition(
            (pos) => {
              setCenter(pos.coords.latitude, pos.coords.longitude, global.TransitUtils.t('stopFeat.yourGps', null, 'GPS 📍'), true);
            },
            () => {},
            { timeout: 5000, maximumAge: 60000, enableHighAccuracy: false }
          );
        });
        applyBtn?.addEventListener('click', () => {
          const st = this._zonePickerState;
          if (!st) return;
          const base = st.label || global.TransitUtils.t('zones.customArea', null, 'Zona seleccionada');
          closeAddrDropdown();
          this.closeZonePicker();
          this.loadNearbyStops(st.lat, st.lon, base, st.radius);
        });

        const selectGeocodeHit = (hit) => {
          if (!hit || !Number.isFinite(hit.lat) || !Number.isFinite(hit.lon)) return;
          clearTimeout(this._zoneAddrTimer);
          cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
          if (addrInput) addrInput.value = hit.name;
          if (addrClear) addrClear.style.display = hit.name ? 'inline-flex' : 'none';
          closeAddrDropdown();
          setCenter(hit.lat, hit.lon, hit.name, true);
        };

        this._zoneAddrCombo = (addrInput && addrDropdown && global.TransitUtils?.attachCombobox)
          ? global.TransitUtils.attachCombobox({
              input: addrInput,
              listbox: addrDropdown,
              optionSelector: '.zone-address-item',
              activeClass: 'is-active',
              openClass: 'open',
              useDisplayToggle: false,
              selectFirstOnEnter: true,
              onSelect: (optionEl) => {
                const idx = Number(optionEl.getAttribute('data-geo-idx'));
                const hit = this._zoneLastHits?.[idx];
                if (hit) selectGeocodeHit(hit);
              }
            })
          : null;

        const runAddressSearch = async (query, autoPickFirst = false) => {
          const q = String(query || '').trim();
          if (q.length < 2) {
            closeAddrDropdown();
            return;
          }
          if (addrDropdown && !autoPickFirst) {
            addrDropdown.innerHTML = `<div class="zone-address-empty">${this.esc(global.TransitUtils.t('zones.addressSearching', null, 'Cercant adreces...'))}</div>`;
            if (this._zoneAddrCombo) this._zoneAddrCombo.open({ announce: false });
            else addrDropdown.classList.add('open');
          }
          this._zoneGeoReq ||= new window.TransitRequest();
          try {
            const res = await this._zoneGeoReq.json(`/api/geocode?q=${encodeURIComponent(q)}`);
            const hits = Array.isArray(res?.results) ? res.results : [];
            this._zoneLastHits = hits;
            if (autoPickFirst && hits.length > 0) {
              selectGeocodeHit(hits[0]);
              return;
            }
            if (!addrDropdown) return;
            if (hits.length === 0) {
              const emptyMsg = global.TransitUtils.t('zones.addressEmpty', null, 'No s\'han trobat adreces a Catalunya');
              addrDropdown.innerHTML = `<div class="zone-address-empty">${this.esc(emptyMsg)}</div>`;
              if (this._zoneAddrCombo) this._zoneAddrCombo.open({ announce: true, emptyMessage: emptyMsg });
              else addrDropdown.classList.add('open');
            } else {
              addrDropdown.innerHTML = hits.map((h, idx) => `
                <button type="button" class="zone-address-item" role="option" data-geo-idx="${idx}">
                  <span class="zone-address-item-icon" aria-hidden="true">${h.type === 'stop' ? '🚏' : '📍'}</span>
                  <span class="zone-address-item-text">
                    <span class="zone-address-item-main">${this.esc(h.name)}</span>
                    ${h.subtitle ? `<span class="zone-address-item-sub">${this.esc(h.subtitle)}</span>` : ''}
                  </span>
                </button>
              `).join('');
              if (this._zoneAddrCombo) this._zoneAddrCombo.open({ announce: true });
              else addrDropdown.classList.add('open');
            }
          } catch (err) {
            if (err?.name === 'AbortError') return;
            closeAddrDropdown();
          }
        };

        addrInput?.addEventListener('input', () => {
          const v = addrInput.value.trim();
          if (addrClear) addrClear.style.display = v ? 'inline-flex' : 'none';
          clearTimeout(this._zoneAddrTimer);
          if (v.length < 2) {
            closeAddrDropdown();
            return;
          }
          this._zoneAddrTimer = setTimeout(() => runAddressSearch(v, false), 320);
        });

        addrInput?.addEventListener('keydown', (e) => {
          if (e.key === 'Enter' && !e.defaultPrevented) {
            e.preventDefault();
            clearTimeout(this._zoneAddrTimer);
            const v = addrInput.value.trim();
            if (v.length >= 2) runAddressSearch(v, true);
          }
        });

        addrClear?.addEventListener('click', () => {
          if (addrInput) {
            addrInput.value = '';
            addrInput.focus();
          }
          addrClear.style.display = 'none';
          this._zoneLastHits = [];
          closeAddrDropdown();
        });
      }

      syncRadiusUI(defaultRadius);

      // Initialize or refresh the Leaflet map after modal becomes visible
      requestAnimationFrame(() => {
        const mapEl = document.getElementById('zone-picker-map');
        if (!mapEl || typeof L === 'undefined') return;
        const isDark = document.documentElement.getAttribute('data-theme') !== 'light';
        const tileUrl = window.TransitUtils.getTileLayerUrl(isDark ? 'dark' : 'light');

        if (!this._zoneMap) {
          this._zoneMap = L.map(mapEl, { zoomControl: true, attributionControl: false }).setView([defaultLat, defaultLon], 13);
          this._zoneTileLayer = L.tileLayer(tileUrl, { subdomains: 'abcd', maxZoom: 19 }).addTo(this._zoneMap);
          this._zoneTileTheme = isDark ? 'dark' : 'light';
          this._zoneCircle = L.circle([defaultLat, defaultLon], {
            radius: defaultRadius,
            color: '#007a5a',
            weight: 2,
            fillColor: '#10b981',
            fillOpacity: 0.16
          }).addTo(this._zoneMap);
          this._zoneStopsLayer = L.layerGroup().addTo(this._zoneMap);
          this._zoneMarker = L.marker([defaultLat, defaultLon], { draggable: true }).addTo(this._zoneMap);
          this._zoneMarker.on('dragend', () => {
            const ll = this._zoneMarker.getLatLng();
            cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
            setCenter(ll.lat, ll.lng, global.TransitUtils.t('zones.customArea', null, 'Zona al mapa'), false);
          });
          this._zoneMap.on('click', (ev) => {
            cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
            setCenter(ev.latlng.lat, ev.latlng.lng, global.TransitUtils.t('zones.customArea', null, 'Zona al mapa'), false);
          });
        } else {
          if (this._zoneTileTheme !== (isDark ? 'dark' : 'light')) {
            this._zoneTileLayer.setUrl(tileUrl);
            this._zoneTileTheme = isDark ? 'dark' : 'light';
          }
          this._zoneMarker.setLatLng([defaultLat, defaultLon]);
          this._zoneCircle.setLatLng([defaultLat, defaultLon]).setRadius(defaultRadius);
          this._zoneMap.setView([defaultLat, defaultLon], defaultRadius >= 3000 ? 12 : 13, { animate: false });
        }
        const recenter = () => {
          if (!this._zoneMap) return;
          this._zoneMap.invalidateSize({ animate: false });
          if (this._zoneCircle) {
            this._zoneMap.fitBounds(this._zoneCircle.getBounds(), { padding: [28, 28], maxZoom: 15, animate: false });
          }
        };
        setTimeout(recenter, 60);
        setTimeout(recenter, 260);
        global.TransitStopFeatures.scheduleZonePreview.call(this);
      });
    },

    scheduleZonePreview() {
      clearTimeout(this._zonePreviewTimer);
      this._zonePreviewTimer = setTimeout(() => global.TransitStopFeatures.refreshZonePreview.call(this), 180);
    },

    async refreshZonePreview() {
      const st = this._zonePickerState;
      const pill = document.getElementById('zone-preview-pill');
      if (!st || !pill) return;
      const fmtRadius = global.TransitStopFeatures.formatZoneRadius;
      pill.textContent = global.TransitUtils.t('zones.previewLoading', null, 'Cercant parades a l\'àrea...');
      window.TransitUtils?.announceStatus?.(pill.textContent, 'polite');
      this._zonePreviewReq ||= new window.TransitRequest();
      try {
        const res = await this._zonePreviewReq.json(
          `/api/stops/nearby?lat=${st.lat.toFixed(5)}&lon=${st.lon.toFixed(5)}&radius=${Math.round(st.radius)}&limit=40&departures=false`
        );
        const stops = res?.stops || [];
        const lineSet = new Set();
        this._zoneStopsLayer?.clearLayers();
        for (const s of stops) {
          for (const l of (s.lines || [])) {
            lineSet.add(l.id || l.code || String(l));
          }
          if (this._zoneStopsLayer && Number.isFinite(Number(s.lat)) && Number.isFinite(Number(s.lon))) {
            const c = s.lines?.[0]?.color || '#10b981';
            L.circleMarker([Number(s.lat), Number(s.lon)], {
              radius: 5,
              color: '#ffffff',
              weight: 1.5,
              fillColor: c,
              fillOpacity: 0.95
            }).bindTooltip(`${window.TransitUtils?.esc ? window.TransitUtils.esc(s.name) : String(s.name)} (${window.TransitUtils?.esc ? window.TransitUtils.esc(s.distanceMeters) : Number(s.distanceMeters) || 0} m)`).addTo(this._zoneStopsLayer);
          }
        }
        if (stops.length === 0) {
          pill.textContent = global.TransitUtils.t('zones.previewEmpty', { r: fmtRadius(st.radius) }, `Cap parada dins de ${fmtRadius(st.radius)}`);
        } else {
          pill.textContent = global.TransitUtils.t(
            'zones.previewFound',
            { stops: stops.length, lines: lineSet.size, r: fmtRadius(st.radius) },
            `${stops.length} parades · ${lineSet.size} línies dins de ${fmtRadius(st.radius)}`
          );
        }
        window.TransitUtils?.announceStatus?.(pill.textContent, 'polite');
      } catch (err) {
        if (err?.name === 'AbortError') return;
        pill.textContent = global.TransitUtils.t('zones.previewError', null, 'No s\'han pogut carregar les parades');
        window.TransitUtils?.announceStatus?.(pill.textContent, 'polite');
      }
    },

    closeZonePicker() {
      clearTimeout(this._zoneAddrTimer);
      clearTimeout(this._zonePreviewTimer);
      this._zoneGeoReq?.cancel?.();
      this._zonePreviewReq?.cancel?.();
      this._zoneAddrCombo?.close({ clearStatus: true });
      const modal = document.getElementById('zone-picker-modal-backdrop');
      if (modal) {
        if (global.TransitUtils?.ModalFocusManager) {
          global.TransitUtils.ModalFocusManager.close(modal);
        } else {
          modal.classList.remove('active');
        }
      }
    }
  });
})(window);
