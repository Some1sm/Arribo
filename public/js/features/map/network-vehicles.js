// NetworkMap vehicle rendering (trains, Moventis/regional buses, Mataró fleet),
// counts, legend, canvas marker limits, zoom radius, popup HTML, and validation.
(function () {
  'use strict';
  /** Bound on train markers, far above the ~350 trains/metro/trams feeds report. */
  const MAX_TRAIN_MARKERS = 1500;
  /** Bound on Canvas regional/metropolitan bus markers (Canvas draws 2,000 in ~2 ms). */
  const MAX_MOV_MARKERS = 2000;

  function vehicleRadiusForZoom(z) {
    if (z <= 10) return 5;
    if (z <= 12) return 6.5;
    if (z === 13) return 9;
    return 11;
  }

  /** Staleness backstop for entries carried across a physical-only SSE snapshot. */
  const CARRIED_ENTRY_TTL_MS = 150000;
  /** Neutral slate for a special service: it has no catalog colour. */
  const SPECIAL_SERVICE_COLOR = '#64748b';

  function isGhostBus(bus) {
    return Boolean(bus && (bus.isGhostVehicle || bus.isTheoretical ||
      (bus.vehicleId && String(bus.vehicleId).startsWith('EST_'))));
  }

  function isStreamBlindBus(bus) {
    return isGhostBus(bus) || Boolean(bus && bus.isEstimated);
  }

  function carriedEntryAgeMs(bus) {
    const raw = bus.lastUpdate ?? bus.lastSeen ?? bus.observedAt ?? bus.recordedAt ?? bus.timestamp;
    if (raw === undefined || raw === null || raw === '') return NaN;
    const t = typeof raw === 'number' ? raw : Date.parse(raw);
    return Number.isFinite(t) ? t : NaN;
  }

  function isCarriedEntryValid(bus) {
    const t = carriedEntryAgeMs(bus);
    return !Number.isFinite(t) || (Date.now() - t) <= CARRIED_ENTRY_TTL_MS;
  }

  function netT(key, vars, fallback) {
    return window.ArriboI18n ? window.ArriboI18n.t(key, vars) : fallback;
  }

  function localizeAttribution(raw) {
    if (!raw) return '';
    let s = String(raw);
    const unofficial = netT('trainPopup.unofficialTag', null, 'font no oficial');
    if (unofficial && unofficial !== 'font no oficial') {
      s = s.replace(/font no oficial/gi, unofficial);
    }
    return s;
  }

  function formatAge(sec) {
    if (!Number.isFinite(sec)) return null;
    if (sec < 60) return netT('trainPopup.ageSec', { n: Math.round(sec) }, `fa ${Math.round(sec)} s`);
    if (sec < 3600) return netT('trainPopup.ageMin', { n: Math.round(sec / 60) }, `fa ${Math.round(sec / 60)} min`);
    const h = Math.floor(sec / 3600);
    const m = Math.round((sec % 3600) / 60);
    return netT('trainPopup.ageHourMin', { h, m }, `fa ${h} h ${m} min`);
  }

  function netPopupTile(esc, icon, label, value, cls = '', titleAttr = '') {
    return `<div class="map-popup-metric-tile"${titleAttr ? ` title="${esc(titleAttr)}"` : ''}><div class="map-popup-metric-header">${icon}<span>${esc(label)}</span></div><div class="map-popup-metric-val${cls ? ` ${cls}` : ''}"><span>${esc(value)}</span></div></div>`;
  }

  function netPopupOpenLineBtn(esc, lineRef, lineCode) {
    if (!lineRef) return '';
    return `<button type="button" class="map-popup-btn-share map-popup-btn-primary" data-open-rail-line="${esc(lineRef)}"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polygon points="3 11 22 2 13 21 11 13 3 11"></polygon></svg><span>${esc(netT('trainPopup.openLine', { code: lineCode }, `Obre la línia ${lineCode}`))}</span></button>`;
  }

  /** Popup for one train. Every statement is about what the operator's feed reported. */
  function buildTrainPopupHtml(t, op, lineRef) {
    const lineKey = t.lineCode ? `${t.agencyId}:${t.lineCode}` : '';
    const age = formatAge(Number(t.ageSec));
    const known = !(t.ageSec === null || t.ageSec === undefined);
    const badgeCls = !known || t.stale ? 'ghost' : 'live';
    const badgeText = !known ? netT('trainPopup.posUnknown', null, 'Hora de la posició desconeguda')
      : (t.stale ? netT('trainPopup.badgeStale', null, 'Posició antiga') : netT('map.popup.statusLive', null, 'En directe'));
    let delayText;
    let delayCls = '';
    let delayNote = '';
    if (t.delayDiscarded) {
      delayText = netT('trainPopup.delayDiscarded', null, 'Retard descartat');
      delayNote = netT('trainPopup.delayDiscardedNote', null, "L'operador ha publicat un retard impossible (més de 10 min d'avançament o més de 3 h de retard).");
    } else if (Number.isFinite(t.delayMins)) {
      const m = t.delayMins;
      delayCls = m > 15 ? 'critical' : (m > 5 ? 'delayed' : (m < -1 ? 'early' : 'on-time'));
      delayText = m === 0 ? netT('trainPopup.onTime', null, "A l'hora") : `${m > 0 ? '+' : '−'}${Math.abs(m)} min`;
      delayNote = t.delaySource === 'timetable'
        ? netT('trainPopup.delayNoteTimetable', null, "Calculat amb l'hora prevista de l'operador i el seu horari oficial.")
        : netT('trainPopup.delayNoteOperator', null, "Retard publicat per l'operador.");
    } else {
      delayText = netT('trainPopup.noDelay', null, 'Sense dada de retard');
    }
    const source = t.delaySource === 'timetable' ? netT('trainPopup.srcTimetable', null, "Amb l'horari oficial")
      : (Number.isFinite(t.delayMins) ? netT('trainPopup.srcFeed', null, "Publicat per l'operador") : '');
    const name = op?.name || t.agencyId;
    const icClock = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/></svg>';
    const icPin = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 10c0 7-9 13-9 13S3 17 3 10a9 9 0 0 1 18 0z"/><circle cx="12" cy="10" r="3"/></svg>';
    const tMode = t.mode || (t.agencyId === 'tmb' ? 'metro' : 'rail');
    const modeLabel = tMode === 'metro'
      ? netT('trainPopup.metro', null, 'Metro')
      : (tMode === 'tram' ? netT('trainPopup.tram', null, 'Tramvia') : netT('trainPopup.train', null, 'Tren'));
    const headerIcon = window.vehicleIconForMode ? window.vehicleIconForMode(tMode) : window.TransitMapHelpers.TRAIN_ICON_INNER_SVG;

    const metaChips = [];
    if (t.unit && (t.unit.series || Number.isFinite(t.unit.occupancyPercent))) {
      const unitText = [
        t.unit.series
          ? (Number(t.unit.coupledCount) > 1
            ? netT('trainPopup.unitCoupled', { n: t.unit.coupledCount, series: t.unit.series }, `${t.unit.coupledCount} × sèrie ${t.unit.series}`)
            : netT('trainPopup.unitSeries', { series: t.unit.series }, `Unitat de la sèrie ${t.unit.series}`))
          : '',
        t.unit.manufacturer ? t.unit.manufacturer : '',
        Number.isFinite(t.unit.occupancyPercent) ? netT('trainPopup.unitOccupancy', { pct: t.unit.occupancyPercent }, `Ocupació segons FGC: ${t.unit.occupancyPercent}%`) : ''
      ].filter(Boolean).join(' · ');
      const unitTitle = t.unit.unofficial ? `${unitText} (${netT('trainPopup.unofficialTag', null, 'font no oficial')})` : unitText;
      if (unitText) metaChips.push(`<span class="train-popup-meta-chip nerd-only" title="${window.TransitUtils.esc(unitTitle)}">${window.TransitUtils.esc(unitText)}</span>`);
    } else if (Array.isArray(t.usualSeries) && t.usualSeries.length) {
      const usualFull = netT('trainPopup.usualSeries', { list: t.usualSeries.join(', ') }, `Sèries habituals en aquesta línia: ${t.usualSeries.join(', ')}. No se sap quina unitat fa aquest tren.`);
      metaChips.push(`<span class="train-popup-meta-chip nerd-only" title="${window.TransitUtils.esc(usualFull)}">🚆 ${window.TransitUtils.esc(t.usualSeries.join(', '))}</span>`);
    }
    if (typeof t.wheelchairAccessible === 'boolean') {
      const wcFull = [
        netT(t.wheelchairAccessible ? 'trainPopup.wheelchairYes' : 'trainPopup.wheelchairNo', null, t.wheelchairAccessible ? 'Tren accessible per a cadira de rodes' : 'Tren no accessible per a cadira de rodes'),
        t.wheelchairSource === 'renfe_visor_unofficial' ? netT('trainPopup.unofficialTag', null, 'font no oficial') : ''
      ].filter(Boolean).join(' · ');
      metaChips.push(`<span class="train-popup-meta-chip" title="${window.TransitUtils.esc(wcFull)}">${window.TransitUtils.esc(t.wheelchairAccessible ? '♿ PMR' : '♿ No PMR')}</span>`);
    }
    const footerParts = [localizeAttribution(op?.attribution), source].filter(Boolean);

    return `<div class="map-popup-card train-popup-card"${lineKey ? ` data-line="${window.TransitUtils.esc(lineKey)}"` : ''}><div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon is-train"${lineKey ? ` data-line="${window.TransitUtils.esc(lineKey)}"` : ''}>${headerIcon}</div><div class="map-popup-title-text"><div class="map-popup-title">${t.lineCode ? `<span class="map-popup-line-pill" data-line="${window.TransitUtils.esc(lineKey)}">${window.TransitUtils.esc(t.lineCode)}</span>` : ''}<span class="map-popup-bus-id">${window.TransitUtils.esc(modeLabel)}${t.label ? ` ${window.TransitUtils.esc(t.label)}` : ''}</span></div><div class="map-popup-subtitle">${window.TransitUtils.esc(name)}</div></div></div><div class="map-popup-header-status"><span class="map-popup-status-badge ${badgeCls}"><span class="status-pulse-dot"></span><span>${window.TransitUtils.esc(badgeText)}</span></span></div></div>${t.stopName ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest"></span><span class="map-popup-stop-name">${window.TransitUtils.esc(t.currentStatus === 'STOPPED_AT' ? netT('trainPopup.atStop', null, 'A') : netT('trainPopup.towards', null, 'Cap a'))} ${window.TransitUtils.esc(t.stopName)}${t.platform ? ` · ${window.TransitUtils.esc(netT('dep.platform', { n: t.platform }, `Via ${t.platform}`))}` : ''}</span></div></div>` : ''}<div class="map-popup-metrics-grid">${netPopupTile(window.TransitUtils.esc, icClock, netT('trainPopup.tileStatus', null, 'Estat'), delayText, delayCls, delayNote)}${netPopupTile(window.TransitUtils.esc, icPin, netT('trainPopup.tilePosition', null, 'Posició'), known ? age : '--')}</div>${t.delayDiscarded && delayNote ? `<div class="train-popup-note">${window.TransitUtils.esc(delayNote)}</div>` : ''}${metaChips.length ? `<div class="train-popup-meta-row">${metaChips.join('')}</div>` : ''}${footerParts.length ? `<div class="map-popup-coords-footer nerd-only"><span class="source-tag">${window.TransitUtils.esc(footerParts.join(' · '))}</span></div>` : ''}${netPopupOpenLineBtn(window.TransitUtils.esc, lineRef, t.lineCode)}</div>`;
  }
  window.buildTrainPopupHtml = buildTrainPopupHtml;

  /** A Moventis bus's popup: line, operator, next stop, and position provenance. */
  function buildMoventisPopupHtml(b, feed) {
    const isLiveGps = Boolean(b.isRealTime && !b.isEstimated);
    const isGpsExtrap = b.positionSource === 'gps_extrapolated';
    const eta = Number(b.nextStopEtaSec);
    const age = Number(b.predictionAgeSec);
    const mins = s => (s < 60 ? netT('movPopup.lessThanMin', null, 'menys d’1 min') : netT('movPopup.minutes', { n: Math.round(s / 60) }, `${Math.round(s / 60)} min`));
    const badgeCls = isLiveGps ? 'live' : 'ghost';
    const badgeLabel = isLiveGps ? netT('movPopup.liveGps', null, 'GPS en temps real') : netT('movPopup.estimated', null, 'Posició estimada');
    const ageLabel = (isLiveGps || isGpsExtrap) ? netT('movPopup.tileGpsAge', null, 'Últim GPS fa') : netT('movPopup.tileAge', null, 'Previsió de fa');
    const noteText = isLiveGps
      ? netT('movPopup.noteGps', null, "Posició GPS en temps real de l'operador.")
      : (isGpsExtrap
        ? netT('movPopup.noteGpsExtrap', null, "Posició estimada al llarg del recorregut a partir de l'últim GPS real rebut.")
        : netT('movPopup.note', null, "Posició estimada a partir de les previsions d'arribada que Moventis publica per a cada parada: no és una posició GPS."));
    const pillBg = (typeof b.color === 'string' && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(b.color)) ? b.color : '#007a5a';
    const pillInk = window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(pillBg, b.textColor) : '#ffffff';
    const lineRef = b.lineRef || (b.agencyId && b.lineCode ? `${b.agencyId}:${b.lineCode}` : '');
    const attribution = localizeAttribution(b.attribution || feed?.attribution || '');
    return `<div class="map-popup-card moventis-popup-card"><div class="map-popup-header"><div class="map-popup-title-group"><div class="map-popup-bus-icon">${window.TransitMapHelpers.CANONICAL_BUS_ICON_INNER_SVG}</div><div class="map-popup-title-text"><div class="map-popup-title"><span class="map-popup-line-pill" style="background: ${window.TransitUtils.esc(pillBg)}; color: ${window.TransitUtils.esc(pillInk)};">${window.TransitUtils.esc(b.lineCode)}</span><span class="map-popup-bus-id">${window.TransitUtils.esc(netT('movPopup.bus', null, 'Bus'))}</span></div><div class="map-popup-subtitle">${window.TransitUtils.esc(b.lineName || b.agency || 'Moventis')}</div></div></div><div class="map-popup-header-status"><span class="map-popup-status-badge ${badgeCls}"><span class="status-pulse-dot"></span><span>${window.TransitUtils.esc(badgeLabel)}</span></span></div></div>${b.stopName ? `<div class="map-popup-route-ribbon single"><div class="map-popup-route-stop from"><span class="map-popup-stop-dot dest"></span><span class="map-popup-stop-name">${window.TransitUtils.esc(netT('trainPopup.towards', null, 'Cap a'))} ${window.TransitUtils.esc(b.stopName)}</span></div></div>` : ''}<div class="map-popup-metrics-grid">${netPopupTile(window.TransitUtils.esc, '', netT('movPopup.tileNext', null, 'Propera parada'), Number.isFinite(eta) ? mins(eta) : '--')}${netPopupTile(window.TransitUtils.esc, '', netT('movPopup.tileDest', null, 'Destinació'), b.destination || '--')}${netPopupTile(window.TransitUtils.esc, '', netT('trainPopup.tileOperator', null, 'Operador'), b.agency || 'Moventis')}${netPopupTile(window.TransitUtils.esc, '', ageLabel, Number.isFinite(age) ? mins(age) : '--')}</div><div class="train-popup-note">${window.TransitUtils.esc(noteText)}</div>${attribution ? `<div class="map-popup-coords-footer nerd-only"><span class="source-tag">${window.TransitUtils.esc(attribution)}</span></div>` : ''}${netPopupOpenLineBtn(window.TransitUtils.esc, lineRef, b.lineCode)}</div>`;
  }

  const { canonicalLineCode, networkBusMarkerKey, NETWORK_LEGEND_MAX, pathCrossesBounds } = window.NetworkMapHelpers;
  Object.assign(window.NetworkMapHelpers, {
    MAX_TRAIN_MARKERS, MAX_MOV_MARKERS, vehicleRadiusForZoom, CARRIED_ENTRY_TTL_MS,
    formatAge, buildTrainPopupHtml, buildMoventisPopupHtml,
    isGhostBus, isStreamBlindBus, carriedEntryAgeMs, isCarriedEntryValid
  });

  const POPUP_OPTS = { className: 'arribo-bus-popup', minWidth: 290, maxWidth: 350, autoPan: true, autoPanPadding: [20, 20], closeButton: true };

  Object.assign(window.NetworkMap.prototype, {
    renderTrains() {
      if (!this.map || !this.trainLayer) return;
      const trains = this.trainFeed ? this.trainFeed.trains.slice(0, MAX_TRAIN_MARKERS) : [];
      const { neutral, ring, liveDot, estDot } = this.themeTokens();
      const radius = this._vehRadius || vehicleRadiusForZoom(this.map.getZoom());
      const operators = new Map((this.trainFeed?.operators || []).map(o => [o.id, o]));
      const seen = new Set();

      for (const t of trains) {
        const lat = Number(t?.lat ?? t?.latitude);
        const lon = Number(t?.lon ?? t?.longitude);
        if (t?.lat === null || t?.lon === null || !Number.isFinite(lat) || !Number.isFinite(lon) || !t.id) continue;
        const tMode = t.mode || (t.agencyId === 'tmb' ? 'metro' : 'rail');
        if (!this.isRailLineVisible(t.agencyId, t.lineCode, tMode)) continue;
        seen.add(t.id);
        const lineColor = this.trainColors.get(`${t.agencyId}:${t.lineCode}`) || neutral;
        const stale = Boolean(t.stale);
        const pinBg = stale ? ring : lineColor;
        const pinInk = stale ? neutral : (window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(lineColor) : ring);
        const dotColor = stale ? neutral : (t.isEstimated ? estDot : liveDot);
        const op = operators.get(t.agencyId);
        const lineRef = this.trainLineRefs.get(`${t.agencyId}:${t.lineCode}`);
        const existing = this.trainMarkers.get(t.id);
        if (existing) {
          existing.data = t; existing.op = op; existing.lineRef = lineRef;
          existing.marker.setLatLng([lat, lon]);
          if (existing.stale !== stale || existing.pinBg !== pinBg || existing.dotColor !== dotColor || existing.lineColor !== lineColor || existing.pinInk !== pinInk) {
            existing.marker.setStyle({
              color: stale ? neutral : ring, fillColor: pinBg, fillOpacity: stale ? 0.55 : 0.96,
              dashArray: stale ? '3 3' : null, _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: stale, _label: t.lineCode || ''
            });
            existing.stale = stale; existing.pinBg = pinBg; existing.dotColor = dotColor; existing.lineColor = lineColor; existing.pinInk = pinInk;
          }
          if (existing.marker.isPopupOpen()) existing.marker.setPopupContent(buildTrainPopupHtml(t, op, lineRef));
          continue;
        }
        const entry = { marker: null, data: t, op, lineRef, stale, pinBg, dotColor, lineColor, pinInk };
        const marker = L.circleMarker([lat, lon], {
          renderer: this.vehicleCanvas, radius, color: stale ? neutral : ring, weight: 2, opacity: 0.95,
          fillColor: pinBg, fillOpacity: stale ? 0.55 : 0.96, dashArray: stale ? '3 3' : null,
          _shape: 'rail', _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: stale, _label: t.lineCode || ''
        });
        marker.bindPopup(() => buildTrainPopupHtml(entry.data, entry.op, entry.lineRef), POPUP_OPTS);
        marker.addTo(this.trainLayer);
        entry.marker = marker;
        this.trainMarkers.set(t.id, entry);
      }
      for (const [id, obj] of Array.from(this.trainMarkers.entries())) {
        if (seen.has(id)) continue;
        this.trainLayer.removeLayer(obj.marker);
        this.trainMarkers.delete(id);
      }
      const onMap = this.map.hasLayer(this.trainLayer);
      if (this.trainsVisible() && !onMap) this.map.addLayer(this.trainLayer);
      if (!this.trainsVisible() && onMap) this.map.removeLayer(this.trainLayer);
    },

    /** Takes an /api/moventis body; null (or enabled:false) clears the layer. */
    applyMoventis(feed) {
      this.movFeed = feed && feed.enabled && Array.isArray(feed.vehicles) ? feed : null;
      this.renderMoventis();
    },

    /** Regional and metropolitan buses drawn on vehicleCanvas. */
    renderMoventis() {
      if (!this.map || !this.movLayer) return;
      const buses = this.movFeed ? this.movFeed.vehicles.slice(0, MAX_MOV_MARKERS) : [];
      const { neutral, ring, liveDot, estDot } = this.themeTokens();
      const radius = this._vehRadius || vehicleRadiusForZoom(this.map.getZoom());
      const hex = v => (typeof v === 'string' && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(v) ? v : null);
      const seen = new Set();
      for (const b of buses) {
        const lat = Number(b?.lat);
        const lon = Number(b?.lon);
        if (!b || !b.id || !Number.isFinite(lat) || !Number.isFinite(lon)) continue;
        if (!this.isRailLineVisible(b.agencyId, b.lineCode, b.mode || 'bus', b.lineRef || b.lineId)) continue;
        seen.add(b.id);
        const isLiveGps = Boolean(b.isRealTime && !b.isEstimated);
        const pinBg = hex(b.color) || neutral;
        const pinInk = window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(pinBg) : ring;
        const dotColor = isLiveGps ? liveDot : estDot;
        const existing = this.movMarkers.get(b.id);
        if (existing) {
          existing.data = b;
          existing.marker.setLatLng([lat, lon]);
          if (existing.isLiveGps !== isLiveGps || existing.pinBg !== pinBg) {
            existing.marker.setStyle({ fillColor: pinBg, _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _label: b.lineCode || '' });
            existing.isLiveGps = isLiveGps; existing.pinBg = pinBg;
          }
          if (existing.marker.isPopupOpen()) existing.marker.setPopupContent(buildMoventisPopupHtml(b, this.movFeed));
          continue;
        }
        const entry = { marker: null, data: b, isLiveGps, pinBg };
        const marker = L.circleMarker([lat, lon], {
          renderer: this.vehicleCanvas, radius, color: ring, weight: 2, opacity: 0.95,
          fillColor: pinBg, fillOpacity: 0.96, _shape: 'bus', _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _label: b.lineCode || ''
        });
        marker.bindPopup(() => buildMoventisPopupHtml(entry.data, this.movFeed), POPUP_OPTS);
        marker.addTo(this.movLayer);
        entry.marker = marker;
        this.movMarkers.set(b.id, entry);
      }
      for (const [id, obj] of Array.from(this.movMarkers.entries())) {
        if (seen.has(id)) continue;
        this.movLayer.removeLayer(obj.marker);
        this.movMarkers.delete(id);
      }
    },

    /** Trains drawn now: total and how many have a position older than the live window. */
    trainCounts() {
      if (!this.trainsVisible()) return { total: 0, stale: 0, available: Boolean(this.trainFeed) };
      let stale = 0;
      let total = 0;
      for (const t of this.trainFeed.trains.slice(0, MAX_TRAIN_MARKERS)) {
        const tMode = t?.mode || (t?.agencyId === 'tmb' ? 'metro' : 'rail');
        if (!t || !t.id || !Number.isFinite(Number(t.lat)) || !this.isRailLineVisible(t.agencyId, t.lineCode, tMode)) continue;
        total++;
        if (t.stale) stale++;
      }
      return { total, stale, available: true, inView: Array.isArray(this.trainFeed?.bbox) };
    },

    /** Renders the visible-lines legend (batched via requestAnimationFrame). */
    renderLegend() {
      if (this._legendFrame) return;
      const run = () => { this._legendFrame = 0; this.renderLegendNow(); };
      if (typeof requestAnimationFrame === 'function') this._legendFrame = requestAnimationFrame(run);
      else run();
    },

    renderLegendNow() {
      const host = document.getElementById('network-map-legend');
      if (!host) return;
      const view = this.map && typeof this.map.getBounds === 'function' ? this.map.getBounds() : null;
      const inView = (layer) => !view || pathCrossesBounds(layer, view);
      const entries = [];
      const seen = new Set();
      const push = (group, code, color, ref = null) => {
        const key = ref || `${group}:${code}`;
        if (seen.has(key)) return;
        seen.add(key);
        entries.push({ group, code, color });
      };
      for (const line of this.lineCatalog) {
        const layers = this.lineLayers.get(line.code);
        if (!layers || !this.isLineVisible(line.code) || !this.routeLayer?.hasLayer(layers.routes)) continue;
        let shown = false;
        layers.routes.eachLayer((pl) => { if (!shown && inView(pl)) shown = true; });
        if (shown) push('mataro', line.code, line.color);
      }
      const zoom = this.map && typeof this.map.getZoom === 'function' ? this.map.getZoom() : 12;
      for (const r of this.railRoutes || []) {
        if (!this.railRouteLayer?.hasLayer(r.polyline)) continue;
        if (view) {
          if (r.bounds && r.bounds.isValid() && !view.intersects(r.bounds)) continue;
          if (zoom >= 12 && entries.length <= NETWORK_LEGEND_MAX && !pathCrossesBounds(r.polyline, view)) continue;
        }
        push(r.agencyId, r.code, r.polyline.options.color, r.lineRef);
      }
      host.textContent = '';
      host.hidden = entries.length === 0;
      const add = (color, text) => {
        const pill = document.createElement('span');
        pill.className = 'network-map-legend-item';
        const dot = document.createElement('span');
        dot.className = 'network-map-legend-dot';
        dot.style.background = color;
        pill.appendChild(dot);
        pill.appendChild(document.createTextNode(text));
        host.appendChild(pill);
      };
      if (entries.length <= NETWORK_LEGEND_MAX) {
        for (const e of entries) add(e.color, e.code);
        return;
      }
      const groups = new Map();
      for (const e of entries) {
        const g = groups.get(e.group) || { color: e.color, n: 0 };
        g.n++;
        groups.set(e.group, g);
      }
      for (const [id, g] of groups) add(g.color, `${this.operatorNames.get(id) || id} · ${g.n}`);
    },

    // ----------------------------------------------------------------- buses

    /** Replaces the buses for one line from /api/line/L{n}?direction=both. */
    applyLineVehicles(lineCode, buses) {
      if (!this.map) return;
      const code = canonicalLineCode(lineCode);
      if (!code) return;
      this.busesByLine.set(code, Array.isArray(buses) ? buses.slice() : []);
      this.redrawLineBuses(code);
    },

    /** SSE top-up: merges physical-only stream vehicles while preserving ghosts & dead-reckoned buses. */
    applyVehicleSnapshot(vehicles) {
      if (!this.map || !Array.isArray(vehicles) || vehicles.length === 0) return;
      const byLine = new Map();
      for (const v of vehicles) {
        const code = canonicalLineCode(v?.lineCode || v?.lineId);
        if (!code) continue;
        if (!byLine.has(code)) byLine.set(code, []);
        byLine.get(code).push(v);
      }
      for (const [code, list] of byLine.entries()) {
        if (!this.lineGeometries.has(code) && list.some(v => v && v.isSpecialService)) {
          this.lineGeometries.set(code, { color: SPECIAL_SERVICE_COLOR, name: '', primary: [], secondary: [] });
        }
        const previous = this.busesByLine.get(code) || [];
        const incomingKeys = new Set(list.map(networkBusMarkerKey));
        const carried = previous.filter(b =>
          isStreamBlindBus(b) && !incomingKeys.has(networkBusMarkerKey(b)) && isCarriedEntryValid(b));
        this.busesByLine.set(code, [...list, ...carried]);
        this.redrawLineBuses(code);
      }
    },

    _setBusMarker(code, key, entry) {
      const lineCode = canonicalLineCode(code) || String(code || '').trim();
      entry.lineCode = lineCode;
      this.busMarkersMap.set(key, entry);
      if (!this.busKeysByLine) this.busKeysByLine = new Map();
      let keys = this.busKeysByLine.get(lineCode);
      if (!keys) { keys = new Set(); this.busKeysByLine.set(lineCode, keys); }
      keys.add(key);
    },

    _deleteBusMarker(key, code = null) {
      const existing = this.busMarkersMap.get(key);
      if (existing?.marker) {
        window.__ArriboShared?.clearMarkerPopupState?.(existing.marker);
        if (this.busLayer) this.busLayer.removeLayer(existing.marker);
      }
      this.busMarkersMap.delete(key);
      const lineCode = code || existing?.lineCode || String(key).split('|')[0];
      const keys = this.busKeysByLine?.get(lineCode);
      if (keys) {
        keys.delete(key);
        if (keys.size === 0) this.busKeysByLine.delete(lineCode);
      }
    },

    _clearBusMarkers() {
      for (const [, obj] of this.busMarkersMap.entries()) {
        if (obj?.marker) window.__ArriboShared?.clearMarkerPopupState?.(obj.marker);
      }
      this.busMarkersMap.clear();
      this.busKeysByLine?.clear();
    },

    clearAllBusMarkers() {
      window.TransitMap.prototype.clearAllBusMarkers.call(this);
      this.busKeysByLine?.clear();
    },

    /** Rebuilds the Canvas marker set for a single Mataró line on busCanvas. */
    redrawLineBuses(code) {
      const geom = this.lineGeometries.get(code);
      if (!geom) return;
      const lineCode = canonicalLineCode(code) || String(code || '').trim();
      const buses = this.busesByLine.get(code) || [];
      const now = Date.now();
      const liveKeys = new Set();
      const { ring, liveDot, estDot, neutral } = this.themeTokens();
      const radius = this._vehRadius || vehicleRadiusForZoom(this.map.getZoom());

      for (const bus of buses) {
        const key = networkBusMarkerKey(bus);
        if (!key.endsWith('|') && key !== '|') liveKeys.add(key);

        const bLat = bus.lat !== undefined ? bus.lat : bus.latitude;
        const bLon = bus.lon !== undefined ? bus.lon : bus.longitude;
        if (bLat === undefined || bLon === undefined || bLat === null || bLon === null) continue;
        const lat = Number(bLat);
        const lon = Number(bLon);
        if (!Number.isFinite(lat) || !Number.isFinite(lon)) continue;

        const isReturn = String(bus.direction) === '1' || bus.direction === 1;
        const targetPolyline = (isReturn && geom.secondary && geom.secondary.length > 1)
          ? geom.secondary
          : (geom.primary && geom.primary.length > 1 ? geom.primary : []);
        const followRoute = !bus.offRoute && targetPolyline.length > 1;
        const existing = this.busMarkersMap.get(key);
        let snapped = { lat, lon, bearing: bus.bearing || 0 };
        if (followRoute) {
          const hintIndex = (existing && existing.targetPolyline === targetPolyline && Number.isInteger(existing._segIdx)) ? existing._segIdx : -1;
          snapped = this.snapToPolyline(lat, lon, targetPolyline, hintIndex);
        }

        const isGhost = isGhostBus(bus);
        const isEst = Boolean(bus.isEstimated);
        const reportedBearing = (bus.bearing !== undefined && bus.bearing !== null && Number.isFinite(Number(bus.bearing))) ? Number(bus.bearing) : null;
        const roadBearing = (snapped.bearing !== undefined && snapped.bearing !== null && Number.isFinite(Number(snapped.bearing))) ? Number(snapped.bearing) : null;
        const bearingAngle = Math.round(reportedBearing !== null ? reportedBearing : (roadBearing !== null ? roadBearing : 0));
        const isHeadingWest = bearingAngle > 180 && bearingAngle < 360;

        const pinBg = geom.color || neutral;
        const pinInk = window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(pinBg) : ring;
        const dotColor = (isGhost || isEst) ? estDot : liveDot;
        const popupOpts = {
          isGhost, isEst, isSecDir: isReturn && geom.secondary && geom.secondary.length > 1,
          busColor: geom.color, snapped, bearingAngle, lineCode: code, showLineLink: !bus.isSpecialService
        };

        if (existing) {
          existing.busData = bus; existing.popupOpts = popupOpts;
          existing.targetLat = snapped.lat; existing.targetLon = snapped.lon;
          existing._segIdx = followRoute ? (snapped.index ?? -1) : -1;
          existing.targetBearing = bearingAngle; existing.reportedBearing = reportedBearing;
          existing.targetPolyline = followRoute ? targetPolyline : null; existing.lastUpdated = now;
          if (bus.isTerminalLayover) existing.marker.setLatLng([snapped.lat, snapped.lon]);
          if (existing.isGhost !== isGhost || existing.isEst !== isEst || existing.pinBg !== pinBg || existing.ring !== ring) {
            existing.marker.setStyle({
              color: ring, fillColor: pinBg, fillOpacity: isGhost ? 0.82 : 0.96, dashArray: null,
              _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: false, _label: code
            });
            existing.isGhost = isGhost; existing.isEst = isEst; existing.pinBg = pinBg; existing.ring = ring;
          }
          if (existing.marker.isPopupOpen()) this.refreshBusPopup(existing.marker, bus, popupOpts, { onlyIfOpen: true });
          continue;
        }

        const entry = {
          marker: null, lineCode, busData: bus, popupOpts, isGhost, isEst, pinBg, ring,
          targetLat: snapped.lat, targetLon: snapped.lon, _segIdx: followRoute ? (snapped.index ?? -1) : -1,
          targetBearing: bearingAngle, reportedBearing, currentBearing: bearingAngle, isFacingWest: isHeadingWest,
          lastUpdated: now, subpath: null, targetPolyline: followRoute ? targetPolyline : null,
          wrapEl: null, ringEl: null, pinEl: null, dotEl: null, coneEl: null, iconEl: null
        };
        const marker = L.circleMarker([snapped.lat, snapped.lon], {
          renderer: this.busCanvas, radius, color: ring, weight: 2, opacity: 0.95,
          fillColor: pinBg, fillOpacity: isGhost ? 0.82 : 0.96, dashArray: null,
          _shape: 'bus', _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: false, _label: code
        });
        if (this.isLineVisible(code)) marker.addTo(this.busLayer);
        marker.bindPopup(() => this.buildBusPopupHtml(entry.busData, entry.popupOpts), { ...POPUP_OPTS, maxHeight: 520 });
        entry.marker = marker;
        this._setBusMarker(lineCode, key, entry);
      }

      const lineKeys = this.busKeysByLine?.get(lineCode);
      if (lineKeys) {
        for (const key of lineKeys) {
          if (liveKeys.has(key)) continue;
          const obj = this.busMarkersMap.get(key);
          if (!obj) { this._deleteBusMarker(key, lineCode); continue; }
          if (now - (obj.lastUpdated || now) <= 90000) continue;
          this._deleteBusMarker(key, lineCode);
        }
      }
    },

    /** Live/estimated split for the header badge, counting only visible lines. */
    fleetCounts() {
      let live = 0;
      let estimated = 0;
      for (const [code, buses] of this.busesByLine.entries()) {
        if (!this.isLineVisible(code)) continue;
        for (const b of buses) {
          if (isGhostBus(b) || b.isEstimated) estimated++;
          else live++;
        }
      }
      for (const obj of this.movMarkers.values()) {
        if (obj.isLiveGps) live++;
        else estimated++;
      }
      return { live, estimated, total: live + estimated };
    }
  });
})();
