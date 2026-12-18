(function (global) {
  'use strict';

  Object.assign((global.TransitStopFeatures = global.TransitStopFeatures || {}), {
    async loadNearbyStops(lat, lon, label, radius = 800) {
      const fmtRadius = global.TransitStopFeatures.formatZoneRadius;
      const rad = Math.max(100, Math.min(10000, Math.round(Number(radius) || 800)));
      const baseLabel = label || global.TransitUtils.t('stopFeat.nearbyDefault', null, 'A prop');
      const resolvedLabel = `${baseLabel} · ${fmtRadius(rad)}`;
      const section = document.getElementById('landing-nearby-section');
      const titleEl = document.getElementById('nearby-zone-title');
      const grid = document.getElementById('landing-nearby-grid');
      if (!section || !grid) return;

      this.activeNearbyZone = { lat, lon, radius: rad, baseLabel, label: resolvedLabel };
      if (titleEl) titleEl.textContent = resolvedLabel;
      section.style.display = 'block';
      section.scrollIntoView({ behavior: 'smooth', block: 'start' });

      grid.innerHTML = `
        <div class="u-grid-span-full u-state-box">
          <span class="loading-spinner-inline loading-spinner-inline--md"></span>
          <div>${this.esc(window.TransitUtils.t('stopFeat.loadingNearby', null, 'Cercant parades properes i horaris en directe...'))}</div>
        </div>
      `;

      this.nearbyRequest ||= new window.TransitRequest();
      try {
        const res = await this.nearbyRequest.json(`/api/stops/nearby?lat=${lat}&lon=${lon}&radius=${rad}&limit=24`);
        const stops = res?.stops || [];

        if (stops.length === 0) {
          grid.innerHTML = `
            <div class="nearby-empty-card">
              <div class="nearby-empty-icon">🚏</div>
              <div class="nearby-empty-title">${this.esc(window.TransitUtils.t('stopFeat.noneNearbyTitle', { r: fmtRadius(rad) }, `Cap parada dins de ${fmtRadius(rad)}`))}</div>
              <div class="nearby-empty-hint">${this.esc(window.TransitUtils.t('stopFeat.noneNearbyHint', null, 'Amplia el radi o tria un altre punt al mapa per consultar les parades.'))}</div>
            </div>
          `;
          return;
        }

        this.currentNearbyStops = stops;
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
              <span class="nearby-lines-summary-label">${this.esc(global.TransitUtils.t('zones.linesInArea', { n: uniqueLines.size }, `${uniqueLines.size} línies a l'àrea:`))}</span>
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
            : '<span class="line-badge-sm line-badge-sm--default">Bus</span>';

          const arrivalsHtml = (s.departures && s.departures.length > 0)
            ? s.departures.map(d => {
                const lineCode = d.lineId ? `L${String(d.lineId).replace(/^L/i, '')}` : 'Bus';
                const minsAway = d.minutesAway !== undefined && d.minutesAway !== null ? d.minutesAway : null;
                const minsText = minsAway !== null
                  ? (minsAway <= 0 ? global.TransitUtils.t('common.now', null, 'Ara') : (minsAway === 1 ? '1 min' : `${minsAway} min`))
                  : (d.departureTime || '--:--');

                return `
                  <div class="landing-fav-arrival-pill">
                    <span><strong>${this.esc(lineCode)}</strong> ${this.esc(window.TransitUtils.t('stopFeat.towards', null, 'cap a'))} ${this.esc((d.destination || window.TransitUtils.t('common.destination', null, 'Destí')).replace(/^Cap a\s+/i, ''))}</span>
                    <strong class="${minsAway !== null && minsAway <= 3 ? 'u-text-live' : 'u-text-primary'}">${this.esc(minsText)}</strong>
                  </div>
                `;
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
            </div>
          `;
        }).join('');
      } catch (err) {
        if (err.name === 'AbortError') return;
        console.error('Nearby stops fetch error:', err);
        grid.innerHTML = `<div class="nearby-error-msg">${this.esc(window.TransitUtils.t('stopFeat.nearbyError', null, 'Error en carregar les parades properes.'))}</div>`;
      }
    }
  });
})(window);
