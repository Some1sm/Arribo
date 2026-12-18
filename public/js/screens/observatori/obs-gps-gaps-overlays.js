/**
 * Observatori GPS signal-loss hotspot overlays (passes verdicts and silent-street polylines).
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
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
          const res = await fetch(`/api/analytics/gps-gaps/passes?days=${encodeURIComponent(this.gpsGapDays)}&ids=${encodeURIComponent(ids.join(','))}`).then(r => r.json());
          data = res && res.success ? res : null;
        } catch {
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
          const res = await fetch(`/api/analytics/gps-gaps/paths?ids=${encodeURIComponent(ids.join(','))}`).then(r => r.json());
          failed = !(res && res.success);
          for (const p of (res && res.paths) || []) {
            this.gpsGapPathCache.set(p.id, p);
            if (this.gpsGapPathCache.size > 200) {
              this.gpsGapPathCache.delete(this.gpsGapPathCache.keys().next().value);
            }
          }
        } catch {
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
    }
  });
})();
