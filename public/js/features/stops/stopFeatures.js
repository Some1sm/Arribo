(function (global) {
  'use strict';

  const NEARBY_ZONE_KEY = 'nearby_zone';
  const DEFAULT_ZONE = { lat: 41.3870, lon: 2.1700, radius: 800, label: 'Barcelona' };

  function setZoneGpsFeedback(msg) {
    const el = document.getElementById('zone-gps-feedback');
    if (el) { el.textContent = msg || ''; el.hidden = !msg; }
    if (msg) global.TransitUtils?.announceStatus?.(msg, 'assertive');
  }

  function resetZoneGpsBtn(ctx) {
    const btn = document.getElementById('btn-zone-picker-gps');
    if (!btn) return;
    btn.disabled = false;
    btn.removeAttribute('aria-busy');
    btn.classList.remove('is-loading');
    if (ctx._zoneGpsBtnHtml !== undefined) { btn.innerHTML = ctx._zoneGpsBtnHtml; ctx._zoneGpsBtnHtml = undefined; }
  }

  function syncZoneCityChips(cityWrap, label) {
    const target = String(label || '').trim().toLowerCase();
    cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => {
      c.classList.toggle('active', c.id !== 'btn-zone-picker-gps' && !!target && String(c.getAttribute('data-name') || '').trim().toLowerCase() === target);
    });
  }

  function getFavoriteLineIdSet(ctx) {
    const favs = ctx.favoriteLines;
    if (!Array.isArray(favs) || favs.length === 0) {
      ctx._favLineIdSet = null;
      ctx._favLineIdSetRef = favs || null;
      ctx._favLineIdSetLen = 0;
      return null;
    }
    if (ctx._favLineIdSet && ctx._favLineIdSetRef === favs && ctx._favLineIdSetLen === favs.length) return ctx._favLineIdSet;
    const set = new Set();
    for (let i = 0; i < favs.length; i++) if (favs[i]) set.add(String(favs[i].id || '').trim().toLowerCase());
    ctx._favLineIdSet = set;
    ctx._favLineIdSetRef = favs;
    ctx._favLineIdSetLen = favs.length;
    return set;
  }

  function renderNearbyLinePill(ctx, l) {
    const bg = l.color || 'var(--action)';
    const fg = l.color && window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(l.color, l.textColor) : 'var(--on-action)';
    const lid = l.id || l.code || String(l);
    return `<button type="button" class="line-badge-sm nearby-line-jump" data-nearby-line-id="${ctx.esc(lid)}" style="background:${ctx.esc(bg)}; color:${ctx.esc(fg)};">${ctx.esc(l.code || l.id || l)}</button>`;
  }

  global.TransitStopFeatures = {
  loadFavoriteStops() {
    try { const parsed = JSON.parse(localStorage.getItem('arribo_mataro_fav_stops') || '[]'); return Array.isArray(parsed) ? parsed.filter(s => s && s.id).slice(0, 100) : []; } catch { return []; }
  },
  saveFavoriteStops() {
    try { localStorage.setItem('arribo_mataro_fav_stops', JSON.stringify(this.favoriteStops)); } catch {}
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

    const removed = idx >= 0;
    if (removed) {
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
    this.renderLandingFavorites(removed ? { reuseCache: true } : { reuseCache: true, fetchMissing: true });
  },

  updateHeaderFavoritesBadge() {
    const btn = document.getElementById('btn-header-favorites');
    const badge = document.getElementById('header-favs-count-text');
    const count = (this.favoriteStops?.length || 0) + (this.favoriteLines?.length || 0);
    if (btn) {
      btn.hidden = count === 0;
    }
    if (badge) {
      badge.textContent = count > 0 ? global.TransitUtils.t('stopFeat.favCount', { n: count }, `Preferides (${count})`) : global.TransitUtils.t('stopFeat.favLabel', null, 'Preferides');
    }
  },

  loadFavoriteLines() {
    try { const parsed = JSON.parse(localStorage.getItem('arribo_mataro_fav_lines') || '[]'); return Array.isArray(parsed) ? parsed.filter(l => l && l.id).slice(0, 50) : []; } catch { return []; }
  },
  saveFavoriteLines() {
    this._favLineIdSet = null;
    try { localStorage.setItem('arribo_mataro_fav_lines', JSON.stringify(this.favoriteLines || [])); } catch {}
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
    if (!lineId || !Array.isArray(this.favoriteLines) || this.favoriteLines.length === 0) return false;
    const favSet = getFavoriteLineIdSet(this);
    if (!favSet || favSet.size === 0) return false;
    const raw = String(lineId).trim().toLowerCase();
    if (favSet.has(raw)) return true;
    const key = this.resolveFavoriteLineKey(lineId).toLowerCase();
    return favSet.has(key);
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

  loadSavedNearbyZone() {
    const z = global.TransitStore?.readObject?.(NEARBY_ZONE_KEY, null, v =>
      Number.isFinite(v.lat) && v.lat >= -90 && v.lat <= 90 && Number.isFinite(v.lon) && v.lon >= -180 && v.lon <= 180 && Number.isFinite(v.radius)
    );
    if (!z) return null;
    const rad = Math.max(100, Math.min(10000, Math.round(Number(z.radius) || 800)));
    const labelKey = typeof z.labelKey === 'string' && z.labelKey ? z.labelKey : null;
    const baseLabel = typeof z.baseLabel === 'string' && z.baseLabel.trim() ? z.baseLabel.trim().slice(0, 120) : '';
    return { lat: Number(z.lat), lon: Number(z.lon), radius: rad, baseLabel, labelKey, label: baseLabel ? `${baseLabel} · ${global.TransitStopFeatures.formatZoneRadius(rad)}` : '' };
  },

  saveNearbyZone(zone) {
    if (!zone || !Number.isFinite(zone.lat) || !Number.isFinite(zone.lon)) return;
    const rad = Math.max(100, Math.min(10000, Math.round(Number(zone.radius) || 800)));
    global.TransitStore?.writeObject?.(NEARBY_ZONE_KEY, {
      lat: Number(zone.lat.toFixed(4)), lon: Number(zone.lon.toFixed(4)), radius: rad,
      baseLabel: String(zone.baseLabel || '').trim().slice(0, 120), labelKey: zone.labelKey || null
    });
  },

  handleNearbyStopsRequest() { this.openZonePicker(); },

  formatZoneRadius(meters) {
    const m = Math.round(Number(meters) || 800);
    return m >= 1000 ? `${(m / 1000).toFixed(m % 1000 === 0 ? 0 : 1)} km` : `${m} m`;
  },

  openZonePicker() {
    const modal = document.getElementById('zone-picker-modal-backdrop');
    if (!modal) return;
    const initialFocus = document.getElementById('zone-address-input') || modal.querySelector('.modal-close-btn, button, input');
    if (global.TransitUtils?.ModalFocusManager) global.TransitUtils.ModalFocusManager.open(modal, { initialFocus, onClose: () => this.closeZonePicker() });
    else modal.classList.add('active');

    const saved = this.activeNearbyZone;
    const defaultLat = Number.isFinite(saved?.lat) ? saved.lat : DEFAULT_ZONE.lat;
    const defaultLon = Number.isFinite(saved?.lon) ? saved.lon : DEFAULT_ZONE.lon;
    const defaultRadius = saved?.radius ?? DEFAULT_ZONE.radius;
    const defaultLabel = saved?.baseLabel || DEFAULT_ZONE.label;
    this._zonePickerState = { lat: defaultLat, lon: defaultLon, radius: defaultRadius, label: defaultLabel, labelKey: saved?.labelKey || null };
    setZoneGpsFeedback('');
    resetZoneGpsBtn(this);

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
      if (addrDropdown) { addrDropdown.innerHTML = ''; addrDropdown.classList.remove('open'); }
    };
    const openAddrDropdown = (opts) => {
      if (this._zoneAddrCombo) this._zoneAddrCombo.open(opts);
      else addrDropdown?.classList.add('open');
    };

    const syncRadiusUI = (r) => {
      this._zonePickerState.radius = r;
      if (slider) slider.value = String(r);
      if (valEl) valEl.textContent = global.TransitStopFeatures.formatZoneRadius(r);
      pillsWrap?.querySelectorAll('.zone-radius-pill').forEach(btn => btn.classList.toggle('active', Number(btn.getAttribute('data-radius')) === r));
      if (this._zoneCircle) this._zoneCircle.setRadius(r);
    };

    const setCenter = (lat, lon, label, pan = true, labelKey = null) => {
      this._zonePickerState.lat = lat;
      this._zonePickerState.lon = lon;
      if (label !== undefined) { this._zonePickerState.label = label; this._zonePickerState.labelKey = labelKey; }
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
          setZoneGpsFeedback('');
          cityWrap.querySelectorAll('.zone-city-chip').forEach(c => c.classList.toggle('active', c === chip));
          setCenter(lat, lon, name, true);
        }
      });
      gpsBtn?.addEventListener('click', () => {
        if (gpsBtn.disabled) return;
        if (window.isSecureContext === false) { setZoneGpsFeedback(global.TransitUtils.t('zones.gpsInsecure', null, 'El GPS requereix HTTPS. Tria una ciutat o cerca una adreça.')); return; }
        if (!navigator?.geolocation) { setZoneGpsFeedback(global.TransitUtils.t('zones.gpsUnavailable', null, 'El navegador no suporta GPS. Tria una ciutat o cerca una adreça.')); return; }
        setZoneGpsFeedback('');
        const seq = (this._zoneGpsSeq = (this._zoneGpsSeq || 0) + 1);
        this._zoneGpsBtnHtml = gpsBtn.innerHTML;
        gpsBtn.disabled = true;
        gpsBtn.setAttribute('aria-busy', 'true');
        gpsBtn.classList.add('is-loading');
        gpsBtn.innerHTML = `<span class="loading-spinner-inline" aria-hidden="true"></span><span>${this.esc(global.TransitUtils.t('zones.gpsLoading', null, 'Localitzant...'))}</span>`;
        navigator.geolocation.getCurrentPosition(
          (pos) => {
            if (seq !== this._zoneGpsSeq) return;
            resetZoneGpsBtn(this);
            setZoneGpsFeedback('');
            const gpsLabel = global.TransitUtils.t('stopFeat.yourGps', null, 'La teva posició GPS 📍');
            cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
            setCenter(pos.coords.latitude, pos.coords.longitude, gpsLabel, true, 'stopFeat.yourGps');
            const radius = this._zonePickerState?.radius || 800;
            closeAddrDropdown();
            this.closeZonePicker();
            this.loadNearbyStops(pos.coords.latitude, pos.coords.longitude, gpsLabel, radius, { labelKey: 'stopFeat.yourGps' });
          },
          (err) => {
            if (seq !== this._zoneGpsSeq) return;
            resetZoneGpsBtn(this);
            const key = err?.code === 1 ? 'zones.gpsDenied' : (err?.code === 3 ? 'zones.gpsTimeout' : 'zones.gpsError');
            const fb = err?.code === 1 ? "Permís d'ubicació denegat. Tria una ciutat o cerca una adreça." : (err?.code === 3 ? "No s'ha pogut obtenir el GPS a temps. Tria una ciutat o cerca una adreça." : "No s'ha pogut detectar la ubicació. Tria una ciutat o cerca una adreça.");
            setZoneGpsFeedback(global.TransitUtils.t(key, null, fb));
          },
          { timeout: 8000, maximumAge: 60000, enableHighAccuracy: false }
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
        setZoneGpsFeedback('');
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
        if (q.length < 2) { closeAddrDropdown(); return; }
        if (addrDropdown && !autoPickFirst) {
          const loadingMsg = global.TransitUtils.t('zones.addressSearching', null, 'Cercant adreces...');
          addrDropdown.innerHTML = `<div class="zone-address-empty">${this.esc(loadingMsg)}</div>`;
          openAddrDropdown({ announce: true, emptyMessage: loadingMsg });
        }
        this._zoneGeoReq ||= new window.TransitRequest();
        try {
          const res = await this._zoneGeoReq.json(`/api/geocode?q=${encodeURIComponent(q)}`);
          const hits = Array.isArray(res?.results) ? res.results : [];
          this._zoneLastHits = hits;
          if (autoPickFirst && hits.length > 0) { selectGeocodeHit(hits[0]); return; }
          if (!addrDropdown) return;
          if (hits.length === 0) {
            const emptyMsg = global.TransitUtils.t('zones.addressEmpty', null, 'No s\'han trobat adreces a Catalunya');
            addrDropdown.innerHTML = `<div class="zone-address-empty">${this.esc(emptyMsg)}</div>`;
            openAddrDropdown({ announce: true, emptyMessage: emptyMsg });
          } else {
            addrDropdown.innerHTML = hits.map((h, idx) => `<button type="button" class="zone-address-item" role="option" data-geo-idx="${idx}"><span class="zone-address-item-icon" aria-hidden="true">${h.type === 'stop' ? '🚏' : '📍'}</span><span class="zone-address-item-text"><span class="zone-address-item-main">${this.esc(h.name)}</span>${h.subtitle ? `<span class="zone-address-item-sub">${this.esc(h.subtitle)}</span>` : ''}</span></button>`).join('');
            openAddrDropdown({ announce: true });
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
        if (v.length < 2) { closeAddrDropdown(); return; }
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
        if (addrInput) { addrInput.value = ''; addrInput.focus(); }
        addrClear.style.display = 'none';
        this._zoneLastHits = [];
        closeAddrDropdown();
      });
    }

    syncRadiusUI(defaultRadius);
    syncZoneCityChips(cityWrap, defaultLabel);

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
        this._zoneCircle = L.circle([defaultLat, defaultLon], { radius: defaultRadius, color: '#007a5a', weight: 2, fillColor: '#10b981', fillOpacity: 0.16 }).addTo(this._zoneMap);
        this._zoneStopsLayer = L.layerGroup().addTo(this._zoneMap);
        this._zoneMarker = L.marker([defaultLat, defaultLon], { draggable: true }).addTo(this._zoneMap);
        this._zoneMarker.on('dragend', () => {
          const ll = this._zoneMarker.getLatLng();
          setZoneGpsFeedback('');
          cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
          setCenter(ll.lat, ll.lng, global.TransitUtils.t('zones.customArea', null, 'Zona al mapa'), false, 'zones.customArea');
        });
        this._zoneMap.on('click', (ev) => {
          setZoneGpsFeedback('');
          cityWrap?.querySelectorAll('.zone-city-chip').forEach(c => c.classList.remove('active'));
          setCenter(ev.latlng.lat, ev.latlng.lng, global.TransitUtils.t('zones.customArea', null, 'Zona al mapa'), false, 'zones.customArea');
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

  renderZonePreviewPill({ announce = false } = {}) {
    const state = this._zonePreviewState;
    const pill = document.getElementById('zone-preview-pill');
    if (!state || !pill) return;
    const r = global.TransitStopFeatures.formatZoneRadius(state.radius);
    if (state.status === 'loading') pill.textContent = global.TransitUtils.t('zones.previewLoading', null, 'Cercant parades a l\'àrea...');
    else if (state.status === 'empty') pill.textContent = global.TransitUtils.t('zones.previewEmpty', { r }, `Cap parada dins de ${r}`);
    else if (state.status === 'found') pill.textContent = global.TransitUtils.t('zones.previewFound', { stops: state.stopsCount, lines: state.linesCount, r }, `${state.stopsCount} parades · ${state.linesCount} línies dins de ${r}`);
    else if (state.status === 'error') pill.textContent = global.TransitUtils.t('zones.previewError', null, 'No s\'han pogut carregar les parades');
    else return;
    if (announce) window.TransitUtils?.announceStatus?.(pill.textContent, 'polite');
  },

  async refreshZonePreview() {
    const st = this._zonePickerState;
    const pill = document.getElementById('zone-preview-pill');
    if (!st || !pill) return;
    const prevState = this._zonePreviewState || null;
    const loadingState = { status: 'loading', radius: st.radius };
    this._zonePreviewState = loadingState;
    global.TransitStopFeatures.renderZonePreviewPill.call(this, { announce: true });
    this._zonePreviewReq ||= new window.TransitRequest();
    try {
      const res = await this._zonePreviewReq.json(`/api/stops/nearby?lat=${st.lat.toFixed(5)}&lon=${st.lon.toFixed(5)}&radius=${Math.round(st.radius)}&limit=40&departures=false`);
      const stops = res?.stops || [];
      const lineSet = new Set();
      this._zoneStopsLayer?.clearLayers();
      for (const s of stops) {
        for (const l of (s.lines || [])) lineSet.add(l.id || l.code || String(l));
        if (this._zoneStopsLayer && Number.isFinite(Number(s.lat)) && Number.isFinite(Number(s.lon))) {
          const c = s.lines?.[0]?.color || '#10b981';
          L.circleMarker([Number(s.lat), Number(s.lon)], { radius: 5, color: '#ffffff', weight: 1.5, fillColor: c, fillOpacity: 0.95 })
            .bindTooltip(`${window.TransitUtils?.esc ? window.TransitUtils.esc(s.name) : String(s.name)} (${window.TransitUtils?.esc ? window.TransitUtils.esc(s.distanceMeters) : Number(s.distanceMeters) || 0} m)`).addTo(this._zoneStopsLayer);
        }
      }
      this._zonePreviewState = stops.length === 0
        ? { status: 'empty', radius: st.radius }
        : { status: 'found', stopsCount: stops.length, linesCount: lineSet.size, radius: st.radius };
      global.TransitStopFeatures.renderZonePreviewPill.call(this, { announce: true });
    } catch (err) {
      if (err?.name === 'AbortError') {
        if (this._zonePreviewState === loadingState) this._zonePreviewState = prevState;
        return;
      }
      this._zonePreviewState = { status: 'error', radius: st.radius };
      global.TransitStopFeatures.renderZonePreviewPill.call(this, { announce: true });
    }
  },

  closeZonePicker() {
    clearTimeout(this._zoneAddrTimer);
    clearTimeout(this._zonePreviewTimer);
    this._zoneGpsSeq = (this._zoneGpsSeq || 0) + 1;
    resetZoneGpsBtn(this);
    setZoneGpsFeedback('');
    this._zoneGeoReq?.cancel?.();
    this._zonePreviewReq?.cancel?.();
    this._zoneAddrCombo?.close({ clearStatus: true });
    const modal = document.getElementById('zone-picker-modal-backdrop');
    if (modal) {
      if (global.TransitUtils?.ModalFocusManager) global.TransitUtils.ModalFocusManager.close(modal);
      else modal.classList.remove('active');
    }
  },

  renderNearbyStops() {
    const state = this._nearbyStopsState;
    if (!state) return;
    const section = document.getElementById('landing-nearby-section');
    const titleEl = document.getElementById('nearby-zone-title');
    const grid = document.getElementById('landing-nearby-grid');
    if (!section || !grid) return;

    const rText = global.TransitStopFeatures.formatZoneRadius(state.radius);
    const baseLabel = state.labelKey
      ? global.TransitUtils.t(state.labelKey, null, state.baseLabel)
      : (state.baseLabel || global.TransitUtils.t('stopFeat.nearbyDefault', null, 'A prop'));
    const resolvedLabel = `${baseLabel} · ${rText}`;
    if (this.activeNearbyZone) {
      this.activeNearbyZone.baseLabel = baseLabel;
      this.activeNearbyZone.label = resolvedLabel;
    }
    if (titleEl) titleEl.textContent = resolvedLabel;

    if (state.status === 'loading') {
      grid.innerHTML = `
        <div class="u-grid-span-full u-state-box">
          <span class="loading-spinner-inline loading-spinner-inline--md"></span>
          <div>${this.esc(window.TransitUtils.t('stopFeat.loadingNearby', null, 'Cercant parades properes i horaris en directe...'))}</div>
        </div>`;
      return;
    }
    if (state.status === 'empty') {
      grid.innerHTML = `
        <div class="nearby-empty-card">
          <div class="nearby-empty-icon">🚏</div>
          <div class="nearby-empty-title">${this.esc(window.TransitUtils.t('stopFeat.noneNearbyTitle', { r: rText }, `Cap parada dins de ${rText}`))}</div>
          <div class="nearby-empty-hint">${this.esc(window.TransitUtils.t('stopFeat.noneNearbyHint', null, 'Amplia el radi o tria un altre punt al mapa per consultar les parades.'))}</div>
        </div>`;
      return;
    }
    if (state.status === 'error') {
      grid.innerHTML = `<div class="nearby-error-msg">${this.esc(window.TransitUtils.t('stopFeat.nearbyError', null, 'Error en carregar les parades properes.'))}</div>`;
      return;
    }

    const stops = Array.isArray(state.stops) ? state.stops : [];
    const uniqueLines = new Map();
    for (const s of stops) {
      for (const l of (s.lines || [])) {
        const lid = l.id || l.code || String(l);
        if (!uniqueLines.has(lid)) uniqueLines.set(lid, { id: lid, code: l.code || lid, color: l.color || null, textColor: l.textColor || null });
      }
    }
    const summaryHtml = uniqueLines.size > 0
      ? `<div class="nearby-lines-summary"><span class="nearby-lines-summary-label">${this.esc(global.TransitUtils.t('zones.linesInArea', { n: uniqueLines.size }, `${uniqueLines.size} línies a l'àrea:`))}</span><div class="nearby-lines-summary-pills">${Array.from(uniqueLines.values()).map(l => renderNearbyLinePill(this, l)).join('')}</div></div>`
      : '';

    grid.innerHTML = summaryHtml + stops.map(s => {
      const linePills = (s.lines && s.lines.length > 0)
        ? s.lines.map(l => renderNearbyLinePill(this, l)).join('')
        : '<span class="line-badge-sm line-badge-sm--default">Bus</span>';
      const arrivalsHtml = (s.departures && s.departures.length > 0)
        ? s.departures.map(d => {
            const lineCode = d.lineId ? `L${String(d.lineId).replace(/^L/i, '')}` : 'Bus';
            const minsAway = d.minutesAway !== undefined && d.minutesAway !== null ? d.minutesAway : null;
            const minsText = minsAway !== null
              ? (minsAway <= 0 ? global.TransitUtils.t('common.now', null, 'Ara') : (minsAway === 1 ? '1 min' : `${minsAway} min`))
              : (d.departureTime || '--:--');
            return `<div class="landing-fav-arrival-pill"><span><strong>${this.esc(lineCode)}</strong> ${this.esc(window.TransitUtils.t('stopFeat.towards', null, 'cap a'))} ${this.esc((d.destination || window.TransitUtils.t('common.destination', null, 'Destí')).replace(/^Cap a\s+/i, ''))}</span><strong class="${minsAway !== null && minsAway <= 3 ? 'u-text-live' : 'u-text-primary'}">${this.esc(minsText)}</strong></div>`;
          }).join('')
        : `<div class="u-text-xs u-text-muted">${this.esc(window.TransitUtils.t('stopFeat.clickFull', null, 'Fes clic per veure sortides completes'))}</div>`;
      const agencyTag = s.agency ? `<span class="nearby-agency-tag">${this.esc(s.agency)}</span>` : '';
      const distLabel = s.distanceMeters >= 1000 ? `${(s.distanceMeters / 1000).toFixed(1)} km` : `${s.distanceMeters} m`;
      return `
        <div class="landing-nearby-card" data-stop-id="${this.esc(s.id)}" data-stop-name="${this.esc(s.name)}" ${s.lineId ? `data-line-id="${this.esc(s.lineId)}"` : ''}>
          <div class="landing-nearby-card-header">
            <button type="button" class="landing-nearby-card-main" data-stop-id="${this.esc(s.id)}" data-stop-name="${this.esc(s.name)}" ${s.lineId ? `data-line-id="${this.esc(s.lineId)}"` : ''}>
              <span class="landing-nearby-title">${this.esc(s.name)}</span>
              <span class="landing-nearby-code">${agencyTag}<span>${this.esc(global.TransitUtils.t('stopFeat.code', { code: s.code || s.id }, `Codi #${s.code || s.id}`))}</span></span>
            </button>
            <span class="nearby-dist-badge">🚶 ${this.esc(distLabel)} • ${this.esc(s.walkingMinutes)} min</span>
          </div>
          <div class="landing-nearby-lines">${linePills}</div>
          <div class="landing-fav-arrivals">${arrivalsHtml}</div>
        </div>`;
    }).join('');
  },

  async loadNearbyStops(lat, lon, label, radius = 800, opts = {}) {
    const rad = Math.max(100, Math.min(10000, Math.round(Number(radius) || 800)));
    const labelKey = opts.labelKey !== undefined ? opts.labelKey : (!label ? 'stopFeat.nearbyDefault' : (this._zonePickerState?.labelKey && label === this._zonePickerState.label ? this._zonePickerState.labelKey : null));
    const baseLabel = label || global.TransitUtils.t('stopFeat.nearbyDefault', null, 'A prop');
    const resolvedLabel = `${baseLabel} · ${global.TransitStopFeatures.formatZoneRadius(rad)}`;
    const section = document.getElementById('landing-nearby-section');
    const grid = document.getElementById('landing-nearby-grid');
    if (!section || !grid) return;

    this.activeNearbyZone = { lat, lon, radius: rad, baseLabel, labelKey, label: resolvedLabel };
    if (opts.persist !== false) global.TransitStopFeatures.saveNearbyZone.call(this, this.activeNearbyZone);
    this._nearbyStopsState = { status: 'loading', radius: rad, baseLabel, labelKey };
    section.style.display = 'block';
    if (opts.scroll !== false) section.scrollIntoView({ behavior: 'smooth', block: 'start' });
    global.TransitStopFeatures.renderNearbyStops.call(this);

    this.nearbyRequest ||= new window.TransitRequest();
    try {
      const res = await this.nearbyRequest.json(`/api/stops/nearby?lat=${lat}&lon=${lon}&radius=${rad}&limit=24`);
      const stops = res?.stops || [];
      this.currentNearbyStops = stops;
      this._nearbyStopsState = stops.length === 0
        ? { status: 'empty', radius: rad, baseLabel, labelKey }
        : { status: 'stops', stops, radius: rad, baseLabel, labelKey };
      global.TransitStopFeatures.renderNearbyStops.call(this);
    } catch (err) {
      if (err.name === 'AbortError') return;
      console.error('Nearby stops fetch error:', err);
      this._nearbyStopsState = { status: 'error', radius: rad, baseLabel, labelKey };
      global.TransitStopFeatures.renderNearbyStops.call(this);
    }
  }
  };
})(window);
