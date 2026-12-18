/**
 * Observatori GPS signal-loss map rendering, hotspot selection, passes/paths overlays, and bus ranking.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    clearGpsGapSelection() {
      this._gpsGapPathReq = (this._gpsGapPathReq || 0) + 1;
      const was = this.gpsGapSelected;
      this.gpsGapSelected = null;
      if (this.gpsGapPathLayer) this.gpsGapPathLayer.clearLayers();
      const marker = this.gpsGapMarkers && this.gpsGapMarkers[was];
      if (marker && this.gpsGapCells && this.gpsGapCells[was]) marker.setStyle(this.gpsGapMarkerStyle(this.gpsGapCells[was], false));
      document.querySelectorAll('#gps-gaps-list [data-gps-cell].active').forEach(b => b.classList.remove('active'));
      const detail = document.getElementById('gps-gaps-detail');
      if (detail && !detail.hidden) {
        detail.hidden = true;
        detail.innerHTML = '';
        // The map is as tall as its column: it shrinks back with the detail.
        if (this.gpsGapMap) this.gpsGapMap.invalidateSize({ pan: false });
      }
    },

    selectGpsGapCell(i) {
      const c = this.gpsGapCells && this.gpsGapCells[i];
      const detail = document.getElementById('gps-gaps-detail');
      if (!c || !detail) return;
      this.clearGpsGapSelection();
      this.gpsGapSelected = i;
      const marker = this.gpsGapMarkers[i];
      if (marker) marker.setStyle(this.gpsGapMarkerStyle(c, true)).bringToFront();
      document.querySelector(`#gps-gaps-list [data-gps-cell="${i}"]`)?.classList.add('active');
      detail.innerHTML = this.gpsGapDetailHtml(c);
      detail.hidden = false;
      if (this.gpsGapMap) this.gpsGapMap.invalidateSize({ pan: false });
      if ((this.gpsGapAgency || 'mataro') === 'mataro') {
        this.showGpsGapPaths(c, detail);
        this.showGpsGapPasses(c, detail);
      }
    },

    gpsGapDetailHtml(c) {
      const isMataro = (this.gpsGapAgency || 'mataro') === 'mataro';
      const isRail = this.isGpsGapRailAgency();
      const isStopMode = this._gpsGapData?.signalMode === 'stop';
      const hasBack = typeof L !== 'undefined' && Number.isFinite(Number(c.lat)) && Number.isFinite(Number(c.lon)) && Number.isFinite(Number(c.regainedLat)) && Number.isFinite(Number(c.regainedLon));
      const back = hasBack ? Math.round(L.latLng(c.lat, c.lon).distanceTo(L.latLng(c.regainedLat, c.regainedLon))) : null;
      const lastMs = this.parseEpochMs(c.lastTs);
      const last = lastMs !== null ? new Date(lastMs).toLocaleString(this.locale(), { timeZone: 'Europe/Madrid', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '—';
      const unitWord = isStopMode
        ? this.t(c.vehicles === 1 ? 'dades.gpsStopTripOne' : 'dades.gpsStopTripMany')
        : this.t(isRail ? (c.vehicles === 1 ? 'dades.gpsTrainOne' : 'dades.gpsTrainMany') : (c.vehicles === 1 ? 'dades.gpsBusOne' : 'dades.gpsBusMany'));
      return `<div class="gps-gaps-popup">
        <div class="gps-gaps-popup-head">
          <strong>${c.stopName ? this.esc(this.t('dades.gpsNearStop', { stop: c.stopName })) : this.esc(this.t('dades.gpsNoNearStop'))}</strong>
          <span class="gps-gaps-popup-tag${c.recurrent ? ' recurrent' : ''}">${this.esc(this.t(c.recurrent ? 'dades.gpsTagRecurrent' : 'dades.gpsTagSingle'))}</span>
        </div>
        <button type="button" class="btn-icon gps-gaps-detail-close" data-gps-close aria-label="${this.esc(this.t('dades.gpsCloseDetail'))}">&times;</button>
        <dl class="gps-gaps-popup-stats">
          <dt>${this.esc(this.t('dades.gpsDtLosses'))}</dt><dd>${c.count} · ${c.vehicles} ${this.esc(unitWord)}</dd>
          <dt>${this.esc(this.t('dades.gpsDtNoSignal'))}</dt><dd>${this.esc(this.fmtGapDuration(c.medianGapSec))}${c.count > 1 ? this.esc(this.t('dades.gpsMedianSuffix')) : ''}</dd>
          ${c.count > 1 ? `<dt>${this.esc(this.t('dades.gpsDtLongest'))}</dt><dd>${this.esc(this.fmtGapDuration(c.maxGapSec))}</dd>` : ''}
          ${!isStopMode ? `<dt>${this.esc(this.t('dades.gpsDtRegains'))}</dt><dd>${back !== null ? this.esc(this.t('dades.gpsRegainsM', { m: back })) : '—'}</dd>` : ''}
          <dt>${this.esc(this.t('dades.gpsDtLast'))}</dt><dd>${this.esc(last)}</dd>
        </dl>
        <div class="gps-gaps-popup-lines">${c.lines.map(code => this.lineChip(code)).join('')}</div>
        ${isMataro ? `<div class="gps-gaps-popup-route" data-gps-route><p>${this.esc(this.t('dades.gpsSearchingRoute'))}</p></div>
        <div class="gps-gaps-popup-route gps-gaps-passes" data-gps-passes><p>${this.esc(this.t('dades.gpsSearchingPasses'))}</p></div>` : ''}
      </div>`;
    },

    /**
     * Who else drove past the selected hotspot, and whether they kept GPS
     * (historyDb.getGpsGapPasses). Most passes with signal means the place
     * has coverage and the losses belong to the buses that had them; most
     * passes without it, from different buses, means the place.
     */
    async showGpsGapPasses(cell, detail) {
      const box = detail && detail.querySelector('[data-gps-passes]');
      const ids = cell.gapIds || [];
      if (!box || !ids.length) return;
      const passSeq = (this._gpsGapPassSeq = (this._gpsGapPassSeq || 0) + 1);
      if (box.dataset) box.dataset.passSeq = String(passSeq);
      const key = `${this.gpsGapDays}|${ids.join(',')}`;
      let data = this.gpsGapPassCache.get(key);
      if (!data) {
        try {
          const res = await (this._gpsGapPassReq = this._gpsGapPassReq || new window.TransitRequest()).json(`/api/analytics/gps-gaps/passes?days=${encodeURIComponent(this.gpsGapDays)}&ids=${encodeURIComponent(ids.join(','))}`);
          data = res && res.success ? res : null;
        } catch (err) {
          if (err?.name === 'AbortError' || passSeq !== this._gpsGapPassSeq) return;
          data = null;
        }
        if (data) {
          this.gpsGapPassCache.set(key, data);
          if (this.gpsGapPassCache.size > 40) this.gpsGapPassCache.delete(this.gpsGapPassCache.keys().next().value);
        }
      }
      if (!box.isConnected || passSeq !== this._gpsGapPassSeq || (box.dataset && box.dataset.passSeq !== String(passSeq))) return; // another hotspot or newer request superseded this one
      if (!data) {
        box.innerHTML = `<p>${this.esc(this.t('dades.gpsPassesError'))}</p>`;
        return;
      }
      const t = data.totals;
      if (!t || !t.buses) {
        box.innerHTML = `<p>${this.esc(this.t('dades.gpsPassesNone'))}</p>`;
        return;
      }
      const passes = t.lost + t.gpsPasses;
      const losers = data.buses.filter(b => b.lost);
      const clean = data.buses.filter(b => !b.lost && b.gpsPasses);
      const cleanPasses = clean.reduce((s, b) => s + b.gpsPasses, 0);
      const period = this.gpsGapDays === 1 ? this.t('dades.gpsPeriod24h') : this.t('dades.gpsPeriodDays', { n: this.gpsGapDays });
      const repeat = losers.find(b => b.lost >= 2 && b.lost / (b.lost + b.gpsPasses) >= 0.5);
      let verdict;
      if (passes < 8) {
        verdict = this.t('dades.gpsVerdictFew');
      } else if (t.lost / passes >= 0.5 && t.lossBuses >= 2) {
        verdict = this.t('dades.gpsVerdictPlace');
      } else if (t.lost / passes <= 0.25 && t.cleanBuses >= 3) {
        verdict = this.t('dades.gpsVerdictCleanHead', { ok: t.gpsPasses, total: passes })
          + (repeat
            ? this.t('dades.gpsVerdictBusEquip', { id: repeat.vehicleId, lost: repeat.lost, total: repeat.lost + repeat.gpsPasses })
            : this.t('dades.gpsVerdictSingle'));
      } else {
        verdict = this.t('dades.gpsVerdictMixed');
      }
      const cleanList = clean.slice(0, 10).map(b => `${this.esc(b.vehicleId)} (${b.gpsPasses})`).join(', ');
      const lostPart = t.lossBuses ? this.esc(this.t('dades.gpsPassesSummaryLost', { n: t.lossBuses })) : '';
      const morePart = clean.length > 10 ? this.esc(this.t('dades.gpsPassesMore', { n: clean.length - 10 })) : '';
      box.innerHTML = `<h5>${this.esc(this.t('dades.gpsPassesTitle'))}</h5>
        <p>${this.t('dades.gpsPassesSummary', { period: this.esc(period), buses: t.buses, clean: t.cleanBuses, passes: cleanPasses, lost: lostPart })}</p>
        ${losers.length ? `<ul class="gps-gaps-popup-paths">${losers.map(b => `<li><span>${b.lines.slice(0, 2).map(code => this.lineChip(code)).join('')}<span>${this.esc(b.vehicleId)}</span><b>${this.esc(this.t('dades.gpsPassesLostOf', { lost: b.lost, total: b.lost + b.gpsPasses }))}</b></span></li>`).join('')}</ul>` : ''}
        ${clean.length ? `<p>${this.t('dades.gpsPassesAlways', { list: cleanList, more: morePart })}</p>` : ''}
        <p class="gps-gaps-passes-verdict">${this.esc(verdict)}</p>
        ${(cell.count || 0) > ids.length ? `<p>${this.esc(this.t('dades.gpsPassesRecentNote', { n: ids.length }))}</p>` : ''}`;
    },

    async showGpsGapPaths(cell, detail) {
      const token = (this._gpsGapPathReq = (this._gpsGapPathReq || 0) + 1);
      this.gpsGapPathLayer.clearLayers();
      const ids = (cell.gapIds || []).filter(id => !this.gpsGapPathCache.has(id));
      let failed = false;
      if (ids.length) {
        try {
          const res = await (this._gpsGapPathReqHandle = this._gpsGapPathReqHandle || new window.TransitRequest()).json(`/api/analytics/gps-gaps/paths?ids=${encodeURIComponent(ids.join(','))}`);
          failed = !(res && res.success);
          for (const p of (res && res.paths) || []) {
            this.gpsGapPathCache.set(p.id, p);
            if (this.gpsGapPathCache.size > 200) this.gpsGapPathCache.delete(this.gpsGapPathCache.keys().next().value);
          }
        } catch (err) {
          if (err?.name === 'AbortError' || token !== this._gpsGapPathReq) return;
          failed = true;
        }
      }
      if (token !== this._gpsGapPathReq) return;
      const placed = (cell.gapIds || []).map(id => this.gpsGapPathCache.get(id)).filter(p => p && Array.isArray(p.path));
      // A bus that hardly moved while silent drove no street worth drawing.
      const paths = placed.filter(p => p.lengthM >= 25);
      const stood = placed.length - paths.length;
      const css = getComputedStyle(document.documentElement);
      const casing = css.getPropertyValue('--bg-surface').trim() || '#12131a';
      const colourOf = (code) => {
        const n = /^L([1-8])$/.exec(code || '');
        return (n && css.getPropertyValue(`--line-${n[1]}`).trim()) || css.getPropertyValue('--status-estimated').trim() || '#f59e0b';
      };
      // Lines share streets (L6 and L8 run together through Parc Central): one
      // stripe width per line, widest underneath, so a shared street shows
      // every line's colour instead of only the last one drawn.
      const pathsByLine = new Map();
      for (const p of paths) {
        if (!pathsByLine.has(p.lineCode)) pathsByLine.set(p.lineCode, []);
        pathsByLine.get(p.lineCode).push(p);
      }
      const lineOrder = [...pathsByLine.keys()]
        .sort((a, b) => pathsByLine.get(b).length - pathsByLine.get(a).length);
      const widthOf = (code) => [8, 4, 2][Math.min(2, lineOrder.indexOf(code))];
      const style = { lineCap: 'round', lineJoin: 'round', interactive: false };
      this.gpsGapPathParts = new Map();
      const part = (p, layer, base) => {
        layer.gpsBase = base;
        if (!this.gpsGapPathParts.has(p.id)) this.gpsGapPathParts.set(p.id, []);
        this.gpsGapPathParts.get(p.id).push(layer.addTo(this.gpsGapPathLayer));
      };
      for (const p of paths) part(p, L.polyline(p.path, { ...style, color: casing, weight: widthOf(p.lineCode) + 4, opacity: 0.9 }), 0.9);
      for (const code of lineOrder) {
        for (const p of pathsByLine.get(code)) part(p, L.polyline(p.path, { ...style, color: colourOf(code), weight: widthOf(code), opacity: 0.95 }), 0.95);
      }
      // Where each bus's GPS came back.
      for (const p of paths) {
        part(p, L.circleMarker(p.path[p.path.length - 1], { radius: 5, color: casing, weight: 2, fillColor: colourOf(p.lineCode), fillOpacity: 1, interactive: false }), 1);
      }
      const note = detail && detail.querySelector('[data-gps-route]');
      if (note) {
        // One row per loss: which bus, when, how long, and the street it drove.
        const rows = (cell.gapIds || []).map(id => this.gpsGapPathCache.get(id)).filter(Boolean)
          .sort((a, b) => (b.lostTs || 0) - (a.lostTs || 0));
        const hhmm = ts => (Number.isFinite(ts) ? new Date(ts).toLocaleTimeString(this.locale(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit' }) : '');
        const drawn = p => Array.isArray(p.path) && p.lengthM >= 25;
        const what = p => (!Array.isArray(p.path) ? this.t('dades.gpsPathNotPlaced') : drawn(p) ? `${p.lengthM} m` : this.t('dades.gpsPathStopped'));
        const row = p => {
          const inner = `${this.lineChip(p.lineCode)}<span>${p.vehicleId ? `${this.esc(p.vehicleId)} · ` : ''}${this.esc(hhmm(p.lostTs))} · ${this.esc(this.fmtGapDuration(p.gapSec))}</span><b>${this.esc(what(p))}</b>`;
          return drawn(p) ? `<li><button type="button" data-gps-path="${p.id}">${inner}</button></li>` : `<li><span>${inner}</span></li>`;
        };
        const hint = paths.length
          ? this.t('dades.gpsPathHint')
          : (stood ? '' : this.t('dades.gpsPathNotFound'));
        note.innerHTML = rows.length
          ? `<ul class="gps-gaps-popup-paths">${rows.map(row).join('')}</ul>${hint ? `<p>${this.esc(hint)}</p>` : ''}`
          : failed
            ? `<p>${this.esc(this.t('dades.gpsPathLoadError'))}</p>`
            : `<p>${this.esc(this.t('dades.gpsPathNotFound'))}</p>`;
        // The rows name every line: the chip row above them would repeat it.
        const chips = detail.querySelector('.gps-gaps-popup-lines');
        if (chips) chips.hidden = rows.length > 0;
        this._gpsGapPathPicked = null;
        note.onclick = (e) => {
          const btn = e.target.closest('[data-gps-path]');
          if (!btn) return;
          const id = Number(btn.dataset.gpsPath);
          const on = this._gpsGapPathPicked === id ? null : id;
          this._gpsGapPathPicked = on;
          note.querySelectorAll('[data-gps-path]').forEach(b => b.classList.toggle('active', Number(b.dataset.gpsPath) === on));
          for (const [pid, layers] of this.gpsGapPathParts) {
            const shown = on === null || pid === on;
            for (const layer of layers) {
              layer.setStyle(layer instanceof L.CircleMarker
                ? { opacity: shown ? 1 : 0.12, fillOpacity: shown ? 1 : 0.12 }
                : { opacity: shown ? layer.gpsBase : 0.12 });
            }
          }
          if (on !== null) for (const layer of this.gpsGapPathParts.get(on) || []) layer.bringToFront();
        };
      }
      // Nothing covers the map now: fit the streets and the circle if any of
      // them is out of view.
      const map = this.gpsGapMap;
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
    },

    /**
     * Which buses lose GPS the most (app/geo.go): each against
     * the other buses on its lines, per 100 stops served. Far above its
     * colleagues on the same streets points at the bus's equipment; losing it
     * where the others lose it too points at coverage.
     */
    renderGpsGapBuses(data) {
      const block = document.getElementById('gps-gaps-buses-block');
      const list = document.getElementById('gps-gaps-buses');
      const foot = document.getElementById('gps-gaps-buses-foot');
      if (!block || !list) return;
      const buses = (data && data.buses) || [];
      block.hidden = !buses.length;
      if (!buses.length) return;
      const isRail = this.isGpsGapRailAgency((data && data.agency) || this.gpsGapAgency);
      const tags = {
        suspect: ['recurrent', this.t(isRail ? 'dades.gpsTrainTagSuspect' : 'dades.gpsBusTagSuspect')],
        watch: ['', this.t('dades.gpsBusTagWatch')],
        normal: ['calm', this.t('dades.gpsBusTagNormal')],
        few: ['calm', this.t('dades.gpsBusTagFew')]
      };
      list.innerHTML = buses.slice(0, 10).map(b => {
        const [cls, label] = tags[b.verdict] || tags.few;
        const lossWord = this.t(b.gaps === 1 ? 'dades.gpsLossOne' : 'dades.gpsLossMany');
        const facts = [
          `<strong>${b.gaps}</strong> ${this.esc(lossWord)}${b.visits ? this.esc(this.t('dades.gpsBusInStops', { visits: b.visits, per100: this.dec(b.per100) })) : ''}`,
          b.ratio !== null ? this.t('dades.gpsBusRatio', { ratio: this.esc(this.dec(b.ratio)) }) : '',
          this.esc(this.t(isRail ? 'dades.gpsTrainShared' : 'dades.gpsBusShared', { pct: b.sharedPct }))
        ].filter(Boolean).join(' · ');
        const on = this.gpsGapVehicle === b.vehicleId;
        const off = (data.hidden || []).includes(b.vehicleId);
        return `<li><button type="button" class="gps-bus-row${on ? ' active' : ''}${off ? ' is-hidden' : ''}" data-gps-bus="${this.esc(b.vehicleId)}" aria-pressed="${on}"${off ? ` title="${this.esc(this.t('dades.gpsBusHiddenTitle'))}"` : ''}>
          <span class="gps-bus-id" title="${this.esc(b.vehicleId)}">${this.esc(b.vehicleId)}</span>
          <span class="gps-bus-head">${b.lines.map(code => this.lineChip(code)).join('')}<span class="gps-gaps-popup-tag${cls ? ` ${cls}` : ''}">${this.esc(label)}</span></span>
          <span class="gps-bus-facts">${facts}</span>
        </button></li>`;
      }).join('');
      const fleet = (data && data.fleet) || {};
      if (foot) {
        foot.textContent = this.t(isRail ? 'dades.gpsTrainFoot' : 'dades.gpsBusFoot', { inService: fleet.inService || 0, withoutLoss: fleet.withoutLoss || 0 });
      }
    },

    fmtGapDuration(sec) {
      if (!Number.isFinite(sec)) return '--';
      const whole = Math.max(0, Math.round(sec));
      if (whole < 60) return `${whole} s`;
      const m = Math.floor(whole / 60);
      const s = whole % 60;
      return s ? `${m} min ${s} s` : `${m} min`;
    },

    /**
     * The minimum-losses slider runs from 1 to the busiest point of the loaded
     * answer, so its range follows the period, line and bus filters. A choice
     * above the new maximum is lowered to it; hidden while no point repeats.
     */
    syncGpsGapMin(cells) {
      const group = document.getElementById('gps-gaps-min-group');
      const input = document.getElementById('gps-gaps-min');
      const out = document.getElementById('gps-gaps-min-value');
      const max = cells.reduce((m, c) => Math.max(m, c.count || 0), 1);
      this.gpsGapMin = Math.min(Math.max(1, this.gpsGapMin || 1), max);
      if (!group || !input) return;
      group.hidden = max < 2;
      input.max = String(max);
      input.value = String(this.gpsGapMin);
      if (out) out.textContent = `${this.gpsGapMin}+`;
      input.setAttribute('aria-valuetext', this.t('dades.gpsMinAria', { n: this.gpsGapMin }));
    },

    renderGpsGaps(data, { fit = true, forceBuses = false } = {}) {
      const summary = document.getElementById('gps-gaps-summary');
      const list = document.getElementById('gps-gaps-list');
      const empty = document.getElementById('gps-gaps-empty');
      const map = this.ensureGpsGapMap();
      const isNewData = data !== this._gpsGapData;
      if (isNewData && this._gpsGapMinRaf !== null && this._gpsGapMinRaf !== undefined) {
        if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(this._gpsGapMinRaf);
        this._gpsGapMinRaf = null;
      }
      this.clearGpsGapSelection();
      if (!summary || !list || !empty) {
        if (this.gpsGapLayer) this.gpsGapLayer.clearLayers();
        this._gpsGapPool = null;
        this._gpsGapAppliedMin = null;
        this._gpsGapListCount = 0;
        this.gpsGapMarkers = [];
        this.gpsGapCells = [];
        return;
      }
      // The slider only refilters: the bus ranking and controls do not depend on it.
      if (forceBuses || isNewData) {
        this.renderGpsGapBuses(data);
        this.syncGpsGapControls(data);
      }
      this._gpsGapData = data;
      this.syncGpsGapMin(data && Array.isArray(data.cells) ? data.cells : []);

      if (!data) {
        if (this.gpsGapLayer) this.gpsGapLayer.clearLayers();
        this._gpsGapPool = null;
        this._gpsGapAppliedMin = null;
        this._gpsGapListCount = 0;
        this.gpsGapMarkers = [];
        this.gpsGapCells = [];
        summary.textContent = this.t('dades.gpsLoadError', { kept: '' });
        list.innerHTML = '';
        empty.textContent = this.t('dades.gpsNoDataShort');
        empty.hidden = false;
        return;
      }

      this._gpsGapShown = true;
      const isStopMode = data.signalMode === 'stop';
      const isRail = this.isGpsGapRailAgency((data && data.agency) || this.gpsGapAgency);
      const t = data.totals || {};
      const allCells = Array.isArray(data.cells) ? data.cells : [];
      const min = this.gpsGapMin || 1;
      const cells = min > 1 ? allCells.filter(c => c.count >= min) : allCells;
      const period = data.days === 1 ? this.t('dades.gpsPeriod24h') : this.t('dades.gpsPeriodLastDays', { n: data.days });
      const onLine = data.lineCode ? this.t('dades.gpsOnLine', { line: this.esc(data.lineCode) }) : '';
      const left = [];
      if (t.atTerminal) left.push(this.t('dades.gpsExcludedTerminal', { n: t.atTerminal }));
      if (t.feedWide) left.push(this.t('dades.gpsExcludedFeed', { n: t.feedWide }));
      const leftTxt = left.length ? this.t('dades.gpsExcludedText', { items: left.join(this.t('dades.gpsExcludedJoin')) }) : '';

      // The picked bus, as a chip that shows every bus again.
      const busChip = data.vehicleId
        ? `<button type="button" class="observatori-pill-btn active gps-bus-clear" data-gps-bus-clear aria-label="${this.esc(this.t('dades.gpsShowAllBusesAria'))}">${this.esc(this.t('dades.gpsBusChip', { id: data.vehicleId }))}</button> `
        : '';
      if (!t.mapped) {
        if (this.gpsGapLayer) this.gpsGapLayer.clearLayers();
        this._gpsGapPool = null;
        this._gpsGapAppliedMin = null;
        this._gpsGapListCount = 0;
        this.gpsGapMarkers = [];
        this.gpsGapCells = [];
        const onLineRaw = data.lineCode ? this.t('dades.gpsOnLine', { line: data.lineCode }) : '';
        summary.innerHTML = busChip + this.esc(this.t(isStopMode ? 'dades.gpsStopEmpty' : 'dades.gpsEmptySummary', { onLine: onLineRaw, period, left: leftTxt }));
        list.innerHTML = '';
        empty.textContent = this.t(isStopMode ? 'dades.gpsStopEmptyMap' : 'dades.gpsEmptyMap');
        empty.hidden = false;
        return;
      }
      empty.hidden = true;

      this.gpsGapCells = cells;
      this._gpsGapAppliedMin = min;
      const recurrent = allCells.filter(c => c.recurrent).length;
      // One bus: "recurrent" needs two buses, so say where instead.
      const picked = (data.buses || []).find(b => b.vehicleId === data.vehicleId);
      const busWhere = this.esc(this.t('dades.gpsBusWhere', {
        n: allCells.length,
        spots: this.t(allCells.length === 1 ? 'dades.gpsSpotOne' : 'dades.gpsSpotMany'),
        shared: picked ? this.t('dades.gpsBusWhereShared', { pct: picked.sharedPct }) : ''
      }));
      summary.innerHTML = busChip + (data.vehicleId
        ? this.t('dades.gpsSummaryBus', { mapped: t.mapped, onLine, period: this.esc(period), median: this.esc(this.fmtGapDuration(t.medianGapSec)) })
        : this.t(isStopMode ? 'dades.gpsStopSummaryAll' : (isRail ? 'dades.gpsSummaryAllRail' : 'dades.gpsSummaryAll'), { mapped: t.mapped, onLine, period: this.esc(period), vehicles: t.vehicles, median: this.esc(this.fmtGapDuration(t.medianGapSec)) }))
        + (data.vehicleId ? busWhere : recurrent
          ? this.t('dades.gpsRecurrentShare', { share: t.recurrentShare, n: recurrent, word: this.esc(this.t(recurrent === 1 ? 'dades.gpsRecurrentOne' : 'dades.gpsRecurrentMany')) })
          : this.esc(this.t('dades.gpsNoRecurrent')))
        + this.esc(leftTxt)
        + (min > 1
          ? this.esc(cells.length === 1
            ? this.t('dades.gpsSliderSingle', { min, total: allCells.length })
            : this.t('dades.gpsSliderMany', { shown: cells.length, min, total: allCells.length }))
          : '')
        + ((data.hidden || []).length
          ? this.esc(this.t('dades.gpsHiddenNote', {
            n: data.hidden.length,
            word: this.t(isRail ? (data.hidden.length === 1 ? 'dades.gpsTrainOne' : 'dades.gpsTrainMany') : (data.hidden.length === 1 ? 'dades.gpsBusOne' : 'dades.gpsBusMany')),
            ids: data.hidden.join(', ')
          }))
          : '');

      // The list first: the map column stretches to its height, so the map is
      // sized and fitted after it.
      list.innerHTML = cells.slice(0, 8).map((c, i) => `
        <li>
          <button type="button" class="gps-gaps-item" data-gps-cell="${i}">
            <span class="gps-gaps-rank${c.recurrent ? ' recurrent' : ''}">${i + 1}</span>
            <span class="gps-gaps-item-main">
              <strong>${c.stopName ? this.esc(this.t('dades.gpsNearStop', { stop: c.stopName })) : this.esc(this.t('dades.gpsListNoNearStop'))}</strong>
              <span>${c.lines.map(code => this.lineChip(code)).join(' ')} ${c.vehicles} ${this.esc(this.t(isStopMode ? (c.vehicles === 1 ? 'dades.gpsStopTripOne' : 'dades.gpsStopTripMany') : (isRail ? (c.vehicles === 1 ? 'dades.gpsTrainOne' : 'dades.gpsTrainMany') : (c.vehicles === 1 ? 'dades.gpsBusOne' : 'dades.gpsBusMany'))))} · ${this.esc(this.t('dades.gpsListMedian', { val: this.fmtGapDuration(c.medianGapSec) }))}</span>
            </span>
            <span class="gps-gaps-item-count">${c.count}<small>${this.esc(this.t(c.count === 1 ? 'dades.gpsLossOne' : 'dades.gpsLossMany'))}</small></span>
          </button>
        </li>`).join('');

      const listCount = Math.min(cells.length, 8);
      const listCountChanged = listCount !== this._gpsGapListCount;
      this._gpsGapListCount = listCount;

      if (map && this.gpsGapLayer) {
        const isNewPool = !this._gpsGapPool || this._gpsGapPool.data !== data || this._gpsGapPool.map !== map || this._gpsGapPool.layer !== this.gpsGapLayer;
        if (isNewPool) {
          this.gpsGapLayer.clearLayers();
          const entries = allCells.map((c) => {
            const marker = L.circleMarker([c.lat, c.lon], {
              radius: Math.min(26, 6 + 4 * Math.sqrt(c.count)),
              ...this.gpsGapMarkerStyle(c, false)
            });
            marker.on('click', (e) => {
              L.DomEvent.stopPropagation(e);
              const idx = this.gpsGapCells ? this.gpsGapCells.indexOf(c) : -1;
              if (idx >= 0) this.selectGpsGapCell(idx);
            });
            return { cell: c, marker, lines: [], visible: false };
          });
          const orphanLines = [];
          // Straight from where the signal went to where it came back: the bus
          // drove the street in between with no GPS (skipped in per-stop mode).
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
          this._gpsGapPool = { data, map, layer: this.gpsGapLayer, entries, orphanLines, orphanVisible: false };
        }

        const pool = this._gpsGapPool;
        let anyShown = false;
        const showOrphans = min <= 1;
        if (showOrphans !== pool.orphanVisible) {
          for (const line of pool.orphanLines) {
            if (showOrphans) this.gpsGapLayer.addLayer(line);
            else this.gpsGapLayer.removeLayer(line);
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
              for (const line of entry.lines) this.gpsGapLayer.addLayer(line);
              anyShown = true;
            }
          } else if (entry.visible) {
            for (const line of entry.lines) this.gpsGapLayer.removeLayer(line);
            this.gpsGapLayer.removeLayer(entry.marker);
            entry.visible = false;
          }
        }

        this.gpsGapMarkers = new Array(visibleEntries.length);
        // Smallest first, so the busiest points are drawn on top.
        for (let i = visibleEntries.length - 1; i >= 0; i--) {
          const entry = visibleEntries[i];
          this.gpsGapMarkers[i] = entry.marker;
          if (!entry.visible) {
            this.gpsGapLayer.addLayer(entry.marker);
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
        this.gpsGapMarkers = [];
      }

    },

    focusGpsGapCell(i) {
      const marker = this.gpsGapMarkers[i];
      if (!marker || !this.gpsGapMap) return;
      document.getElementById('gps-gaps-map')?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
      this.gpsGapMap.setView(marker.getLatLng(), 16);
      this.selectGpsGapCell(i);
    }
  });
})();
