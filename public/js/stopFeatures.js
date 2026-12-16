(function (global) {
  'use strict';
  global.TransitStopFeatures = {
  loadFavoriteStops() {
    try {
      const raw = localStorage.getItem('arribo_mataro_fav_stops');
      const parsed = raw ? JSON.parse(raw) : [];
      return Array.isArray(parsed) ? parsed.filter(stop => stop && stop.id).slice(0, 100) : [];
    } catch {
      return [];
    }
  },

  saveFavoriteStops() {
    try {
      localStorage.setItem('arribo_mataro_fav_stops', JSON.stringify(this.favoriteStops));
    } catch {}
    this.updateHeaderFavoritesBadge();
    this.updateTargetFavButton?.();
  },

  isFavoriteStop(stopId) {
    if (!stopId) return false;
    const sId = String(stopId).trim();
    return this.favoriteStops.some(s => String(s.id).trim() === sId || String(s.code).trim() === sId);
  },

  toggleFavoriteStop(stopId, stopName = '', lines = []) {
    if (!stopId) return;
    const sId = String(stopId).trim();
    const idx = this.favoriteStops.findIndex(s => String(s.id).trim() === sId || String(s.code).trim() === sId);

    if (idx >= 0) {
      this.favoriteStops.splice(idx, 1);
    } else {
      this.favoriteStops.push({
        id: sId,
        code: sId,
        name: stopName || (global.ArriboI18n ? global.ArriboI18n.t('stopFeat.stopFallback', { id: sId }) : `Parada ${sId}`),
        lines: lines || [],
        addedAt: Date.now()
      });
    }

    this.saveFavoriteStops();
    this.renderLandingFavorites();
  },

  updateHeaderFavoritesBadge() {
    const btn = document.getElementById('btn-header-favorites');
    const badge = document.getElementById('header-favs-count-text');
    const count = (this.favoriteStops?.length || 0) + (this.favoriteLines?.length || 0);
    if (btn) {
      btn.hidden = count === 0;
    }
    if (badge) {
      const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
      badge.textContent = count > 0 ? t('stopFeat.favCount', { n: count }, `Preferides (${count})`) : t('stopFeat.favLabel', null, 'Preferides');
    }
  },

  loadFavoriteLines() {
    try {
      const raw = localStorage.getItem('arribo_mataro_fav_lines');
      const parsed = raw ? JSON.parse(raw) : [];
      return Array.isArray(parsed) ? parsed.filter(l => l && l.id).slice(0, 50) : [];
    } catch {
      return [];
    }
  },

  saveFavoriteLines() {
    try {
      localStorage.setItem('arribo_mataro_fav_lines', JSON.stringify(this.favoriteLines || []));
    } catch {}
    this.updateHeaderFavoritesBadge();
    this.updateActiveLineFavButton?.();
  },

  resolveFavoriteLineKey(lineId) {
    const raw = String(lineId || '').trim();
    if (!raw) return '';
    const meta = this.catalogLine?.(raw) || this.railCatalogLine?.(raw);
    if (meta?.lineRef) return String(meta.lineRef).trim();
    if (meta?.id !== undefined && meta?.id !== null && String(meta.id).trim()) return String(meta.id).trim();
    return raw;
  },

  isFavoriteLine(lineId) {
    if (!lineId || !Array.isArray(this.favoriteLines)) return false;
    const key = this.resolveFavoriteLineKey(lineId).toLowerCase();
    const raw = String(lineId).trim().toLowerCase();
    return this.favoriteLines.some(l => {
      const lid = String(l.id || '').trim().toLowerCase();
      return lid === key || lid === raw;
    });
  },

  toggleFavoriteLine(lineId, meta = null) {
    if (!lineId) return;
    if (!Array.isArray(this.favoriteLines)) this.favoriteLines = [];
    const key = this.resolveFavoriteLineKey(lineId);
    const keyLow = key.toLowerCase();
    const rawLow = String(lineId).trim().toLowerCase();
    const idx = this.favoriteLines.findIndex(l => {
      const lid = String(l.id || '').trim().toLowerCase();
      return lid === keyLow || lid === rawLow;
    });

    if (idx >= 0) {
      this.favoriteLines.splice(idx, 1);
    } else {
      const lineMeta = meta || this.catalogLine?.(key) || this.railCatalogLine?.(key) || this.catalogLine?.(lineId) || this.activeLineData || {};
      this.favoriteLines.push({
        id: key,
        code: String(lineMeta.code || key),
        name: String(lineMeta.name || lineMeta.code || key),
        agency: String(lineMeta.agency || ''),
        agencyId: String(lineMeta.agencyId || 'mataro'),
        mode: String(lineMeta.mode || ''),
        color: String(lineMeta.color || ''),
        textColor: String(lineMeta.textColor || ''),
        addedAt: Date.now()
      });
    }

    this.saveFavoriteLines();
    this.renderLandingFavoriteLines?.();
    this.syncLandingLineFavButtons?.();
  },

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
    const defaultLabelKey = this.activeNearbyZone?.baseLabelKey || null;

    this._zonePickerState = {
      lat: defaultLat,
      lon: defaultLon,
      radius: defaultRadius,
      label: defaultLabel,
      labelKey: defaultLabelKey
    };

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
      if (this._zoneCircle) {
        this._zoneCircle.setRadius(r);
      }
    };

    const setCenter = (lat, lon, label, pan = true, labelKey = null) => {
      this._zonePickerState.lat = lat;
      this._zonePickerState.lon = lon;
      if (label !== undefined) {
        this._zonePickerState.label = label;
        this._zonePickerState.labelKey = labelKey;
      }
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
        const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
        if (!navigator?.geolocation || window.isSecureContext === false) return;
        navigator.geolocation.getCurrentPosition(
          (pos) => {
            setCenter(pos.coords.latitude, pos.coords.longitude, t('stopFeat.yourGps', null, 'GPS 📍'), true, 'stopFeat.yourGps');
          },
          () => {},
          { timeout: 5000, maximumAge: 60000, enableHighAccuracy: false }
        );
      });
      applyBtn?.addEventListener('click', () => {
        const st = this._zonePickerState;
        if (!st) return;
        const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
        const baseKey = st.label ? (st.labelKey || null) : 'zones.customArea';
        const base = baseKey ? t(baseKey, null, st.label || 'Zona al mapa') : st.label;
        closeAddrDropdown();
        this.closeZonePicker();
        this.loadNearbyStops(st.lat, st.lon, base, st.radius, baseKey);
      });

      const selectGeocodeHit = (hit) => {
        if (!hit || !Number.isFinite(hit.lat) || !Number.isFinite(hit.lon)) return;
        cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
        if (addrInput) addrInput.value = hit.name;
        if (addrClear) addrClear.style.display = hit.name ? 'inline-flex' : 'none';
        closeAddrDropdown();
        setCenter(hit.lat, hit.lon, hit.name, true);
      };

      const runAddressSearch = async (query, autoPickFirst = false) => {
        const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
        const q = String(query || '').trim();
        if (q.length < 2) {
          closeAddrDropdown();
          return;
        }
        if (addrDropdown && !autoPickFirst) {
          addrDropdown.innerHTML = `<div class="zone-address-empty">${this.esc(t('zones.addressSearching', null, 'Cercant adreces...'))}</div>`;
          addrDropdown.classList.add('open');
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
            addrDropdown.innerHTML = `<div class="zone-address-empty">${this.esc(t('zones.addressEmpty', null, 'No s\'han trobat adreces a Catalunya'))}</div>`;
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
          }
          addrDropdown.classList.add('open');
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
        if (e.key === 'Enter') {
          e.preventDefault();
          clearTimeout(this._zoneAddrTimer);
          const v = addrInput.value.trim();
          if (this._zoneLastHits && this._zoneLastHits.length > 0 && addrDropdown?.classList.contains('open')) {
            selectGeocodeHit(this._zoneLastHits[0]);
          } else if (v.length >= 2) {
            runAddressSearch(v, true);
          }
        } else if (e.key === 'Escape') {
          closeAddrDropdown();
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

      addrDropdown?.addEventListener('click', (e) => {
        const btn = e.target.closest('.zone-address-item');
        if (!btn) return;
        const idx = Number(btn.getAttribute('data-geo-idx'));
        const hit = this._zoneLastHits?.[idx];
        if (hit) selectGeocodeHit(hit);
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
          const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
          cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
          setCenter(ll.lat, ll.lng, t('zones.customArea', null, 'Zona al mapa'), false, 'zones.customArea');
        });
        this._zoneMap.on('click', (ev) => {
          const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
          cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
          setCenter(ev.latlng.lat, ev.latlng.lng, t('zones.customArea', null, 'Zona al mapa'), false, 'zones.customArea');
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

  renderZonePreviewPill() {
    const pill = document.getElementById('zone-preview-pill');
    const preview = this._zonePreviewState;
    if (!pill || !preview) return;
    const fmtRadius = global.TransitStopFeatures.formatZoneRadius;
    const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
    const radText = fmtRadius(preview.radius);
    if (preview.status === 'loading') {
      pill.textContent = t('zones.previewLoading', null, 'Cercant parades a l\'àrea...');
    } else if (preview.status === 'empty') {
      pill.textContent = t('zones.previewEmpty', { r: radText }, `Cap parada dins de ${radText}`);
    } else if (preview.status === 'found') {
      pill.textContent = t(
        'zones.previewFound',
        { stops: preview.stops, lines: preview.lines, r: radText },
        `${preview.stops} parades · ${preview.lines} línies dins de ${radText}`
      );
    } else if (preview.status === 'error') {
      pill.textContent = t('zones.previewError', null, 'No s\'han pogut carregar les parades');
    }
  },

  async refreshZonePreview() {
    const st = this._zonePickerState;
    const pill = document.getElementById('zone-preview-pill');
    if (!st || !pill) return;
    this._zonePreviewState = { status: 'loading', stops: 0, lines: 0, radius: st.radius };
    global.TransitStopFeatures.renderZonePreviewPill.call(this);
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
        this._zonePreviewState = { status: 'empty', stops: 0, lines: 0, radius: st.radius };
      } else {
        this._zonePreviewState = { status: 'found', stops: stops.length, lines: lineSet.size, radius: st.radius };
      }
      global.TransitStopFeatures.renderZonePreviewPill.call(this);
      window.TransitUtils?.announceStatus?.(pill.textContent, 'polite');
    } catch (err) {
      if (err?.name === 'AbortError') return;
      this._zonePreviewState = { status: 'error', stops: 0, lines: 0, radius: st.radius };
      global.TransitStopFeatures.renderZonePreviewPill.call(this);
      window.TransitUtils?.announceStatus?.(pill.textContent, 'polite');
    }
  },

  closeZonePicker() {
    clearTimeout(this._zoneAddrTimer);
    clearTimeout(this._zonePreviewTimer);
    this._zoneGeoReq?.cancel?.();
    this._zonePreviewReq?.cancel?.();
    const modal = document.getElementById('zone-picker-modal-backdrop');
    if (modal) {
      if (global.TransitUtils?.ModalFocusManager) {
        global.TransitUtils.ModalFocusManager.close(modal);
      } else {
        modal.classList.remove('active');
      }
    }
  },
  renderNearbyStops() {
    if (!this.activeNearbyZone) return;
    const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
    const fmtRadius = global.TransitStopFeatures.formatZoneRadius;
    const titleEl = document.getElementById('nearby-zone-title');
    const grid = document.getElementById('landing-nearby-grid');
    const rad = this.activeNearbyZone.radius || 800;
    const baseLabel = this.activeNearbyZone.baseLabelKey
      ? t(this.activeNearbyZone.baseLabelKey, null, this.activeNearbyZone.baseLabel || 'A prop')
      : (this.activeNearbyZone.baseLabel || t('stopFeat.nearbyDefault', null, 'A prop'));
    const resolvedLabel = `${baseLabel} · ${fmtRadius(rad)}`;
    this.activeNearbyZone.baseLabel = baseLabel;
    this.activeNearbyZone.label = resolvedLabel;
    if (titleEl) titleEl.textContent = resolvedLabel;
    if (!grid) return;

    const stops = Array.isArray(this.currentNearbyStops) ? this.currentNearbyStops : [];
    const state = this._nearbyStopsState || (stops.length > 0 ? 'loaded' : 'empty');

    if (state === 'loading') {
      grid.innerHTML = `
        <div style="grid-column: 1 / -1; padding: 2rem; text-align: center; color: var(--text-muted);">
          <span class="loading-spinner-inline" style="width:16px;height:16px;margin-bottom:0.5rem;"></span>
          <div>${this.esc(t('stopFeat.loadingNearby', null, 'Cercant parades properes i horaris en directe...'))}</div>
        </div>
      `;
      return;
    }

    if (state === 'error') {
      grid.innerHTML = `<div style="color:var(--danger); padding:1rem; text-align:center;">${this.esc(t('stopFeat.nearbyError', null, 'Error en carregar les parades properes.'))}</div>`;
      return;
    }

    if (state === 'empty' || stops.length === 0) {
      grid.innerHTML = `
        <div style="grid-column: 1 / -1; padding: 2rem; text-align: center; color: var(--text-muted); background:var(--bg-surface-elevated); border-radius:var(--radius-sm);">
          <div style="font-size:1.6rem; margin-bottom:0.4rem;">🚏</div>
          <div style="font-weight:700; color:var(--text-primary); margin-bottom:0.25rem;">${this.esc(t('stopFeat.noneNearbyTitle', { r: fmtRadius(rad) }, `Cap parada dins de ${fmtRadius(rad)}`))}</div>
          <div style="font-size:0.82rem;">${this.esc(t('stopFeat.noneNearbyHint', null, 'Amplia el radi o tria un altre punt al mapa per consultar les parades.'))}</div>
        </div>
      `;
      return;
    }

    const uniqueLines = new Map();
    for (const s of stops) {
      for (const l of (s.lines || [])) {
        const lid = l.id || l.code || String(l);
        if (!uniqueLines.has(lid)) {
          uniqueLines.set(lid, {
            id: lid,
            code: l.code || lid,
            color: l.color || null,
            textColor: l.textColor || null
          });
        }
      }
    }
    const summaryHtml = uniqueLines.size > 0
      ? `<div class="nearby-lines-summary">
          <span class="nearby-lines-summary-label">${this.esc(t('zones.linesInArea', { n: uniqueLines.size }, `${uniqueLines.size} línies a l'àrea:`))}</span>
          <div class="nearby-lines-summary-pills">${Array.from(uniqueLines.values()).map(l => {
            const bg = l.color || 'var(--action)';
            const fg = l.color && window.TransitUtils?.contrastInk
              ? window.TransitUtils.contrastInk(l.color, l.textColor)
              : 'var(--on-action)';
            return `<button type="button" class="line-badge-sm nearby-line-jump" data-nearby-line-id="${this.esc(l.id)}" style="background:${this.esc(bg)}; color:${this.esc(fg)};">${this.esc(l.code)}</button>`;
          }).join('')}</div>
        </div>`
      : '';

    grid.innerHTML = summaryHtml + stops.map(s => {
      const linePills = (s.lines && s.lines.length > 0)
        ? s.lines.map(l => {
            const bg = l.color || 'var(--action)';
            const fg = l.color && window.TransitUtils?.contrastInk
              ? window.TransitUtils.contrastInk(l.color, l.textColor)
              : 'var(--on-action)';
            const lid = l.id || l.code || String(l);
            return `<button type="button" class="line-badge-sm nearby-line-jump" data-nearby-line-id="${this.esc(lid)}" style="background:${this.esc(bg)}; color:${this.esc(fg)};">${this.esc(l.code || l.id || l)}</button>`;
          }).join('')
        : '<span class="line-badge-sm" style="background:var(--action); color:var(--on-action);">Bus</span>';

      const arrivalsHtml = (s.departures && s.departures.length > 0)
        ? s.departures.map(d => {
            const lineCode = d.lineId ? `L${String(d.lineId).replace(/^L/i, '')}` : 'Bus';
            const minsAway = d.minutesAway !== undefined && d.minutesAway !== null ? d.minutesAway : null;
            const minsText = minsAway !== null
              ? (minsAway <= 0 ? t('common.now', null, 'Ara') : (minsAway === 1 ? '1 min' : `${minsAway} min`))
              : (d.departureTime || '--:--');

            return `
              <div class="landing-fav-arrival-pill">
                <span><strong>${this.esc(lineCode)}</strong> ${this.esc(t('stopFeat.towards', null, 'cap a'))} ${this.esc((d.destination || t('common.destination', null, 'Destí')).replace(/^Cap a\s+/i, ''))}</span>
                <strong style="color:${minsAway !== null && minsAway <= 3 ? 'var(--accent-live)' : 'var(--text-primary)'};">${this.esc(minsText)}</strong>
              </div>
            `;
          }).join('')
        : `<div style="font-size:0.75rem; color:var(--text-muted);">${this.esc(t('stopFeat.clickFull', null, 'Fes clic per veure sortides completes'))}</div>`;

      const agencyTag = s.agency ? `<span class="nearby-agency-tag">${this.esc(s.agency)}</span>` : '';
      const distLabel = s.distanceMeters >= 1000 ? `${(s.distanceMeters / 1000).toFixed(1)} km` : `${s.distanceMeters} m`;

      return `
        <div class="landing-nearby-card" data-stop-id="${this.esc(s.id)}" data-stop-name="${this.esc(s.name)}" ${s.lineId ? `data-line-id="${this.esc(s.lineId)}"` : ''}>
          <div class="landing-nearby-card-header">
            <button type="button" class="landing-nearby-card-main" data-stop-id="${this.esc(s.id)}" data-stop-name="${this.esc(s.name)}" ${s.lineId ? `data-line-id="${this.esc(s.lineId)}"` : ''}>
              <span class="landing-nearby-title">${this.esc(s.name)}</span>
              <span class="landing-nearby-code">${agencyTag}<span>${this.esc(t('stopFeat.code', { code: s.code || s.id }, `Codi #${s.code || s.id}`))}</span></span>
            </button>
            <span class="nearby-dist-badge">🚶 ${this.esc(distLabel)} • ${this.esc(s.walkingMinutes)} min</span>
          </div>
          <div class="landing-nearby-lines">${linePills}</div>
          <div class="landing-fav-arrivals">${arrivalsHtml}</div>
        </div>
      `;
    }).join('');
  },

  async loadNearbyStops(lat, lon, label, radius = 800, baseLabelKey = null) {
    const t = (k, v, fb) => (global.ArriboI18n ? global.ArriboI18n.t(k, v) : fb);
    const fmtRadius = global.TransitStopFeatures.formatZoneRadius;
    const rad = Math.max(100, Math.min(10000, Math.round(Number(radius) || 800)));
    let resolvedKey = baseLabelKey || null;
    if (!label && !resolvedKey) {
      resolvedKey = 'stopFeat.nearbyDefault';
    } else if (!resolvedKey && label) {
      for (const candidateKey of ['stopFeat.nearbyDefault', 'stopFeat.yourGps', 'zones.customArea']) {
        if (label === t(candidateKey, null, '')) {
          resolvedKey = candidateKey;
          break;
        }
      }
    }
    const baseLabel = resolvedKey
      ? t(resolvedKey, null, label || 'A prop')
      : label;
    const resolvedLabel = `${baseLabel} · ${fmtRadius(rad)}`;
    const section = document.getElementById('landing-nearby-section');
    const grid = document.getElementById('landing-nearby-grid');
    if (!section || !grid) return;

    this.activeNearbyZone = { lat, lon, radius: rad, baseLabel, baseLabelKey: resolvedKey, label: resolvedLabel };
    this.currentNearbyStops = [];
    this._nearbyStopsState = 'loading';
    section.style.display = 'block';
    section.scrollIntoView({ behavior: 'smooth', block: 'start' });
    global.TransitStopFeatures.renderNearbyStops.call(this);

    this.nearbyRequest ||= new window.TransitRequest();
    try {
      const res = await this.nearbyRequest.json(`/api/stops/nearby?lat=${lat}&lon=${lon}&radius=${rad}&limit=24`);
      const stops = res?.stops || [];
      this.currentNearbyStops = stops;
      this._nearbyStopsState = stops.length === 0 ? 'empty' : 'loaded';
      global.TransitStopFeatures.renderNearbyStops.call(this);
    } catch (err) {
      if (err.name === 'AbortError') return;
      console.error('Nearby stops fetch error:', err);
      this.currentNearbyStops = [];
      this._nearbyStopsState = 'error';
      global.TransitStopFeatures.renderNearbyStops.call(this);
    }
  },



  };
})(window);
