/**
 * Observatori GPS signal-loss map rendering, bus ranking, and min-losses slider.
 */

export function renderGpsGapBuses(app, data) {
  const block = document.getElementById('gps-gaps-buses-block');
  const list = document.getElementById('gps-gaps-buses');
  const foot = document.getElementById('gps-gaps-buses-foot');
  if (!block || !list) return;
  const buses = (data && data.buses) || [];
  block.hidden = !buses.length;
  if (!buses.length) return;
  const isRail = app.isGpsGapRailAgency((data && data.agency) || app.gpsGapAgency);
  const tags = {
    suspect: ['recurrent', app.t(isRail ? 'dades.gpsTrainTagSuspect' : 'dades.gpsBusTagSuspect')],
    watch: ['', app.t('dades.gpsBusTagWatch')],
    normal: ['calm', app.t('dades.gpsBusTagNormal')],
    few: ['calm', app.t('dades.gpsBusTagFew')]
  };
  list.innerHTML = buses.slice(0, 10).map(b => {
    const [cls, label] = tags[b.verdict] || tags.few;
    const lossWord = app.t(b.gaps === 1 ? 'dades.gpsLossOne' : 'dades.gpsLossMany');
    const facts = [
      `<strong>${b.gaps}</strong> ${app.esc(lossWord)}${b.visits ? app.esc(app.t('dades.gpsBusInStops', { visits: b.visits, per100: app.dec(b.per100) })) : ''}`,
      b.ratio !== null ? app.t('dades.gpsBusRatio', { ratio: app.esc(app.dec(b.ratio)) }) : '',
      app.esc(app.t(isRail ? 'dades.gpsTrainShared' : 'dades.gpsBusShared', { pct: b.sharedPct }))
    ].filter(Boolean).join(' · ');
    const on = app.gpsGapVehicle === b.vehicleId;
    const off = (data.hidden || []).includes(b.vehicleId);
    return `<li><button type="button" class="gps-bus-row${on ? ' active' : ''}${off ? ' is-hidden' : ''}" data-gps-bus="${app.esc(b.vehicleId)}" aria-pressed="${on}"${off ? ` title="${app.esc(app.t('dades.gpsBusHiddenTitle'))}"` : ''}>
      <span class="gps-bus-id" title="${app.esc(b.vehicleId)}">${app.esc(b.vehicleId)}</span>
      <span class="gps-bus-head">${b.lines.map(code => app.lineChip(code)).join('')}<span class="gps-gaps-popup-tag${cls ? ` ${cls}` : ''}">${app.esc(label)}</span></span>
      <span class="gps-bus-facts">${facts}</span>
    </button></li>`;
  }).join('');
  const fleet = (data && data.fleet) || {};
  if (foot) {
    foot.textContent = app.t(isRail ? 'dades.gpsTrainFoot' : 'dades.gpsBusFoot', { inService: fleet.inService || 0, withoutLoss: fleet.withoutLoss || 0 });
  }
}

export function fmtGapDuration(sec) {
  if (!Number.isFinite(sec)) return '--';
  const whole = Math.max(0, Math.round(sec));
  if (whole < 60) return `${whole} s`;
  const m = Math.floor(whole / 60);
  const s = whole % 60;
  return s ? `${m} min ${s} s` : `${m} min`;
}

export function syncGpsGapMin(app, cells) {
  const group = document.getElementById('gps-gaps-min-group');
  const input = document.getElementById('gps-gaps-min');
  const out = document.getElementById('gps-gaps-min-value');
  const max = cells.reduce((m, c) => Math.max(m, c.count || 0), 1);
  app.gpsGapMin = Math.min(Math.max(1, app.gpsGapMin || 1), max);
  if (!group || !input) return;
  group.hidden = max < 2;
  input.max = String(max);
  input.value = String(app.gpsGapMin);
  if (out) out.textContent = `${app.gpsGapMin}+`;
  input.setAttribute('aria-valuetext', app.t('dades.gpsMinAria', { n: app.gpsGapMin }));
}

export function renderGpsGaps(app, data, { fit = true, forceBuses = false } = {}) {
  const summary = document.getElementById('gps-gaps-summary');
  const list = document.getElementById('gps-gaps-list');
  const empty = document.getElementById('gps-gaps-empty');
  const map = app.ensureGpsGapMap();
  const isNewData = data !== app._gpsGapData;
  if (isNewData && app._gpsGapMinRaf !== null && app._gpsGapMinRaf !== undefined) {
    if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(app._gpsGapMinRaf);
    app._gpsGapMinRaf = null;
  }
  app.clearGpsGapSelection();
  if (!summary || !list || !empty) {
    if (app.gpsGapLayer) app.gpsGapLayer.clearLayers();
    app._gpsGapPool = null;
    app._gpsGapAppliedMin = null;
    app._gpsGapListCount = 0;
    app.gpsGapMarkers = [];
    app.gpsGapCells = [];
    return;
  }
  if (forceBuses || isNewData) {
    app.renderGpsGapBuses(data);
    app.syncGpsGapControls(data);
  }
  app._gpsGapData = data;
  app.syncGpsGapMin(data && Array.isArray(data.cells) ? data.cells : []);

  if (!data) {
    if (app.gpsGapLayer) app.gpsGapLayer.clearLayers();
    app._gpsGapPool = null;
    app._gpsGapAppliedMin = null;
    app._gpsGapListCount = 0;
    app.gpsGapMarkers = [];
    app.gpsGapCells = [];
    summary.textContent = app.t('dades.gpsLoadError', { kept: '' });
    list.innerHTML = '';
    empty.textContent = app.t('dades.gpsNoDataShort');
    empty.hidden = false;
    return;
  }

  app._gpsGapShown = true;
  const isStopMode = data.signalMode === 'stop';
  const isRail = app.isGpsGapRailAgency((data && data.agency) || app.gpsGapAgency);
  const t = data.totals || {};
  const allCells = Array.isArray(data.cells) ? data.cells : [];
  const min = app.gpsGapMin || 1;
  const cells = min > 1 ? allCells.filter(c => c.count >= min) : allCells;
  const period = data.days === 1 ? app.t('dades.gpsPeriod24h') : app.t('dades.gpsPeriodLastDays', { n: data.days });
  const onLine = data.lineCode ? app.t('dades.gpsOnLine', { line: app.esc(data.lineCode) }) : '';
  const left = [];
  if (t.atTerminal) left.push(app.t('dades.gpsExcludedTerminal', { n: t.atTerminal }));
  if (t.feedWide) left.push(app.t('dades.gpsExcludedFeed', { n: t.feedWide }));
  const leftTxt = left.length ? app.t('dades.gpsExcludedText', { items: left.join(app.t('dades.gpsExcludedJoin')) }) : '';

  const busChip = data.vehicleId
    ? `<button type="button" class="observatori-pill-btn active gps-bus-clear" data-gps-bus-clear aria-label="${app.esc(app.t('dades.gpsShowAllBusesAria'))}">${app.esc(app.t('dades.gpsBusChip', { id: data.vehicleId }))}</button> `
    : '';
  if (!t.mapped) {
    if (app.gpsGapLayer) app.gpsGapLayer.clearLayers();
    app._gpsGapPool = null;
    app._gpsGapAppliedMin = null;
    app._gpsGapListCount = 0;
    app.gpsGapMarkers = [];
    app.gpsGapCells = [];
    const onLineRaw = data.lineCode ? app.t('dades.gpsOnLine', { line: data.lineCode }) : '';
    summary.innerHTML = busChip + app.esc(app.t(isStopMode ? 'dades.gpsStopEmpty' : 'dades.gpsEmptySummary', { onLine: onLineRaw, period, left: leftTxt }));
    list.innerHTML = '';
    empty.textContent = app.t(isStopMode ? 'dades.gpsStopEmptyMap' : 'dades.gpsEmptyMap');
    empty.hidden = false;
    return;
  }
  empty.hidden = true;

  app.gpsGapCells = cells;
  app._gpsGapAppliedMin = min;
  const recurrent = allCells.filter(c => c.recurrent).length;
  const picked = (data.buses || []).find(b => b.vehicleId === data.vehicleId);
  const busWhere = app.esc(app.t('dades.gpsBusWhere', {
    n: allCells.length,
    spots: app.t(allCells.length === 1 ? 'dades.gpsSpotOne' : 'dades.gpsSpotMany'),
    shared: picked ? app.t('dades.gpsBusWhereShared', { pct: picked.sharedPct }) : ''
  }));
  summary.innerHTML = busChip + (data.vehicleId
    ? app.t('dades.gpsSummaryBus', { mapped: t.mapped, onLine, period: app.esc(period), median: app.esc(app.fmtGapDuration(t.medianGapSec)) })
    : app.t(isStopMode ? 'dades.gpsStopSummaryAll' : (isRail ? 'dades.gpsSummaryAllRail' : 'dades.gpsSummaryAll'), { mapped: t.mapped, onLine, period: app.esc(period), vehicles: t.vehicles, median: app.esc(app.fmtGapDuration(t.medianGapSec)) }))
    + (data.vehicleId ? busWhere : recurrent
      ? app.t('dades.gpsRecurrentShare', { share: t.recurrentShare, n: recurrent, word: app.esc(app.t(recurrent === 1 ? 'dades.gpsRecurrentOne' : 'dades.gpsRecurrentMany')) })
      : app.esc(app.t('dades.gpsNoRecurrent')))
    + app.esc(leftTxt)
    + (min > 1
      ? app.esc(cells.length === 1
        ? app.t('dades.gpsSliderSingle', { min, total: allCells.length })
        : app.t('dades.gpsSliderMany', { shown: cells.length, min, total: allCells.length }))
      : '')
    + ((data.hidden || []).length
      ? app.esc(app.t('dades.gpsHiddenNote', {
        n: data.hidden.length,
        word: app.t(isRail ? (data.hidden.length === 1 ? 'dades.gpsTrainOne' : 'dades.gpsTrainMany') : (data.hidden.length === 1 ? 'dades.gpsBusOne' : 'dades.gpsBusMany')),
        ids: data.hidden.join(', ')
      }))
      : '');

  list.innerHTML = cells.slice(0, 8).map((c, i) => `
    <li>
      <button type="button" class="gps-gaps-item" data-gps-cell="${i}">
        <span class="gps-gaps-rank${c.recurrent ? ' recurrent' : ''}">${i + 1}</span>
        <span class="gps-gaps-item-main">
          <strong>${c.stopName ? app.esc(app.t('dades.gpsNearStop', { stop: c.stopName })) : app.esc(app.t('dades.gpsListNoNearStop'))}</strong>
          <span>${c.lines.map(code => app.lineChip(code)).join(' ')} ${c.vehicles} ${app.esc(app.t(isStopMode ? (c.vehicles === 1 ? 'dades.gpsStopTripOne' : 'dades.gpsStopTripMany') : (isRail ? (c.vehicles === 1 ? 'dades.gpsTrainOne' : 'dades.gpsTrainMany') : (c.vehicles === 1 ? 'dades.gpsBusOne' : 'dades.gpsBusMany'))))} · ${app.esc(app.t('dades.gpsListMedian', { val: app.fmtGapDuration(c.medianGapSec) }))}</span>
        </span>
        <span class="gps-gaps-item-count">${c.count}<small>${app.esc(app.t(c.count === 1 ? 'dades.gpsLossOne' : 'dades.gpsLossMany'))}</small></span>
      </button>
    </li>`).join('');

  const listCount = Math.min(cells.length, 8);
  const listCountChanged = listCount !== app._gpsGapListCount;
  app._gpsGapListCount = listCount;

  if (map && app.gpsGapLayer) {
    const isNewPool = !app._gpsGapPool || app._gpsGapPool.data !== data || app._gpsGapPool.map !== map || app._gpsGapPool.layer !== app.gpsGapLayer;
    if (isNewPool) {
      app.gpsGapLayer.clearLayers();
      const entries = allCells.map((c) => {
        const marker = L.circleMarker([c.lat, c.lon], {
          radius: Math.min(26, 6 + 4 * Math.sqrt(c.count)),
          ...app.gpsGapMarkerStyle(c, false)
        });
        marker.on('click', (e) => {
          L.DomEvent.stopPropagation(e);
          const idx = app.gpsGapCells ? app.gpsGapCells.indexOf(c) : -1;
          if (idx >= 0) app.selectGpsGapCell(idx);
        });
        return { cell: c, marker, lines: [], visible: false };
      });
      const orphanLines = [];
      if (!isStopMode) {
        for (const g of (data.gaps || [])) {
          if (g.lostLat === g.regainedLat && g.lostLon === g.regainedLon) continue;
          const line = L.polyline([[g.lostLat, g.lostLon], [g.regainedLat, g.regainedLon]], {
            color: '#fbbf24', weight: 2.5, opacity: 0.7, dashArray: '4 6', interactive: false
          });
          if (Number.isInteger(g.cell) && g.cell >= 0 && g.cell < entries.length) {
            entries[g.cell].lines.push(line);
          } else {
            orphanLines.push(line);
          }
        }
      }
      app._gpsGapPool = { data, map, layer: app.gpsGapLayer, entries, orphanLines, orphanVisible: false };
    }

    const pool = app._gpsGapPool;
    let anyShown = false;
    const showOrphans = min <= 1;
    if (showOrphans !== pool.orphanVisible) {
      for (const line of pool.orphanLines) {
        if (showOrphans) app.gpsGapLayer.addLayer(line);
        else app.gpsGapLayer.removeLayer(line);
      }
      if (showOrphans && pool.orphanLines.length) anyShown = true;
      pool.orphanVisible = showOrphans;
    }

    const visibleEntries = [];
    for (const entry of pool.entries) {
      const shouldShow = min <= 1 || entry.cell.count >= min;
      if (shouldShow) {
        visibleEntries.push(entry);
        if (!entry.visible) {
          for (const line of entry.lines) app.gpsGapLayer.addLayer(line);
          anyShown = true;
        }
      } else if (entry.visible) {
        for (const line of entry.lines) app.gpsGapLayer.removeLayer(line);
        app.gpsGapLayer.removeLayer(entry.marker);
        entry.visible = false;
      }
    }

    app.gpsGapMarkers = new Array(visibleEntries.length);
    for (let i = visibleEntries.length - 1; i >= 0; i--) {
      const entry = visibleEntries[i];
      app.gpsGapMarkers[i] = entry.marker;
      if (!entry.visible) {
        app.gpsGapLayer.addLayer(entry.marker);
        entry.visible = true;
      }
    }
    if (!isNewPool && anyShown) {
      for (let i = visibleEntries.length - 1; i >= 0; i--) {
        visibleEntries[i].marker.bringToFront();
      }
    }

    if (isNewPool || fit || listCountChanged) map.invalidateSize();
    if (fit && cells.length) map.fitBounds(cells.map(c => [c.lat, c.lon]), { padding: [30, 30], maxZoom: 16 });
  } else {
    app.gpsGapMarkers = [];
  }
}

export function focusGpsGapCell(app, i) {
  const marker = app.gpsGapMarkers[i];
  if (!marker || !app.gpsGapMap) return;
  document.getElementById('gps-gaps-map')?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  app.gpsGapMap.setView(marker.getLatLng(), 16);
  app.selectGpsGapCell(i);
}
