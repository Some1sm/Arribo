/**
 * Observatori GPS signal-loss hotspot selection, passes, and paths overlays.
 */

export function clearGpsGapSelection(app) {
  app._gpsGapPathReq = (app._gpsGapPathReq || 0) + 1;
  const was = app.gpsGapSelected;
  app.gpsGapSelected = null;
  if (app.gpsGapPathLayer) app.gpsGapPathLayer.clearLayers();
  const marker = app.gpsGapMarkers && app.gpsGapMarkers[was];
  if (marker && app.gpsGapCells && app.gpsGapCells[was]) {
    marker.setStyle(app.gpsGapMarkerStyle(app.gpsGapCells[was], false));
  }
  document.querySelectorAll('#gps-gaps-list [data-gps-cell].active').forEach(b => b.classList.remove('active'));
  const detail = document.getElementById('gps-gaps-detail');
  if (detail && !detail.hidden) {
    detail.hidden = true;
    detail.innerHTML = '';
    if (app.gpsGapMap) app.gpsGapMap.invalidateSize({ pan: false });
  }
}

export function selectGpsGapCell(app, i) {
  const c = app.gpsGapCells && app.gpsGapCells[i];
  const detail = document.getElementById('gps-gaps-detail');
  if (!c || !detail) return;
  app.clearGpsGapSelection();
  app.gpsGapSelected = i;
  const marker = app.gpsGapMarkers[i];
  if (marker) marker.setStyle(app.gpsGapMarkerStyle(c, true)).bringToFront();
  document.querySelector(`#gps-gaps-list [data-gps-cell="${i}"]`)?.classList.add('active');
  detail.innerHTML = app.gpsGapDetailHtml(c);
  detail.hidden = false;
  if (app.gpsGapMap) app.gpsGapMap.invalidateSize({ pan: false });
  if ((app.gpsGapAgency || 'mataro') === 'mataro') {
    app.showGpsGapPaths(c, detail);
    app.showGpsGapPasses(c, detail);
  }
}

export function gpsGapDetailHtml(app, c) {
  const isMataro = (app.gpsGapAgency || 'mataro') === 'mataro';
  const isRail = app.isGpsGapRailAgency();
  const isStopMode = app._gpsGapData?.signalMode === 'stop';
  const hasBack = typeof L !== 'undefined' && Number.isFinite(Number(c.lat)) && Number.isFinite(Number(c.lon)) && Number.isFinite(Number(c.regainedLat)) && Number.isFinite(Number(c.regainedLon));
  const back = hasBack ? Math.round(L.latLng(c.lat, c.lon).distanceTo(L.latLng(c.regainedLat, c.regainedLon))) : null;
  const lastMs = app.parseEpochMs(c.lastTs);
  const last = lastMs !== null ? new Date(lastMs).toLocaleString(app.locale(), { timeZone: 'Europe/Madrid', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '—';
  const unitWord = isStopMode
    ? app.t(c.vehicles === 1 ? 'dades.gpsStopTripOne' : 'dades.gpsStopTripMany')
    : app.t(isRail ? (c.vehicles === 1 ? 'dades.gpsTrainOne' : 'dades.gpsTrainMany') : (c.vehicles === 1 ? 'dades.gpsBusOne' : 'dades.gpsBusMany'));
  return `<div class="gps-gaps-popup">
    <div class="gps-gaps-popup-head">
      <strong>${c.stopName ? app.esc(app.t('dades.gpsNearStop', { stop: c.stopName })) : app.esc(app.t('dades.gpsNoNearStop'))}</strong>
      <span class="gps-gaps-popup-tag${c.recurrent ? ' recurrent' : ''}">${app.esc(app.t(c.recurrent ? 'dades.gpsTagRecurrent' : 'dades.gpsTagSingle'))}</span>
    </div>
    <button type="button" class="btn-icon gps-gaps-detail-close" data-gps-close aria-label="${app.esc(app.t('dades.gpsCloseDetail'))}">&times;</button>
    <dl class="gps-gaps-popup-stats">
      <dt>${app.esc(app.t('dades.gpsDtLosses'))}</dt><dd>${c.count} · ${c.vehicles} ${app.esc(unitWord)}</dd>
      <dt>${app.esc(app.t('dades.gpsDtNoSignal'))}</dt><dd>${app.esc(app.fmtGapDuration(c.medianGapSec))}${c.count > 1 ? app.esc(app.t('dades.gpsMedianSuffix')) : ''}</dd>
      ${c.count > 1 ? `<dt>${app.esc(app.t('dades.gpsDtLongest'))}</dt><dd>${app.esc(app.fmtGapDuration(c.maxGapSec))}</dd>` : ''}
      ${!isStopMode ? `<dt>${app.esc(app.t('dades.gpsDtRegains'))}</dt><dd>${back !== null ? app.esc(app.t('dades.gpsRegainsM', { m: back })) : '—'}</dd>` : ''}
      <dt>${app.esc(app.t('dades.gpsDtLast'))}</dt><dd>${app.esc(last)}</dd>
    </dl>
    <div class="gps-gaps-popup-lines">${c.lines.map(code => app.lineChip(code)).join('')}</div>
    ${isMataro ? `<div class="gps-gaps-popup-route" data-gps-route><p>${app.esc(app.t('dades.gpsSearchingRoute'))}</p></div>
    <div class="gps-gaps-popup-route gps-gaps-passes" data-gps-passes><p>${app.esc(app.t('dades.gpsSearchingPasses'))}</p></div>` : ''}
  </div>`;
}

export async function showGpsGapPasses(app, cell, detail) {
  const box = detail && detail.querySelector('[data-gps-passes]');
  const ids = cell.gapIds || [];
  if (!box || !ids.length) return;
  const passSeq = (app._gpsGapPassSeq = (app._gpsGapPassSeq || 0) + 1);
  if (box.dataset) box.dataset.passSeq = String(passSeq);
  const key = `${app.gpsGapDays}|${ids.join(',')}`;
  let data = app.gpsGapPassCache.get(key);
  if (!data) {
    try {
      const res = await fetch(`/api/analytics/gps-gaps/passes?days=${encodeURIComponent(app.gpsGapDays)}&ids=${encodeURIComponent(ids.join(','))}`).then(r => r.json());
      data = res && res.success ? res : null;
    } catch {
      data = null;
    }
    if (data) {
      app.gpsGapPassCache.set(key, data);
      if (app.gpsGapPassCache.size > 40) app.gpsGapPassCache.delete(app.gpsGapPassCache.keys().next().value);
    }
  }
  if (!box.isConnected || passSeq !== app._gpsGapPassSeq || (box.dataset && box.dataset.passSeq !== String(passSeq))) return;
  if (!data) {
    box.innerHTML = `<p>${app.esc(app.t('dades.gpsPassesError'))}</p>`;
    return;
  }
  const t = data.totals;
  if (!t || !t.buses) {
    box.innerHTML = `<p>${app.esc(app.t('dades.gpsPassesNone'))}</p>`;
    return;
  }
  const passes = t.lost + t.gpsPasses;
  const losers = data.buses.filter(b => b.lost);
  const clean = data.buses.filter(b => !b.lost && b.gpsPasses);
  const cleanPasses = clean.reduce((s, b) => s + b.gpsPasses, 0);
  const period = app.gpsGapDays === 1 ? app.t('dades.gpsPeriod24h') : app.t('dades.gpsPeriodDays', { n: app.gpsGapDays });
  const repeat = losers.find(b => b.lost >= 2 && b.lost / (b.lost + b.gpsPasses) >= 0.5);
  let verdict;
  if (passes < 8) {
    verdict = app.t('dades.gpsVerdictFew');
  } else if (t.lost / passes >= 0.5 && t.lossBuses >= 2) {
    verdict = app.t('dades.gpsVerdictPlace');
  } else if (t.lost / passes <= 0.25 && t.cleanBuses >= 3) {
    verdict = app.t('dades.gpsVerdictCleanHead', { ok: t.gpsPasses, total: passes })
      + (repeat
        ? app.t('dades.gpsVerdictBusEquip', { id: repeat.vehicleId, lost: repeat.lost, total: repeat.lost + repeat.gpsPasses })
        : app.t('dades.gpsVerdictSingle'));
  } else {
    verdict = app.t('dades.gpsVerdictMixed');
  }
  const cleanList = clean.slice(0, 10).map(b => `${app.esc(b.vehicleId)} (${b.gpsPasses})`).join(', ');
  const lostPart = t.lossBuses ? app.esc(app.t('dades.gpsPassesSummaryLost', { n: t.lossBuses })) : '';
  const morePart = clean.length > 10 ? app.esc(app.t('dades.gpsPassesMore', { n: clean.length - 10 })) : '';
  box.innerHTML = `<h5>${app.esc(app.t('dades.gpsPassesTitle'))}</h5>
    <p>${app.t('dades.gpsPassesSummary', { period: app.esc(period), buses: t.buses, clean: t.cleanBuses, passes: cleanPasses, lost: lostPart })}</p>
    ${losers.length ? `<ul class="gps-gaps-popup-paths">${losers.map(b => `<li><span>${b.lines.slice(0, 2).map(code => app.lineChip(code)).join('')}<span>${app.esc(b.vehicleId)}</span><b>${app.esc(app.t('dades.gpsPassesLostOf', { lost: b.lost, total: b.lost + b.gpsPasses }))}</b></span></li>`).join('')}</ul>` : ''}
    ${clean.length ? `<p>${app.t('dades.gpsPassesAlways', { list: cleanList, more: morePart })}</p>` : ''}
    <p class="gps-gaps-passes-verdict">${app.esc(verdict)}</p>
    ${(cell.count || 0) > ids.length ? `<p>${app.esc(app.t('dades.gpsPassesRecentNote', { n: ids.length }))}</p>` : ''}`;
}

export async function showGpsGapPaths(app, cell, detail) {
  const token = (app._gpsGapPathReq = (app._gpsGapPathReq || 0) + 1);
  app.gpsGapPathLayer.clearLayers();
  const ids = (cell.gapIds || []).filter(id => !app.gpsGapPathCache.has(id));
  let failed = false;
  if (ids.length) {
    try {
      const res = await fetch(`/api/analytics/gps-gaps/paths?ids=${encodeURIComponent(ids.join(','))}`).then(r => r.json());
      failed = !(res && res.success);
      for (const p of (res && res.paths) || []) {
        app.gpsGapPathCache.set(p.id, p);
        if (app.gpsGapPathCache.size > 200) {
          app.gpsGapPathCache.delete(app.gpsGapPathCache.keys().next().value);
        }
      }
    } catch {
      failed = true;
    }
  }
  if (token !== app._gpsGapPathReq) return;
  const placed = (cell.gapIds || []).map(id => app.gpsGapPathCache.get(id)).filter(p => p && Array.isArray(p.path));
  const paths = placed.filter(p => p.lengthM >= 25);
  const stood = placed.length - paths.length;
  const css = getComputedStyle(document.documentElement);
  const casing = css.getPropertyValue('--bg-surface').trim() || '#12131a';
  const colourOf = (code) => {
    const n = /^L([1-8])$/.exec(code || '');
    return (n && css.getPropertyValue(`--line-${n[1]}`).trim()) || css.getPropertyValue('--status-estimated').trim() || '#f59e0b';
  };
  const pathsByLine = new Map();
  for (const p of paths) {
    if (!pathsByLine.has(p.lineCode)) pathsByLine.set(p.lineCode, []);
    pathsByLine.get(p.lineCode).push(p);
  }
  const lineOrder = [...pathsByLine.keys()]
    .sort((a, b) => pathsByLine.get(b).length - pathsByLine.get(a).length);
  const widthOf = (code) => [8, 4, 2][Math.min(2, lineOrder.indexOf(code))];
  const style = { lineCap: 'round', lineJoin: 'round', interactive: false };
  app.gpsGapPathParts = new Map();
  const part = (p, layer, base) => {
    layer.gpsBase = base;
    if (!app.gpsGapPathParts.has(p.id)) app.gpsGapPathParts.set(p.id, []);
    app.gpsGapPathParts.get(p.id).push(layer.addTo(app.gpsGapPathLayer));
  };
  for (const p of paths) part(p, L.polyline(p.path, { ...style, color: casing, weight: widthOf(p.lineCode) + 4, opacity: 0.9 }), 0.9);
  for (const code of lineOrder) {
    for (const p of pathsByLine.get(code)) part(p, L.polyline(p.path, { ...style, color: colourOf(code), weight: widthOf(code), opacity: 0.95 }), 0.95);
  }
  for (const p of paths) {
    part(p, L.circleMarker(p.path[p.path.length - 1], { radius: 5, color: casing, weight: 2, fillColor: colourOf(p.lineCode), fillOpacity: 1, interactive: false }), 1);
  }
  const note = detail && detail.querySelector('[data-gps-route]');
  if (note) {
    const rows = (cell.gapIds || []).map(id => app.gpsGapPathCache.get(id)).filter(Boolean)
      .sort((a, b) => (b.lostTs || 0) - (a.lostTs || 0));
    const hhmm = ts => (Number.isFinite(ts) ? new Date(ts).toLocaleTimeString(app.locale(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit' }) : '');
    const drawn = p => Array.isArray(p.path) && p.lengthM >= 25;
    const what = p => (!Array.isArray(p.path) ? app.t('dades.gpsPathNotPlaced') : drawn(p) ? `${p.lengthM} m` : app.t('dades.gpsPathStopped'));
    const row = p => {
      const inner = `${app.lineChip(p.lineCode)}<span>${p.vehicleId ? `${app.esc(p.vehicleId)} · ` : ''}${app.esc(hhmm(p.lostTs))} · ${app.esc(app.fmtGapDuration(p.gapSec))}</span><b>${app.esc(what(p))}</b>`;
      return drawn(p) ? `<li><button type="button" data-gps-path="${p.id}">${inner}</button></li>` : `<li><span>${inner}</span></li>`;
    };
    const hint = paths.length
      ? app.t('dades.gpsPathHint')
      : (stood ? '' : app.t('dades.gpsPathNotFound'));
    note.innerHTML = rows.length
      ? `<ul class="gps-gaps-popup-paths">${rows.map(row).join('')}</ul>${hint ? `<p>${app.esc(hint)}</p>` : ''}`
      : failed
        ? `<p>${app.esc(app.t('dades.gpsPathLoadError'))}</p>`
        : `<p>${app.esc(app.t('dades.gpsPathNotFound'))}</p>`;
    const chips = detail.querySelector('.gps-gaps-popup-lines');
    if (chips) chips.hidden = rows.length > 0;
    app._gpsGapPathPicked = null;
    note.onclick = (e) => {
      const btn = e.target.closest('[data-gps-path]');
      if (!btn) return;
      const id = Number(btn.dataset.gpsPath);
      const on = app._gpsGapPathPicked === id ? null : id;
      app._gpsGapPathPicked = on;
      note.querySelectorAll('[data-gps-path]').forEach(b => b.classList.toggle('active', Number(b.dataset.gpsPath) === on));
      for (const [pid, layers] of app.gpsGapPathParts) {
        const shown = on === null || pid === on;
        for (const layer of layers) {
          layer.setStyle(layer instanceof L.CircleMarker
            ? { opacity: shown ? 1 : 0.12, fillOpacity: shown ? 1 : 0.12 }
            : { opacity: shown ? layer.gpsBase : 0.12 });
        }
      }
      if (on !== null) for (const layer of app.gpsGapPathParts.get(on) || []) layer.bringToFront();
    };
  }
  const map = app.gpsGapMap;
  if (!map) return;
  const pts = [];
  if (Number.isFinite(Number(cell.lat)) && Number.isFinite(Number(cell.lon))) pts.push([Number(cell.lat), Number(cell.lon)]);
  for (const p of paths) {
    for (const pt of (p.path || [])) {
      if (Array.isArray(pt) && Number.isFinite(Number(pt[0])) && Number.isFinite(Number(pt[1]))) pts.push([Number(pt[0]), Number(pt[1])]);
    }
  }
  if (!pts.length) return;
  const bounds = L.latLngBounds(pts);
  if (!map.getBounds().pad(-0.05).contains(bounds)) map.fitBounds(bounds, { padding: [40, 40], maxZoom: 17 });
}
