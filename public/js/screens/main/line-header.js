/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  updateHeaderBrand(lData) {
    const code = lData.code || lData.id || 'C-10';
    const mapTitle = document.getElementById('map-line-title');
    if (mapTitle) {
      mapTitle.textContent = window.TransitUtils.t('map.lineTitle', { code });
    }
  },

  renderLineBanner(lData) {
    const badge = document.getElementById('active-line-badge');
    const city = document.getElementById('active-line-city-name');
    const title = document.getElementById('active-line-title');

    const code = lData.code || lData.id || 'C-10';
    const color = lData.color || '#009485';
    const calTag = lData.calendarInfo?.calendarTag || lData.serviceStatus?.calendarTag || '';

    if (badge) {
      badge.textContent = code;
      badge.style.background = color;
      badge.style.color = window.TransitUtils?.contrastInk
        ? window.TransitUtils.contrastInk(color, lData.textColor)
        : this.getContrastColor(color, lData.textColor);
    }

    if (city) {
      const agencyName = lData.agency || window.TransitUtils.t('banner.agency');
      const text = calTag ? `${agencyName} • 📅 ${calTag}` : agencyName;
      if (lData.operatorWebsite) {
        city.innerHTML = `${this.esc(text)} • <a href="${this.safeUrl(lData.operatorWebsite)}" target="_blank" rel="noopener noreferrer" class="line-website-link" title="${this.esc(window.TransitUtils.t('banner.pdfTitle'))}">${this.esc(window.TransitUtils.t('banner.pdfLink'))}</a>`;
      } else {
        city.textContent = text;
      }
    }

    if (title) {
      const name = lData.name || '';
      if (!name || name.toLowerCase() === code.toLowerCase()) {
        title.textContent = code;
      } else if (name.toLowerCase().startsWith(code.toLowerCase())) {
        title.textContent = name;
      } else {
        title.textContent = `${code} — ${name}`;
      }
    }

    // Render 24h Delay & Reliability Telemetry Metric
    this.renderLineDelayStats(lData);
  },

  async renderLineDelayStats(lData) {
    const pillEl = document.getElementById('line-stat-pill');
    const delayValEl = document.getElementById('line-stat-delay-val');
    const avgValEl = document.getElementById('line-stat-avg-val');
    const statsContainer = document.getElementById('line-selector-stats');
    if (!delayValEl) return;

    if (statsContainer) {
      statsContainer._currentLineQuery = lData?.code || lData?.id || this.activeLineId || '';
      statsContainer._currentAgencyId = lData?.agencyId || '';
      if (!statsContainer._boundClick) {
        statsContainer._boundClick = true;
        statsContainer.addEventListener('click', () => {
          this.openJournalismModal(24, statsContainer._currentLineQuery, statsContainer._currentAgencyId);
        });
        statsContainer.addEventListener('keydown', (e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            this.openJournalismModal(24, statsContainer._currentLineQuery, statsContainer._currentAgencyId);
          }
        });
      }
    }

    let stats = lData?.delayStats || null;
    // A rail catalog entry's id is its bare code ("L6"), which is Mataró's L6:
    // address it by its lineRef.
    const lId = lData?.lineRef || lData?.id || lData?.code || this.activeLineId;
    if (!lId) return;

    if (!stats) {
      this._lineStatsCache = this._lineStatsCache || new Map();
      const cacheKey = String(lId).toLowerCase();
      const cached = this._lineStatsCache.get(cacheKey);
      if (cached && (Date.now() - cached.at) < 5 * 60 * 1000) {
        stats = cached.stats;
      } else {
        try {
          const res = await fetch(`/api/line/${encodeURIComponent(lId)}/stats`).then(r => r.json());
          // Discard stale response if the user switched lines while fetching
          if (String(this.activeLineId || '').toLowerCase() !== cacheKey) return;
          stats = (res.success && res.stats) ? res.stats : null;
          this._lineStatsCache.set(cacheKey, { at: Date.now(), stats });
        } catch {
          // Silently continue
        }
      }
    }

    // A share of a handful of stop visits is noise, and no data is not 0 %:
    // below LINE_STATS_MIN_VISITS the page says "--" rather than "0%".
    const LINE_STATS_MIN_VISITS = 20;
    const visits = stats ? Number(stats.totalVisits ?? stats.totalSamples ?? 0) || 0 : 0;
    const enough = visits >= LINE_STATS_MIN_VISITS;
    const latePct = enough && typeof stats.latePct === 'number' ? stats.latePct : null;
    const avgDelay = enough && typeof stats.avgDelayMins === 'number' ? `${stats.avgDelayMins} min` : '-- min';

    delayValEl.textContent = latePct === null ? '--' : `${latePct}%`;
    if (avgValEl) avgValEl.textContent = avgDelay;

    if (pillEl) {
      pillEl.classList.remove('moderate', 'severe');
      pillEl.title = enough ? '' : window.TransitUtils.t('banner.lowData', { n: visits });
      if (latePct !== null && latePct > 25) {
        pillEl.classList.add('severe');
      } else if (latePct !== null && latePct > 10) {
        pillEl.classList.add('moderate');
      }
    }
  },

  async maybeAutoPickActiveDirection(lId, currentDir, lData, lineMeta) {
    const countActive = (buses) => (Array.isArray(buses) ? buses.filter(b => b && !b.stale).length : 0);
    if (countActive(lData?.activeBuses) > 0) return;
    const dirs = (lineMeta?.directions || lData?.directions || [])
      .map(d => (d && d.dirId !== undefined ? String(d.dirId) : null))
      .filter((d, i, arr) => d !== null && d !== 'both' && arr.indexOf(d) === i);
    const others = dirs.filter(d => d !== String(currentDir));
    if (others.length === 0) return;

    const results = await Promise.all(others.map(async (otherDir) => {
      try {
        const res = await fetch(`/api/line/${encodeURIComponent(lId)}?direction=${otherDir}`).then(r => r.json());
        if (res && res.success && res.data) {
          this.setLineCache(`${lId}_${otherDir}`, res.data);
          return { dir: otherDir, count: countActive(res.data.activeBuses) };
        }
      } catch {
        // ignore probe error
      }
      return { dir: otherDir, count: 0 };
    }));

    if (this.activeLineId !== String(lId) || this.activeDirection !== String(currentDir)) return;
    const activeOthers = results.filter(r => r.count > 0);
    if (activeOthers.length === 1) {
      this.switchDirection(activeOthers[0].dir, { auto: true });
    }
  },

  getDirectionsForLine(lineId, lineData) {
    if (lineData && Array.isArray(lineData.directions) && lineData.directions.length > 0) {
      return lineData.directions;
    }
    const meta = this.availableLines.find(l => String(l.id) === String(lineId));
    if (meta && Array.isArray(meta.directions) && meta.directions.length > 0) {
      return meta.directions;
    }

    return [];
  },

  localizeDirName(name) {
    if (!name || typeof name !== 'string') return name || '';
    const m = /^Cap a\s+(.+)$/i.exec(name.trim());
    if (m) {
      return window.TransitUtils.t('rail.toward', { name: m[1] }, `Cap a ${m[1]}`);
    }
    return name;
  },

  renderDirectionButtons(directions, currentDir) {
    const container = document.getElementById('direction-toggle-group');
    const toolbarContainer = document.getElementById('stops-card-dir-toolbar');
    const cardPillsContainer = document.getElementById('stops-card-dir-pills');

    const resolvedDirs = (directions && directions.length > 0) 
      ? directions 
      : this.getDirectionsForLine(this.activeLineId, this.activeLineData);

    if (container) {
      if (!resolvedDirs || resolvedDirs.length === 0) {
        container.innerHTML = `
          <button type="button" class="btn-direction active" data-dir-id="1">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="m9 18 6-6-6-6"/></svg>
            <span>${this.esc(window.TransitUtils.t('line.singleDir'))}</span>
          </button>
        `;
      } else {
        let html = resolvedDirs.map((d, i) => {
          const dirId = String(d.dirId || d.id);
          const isActive = dirId === String(currentDir);
          const label = this.localizeDirName(d.name);
          return `
            <button type="button" class="btn-direction ${isActive ? 'active' : ''}" data-dir-id="${dirId}" title="${this.esc(label)}">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="${i === 0 ? 'm9 18 6-6-6-6' : 'm15 18-6-6 6-6'}"/></svg>
              <span>${this.esc(label)}</span>
            </button>
          `;
        }).join('');

        const isBothActive = String(currentDir) === 'both';
        html += `
          <button type="button" class="btn-direction ${isBothActive ? 'active' : ''}" data-dir-id="both" title="${this.esc(window.TransitUtils.t('line.bothTitle'))}">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="17 1 21 5 17 9"/><path d="M3 11V9a4 4 0 0 1 4-4h14"/><polyline points="7 23 3 19 7 15"/><path d="M21 13v2a4 4 0 0 1-4 4H3"/></svg>
            <span>${this.esc(window.TransitUtils.t('line.both'))}</span>
          </button>
        `;

        container.innerHTML = html;
      }
    }

    if (toolbarContainer) {
      if (!resolvedDirs || resolvedDirs.length === 0) {
        toolbarContainer.style.display = 'none';
        toolbarContainer.innerHTML = '';
      } else {
        let tabsHtml = resolvedDirs.map((d, i) => {
          const dirId = String(d.dirId || d.id);
          const isActive = dirId === String(currentDir);
          const icon = i === 0 ? '➔' : '⬅';
          const label = this.localizeDirName(d.name);
          return `
            <button type="button" class="btn-stops-dir-tab ${isActive ? 'active' : ''}" data-dir-id="${dirId}" title="${this.esc(window.TransitUtils.t('line.stopsOfDir', { name: label }))}">
              <span>${icon} ${this.esc(label)}</span>
            </button>
          `;
        }).join('');

        const isBothActive = String(currentDir) === 'both';
        tabsHtml += `
          <button type="button" class="btn-stops-dir-tab ${isBothActive ? 'active' : ''}" data-dir-id="both" title="${this.esc(window.TransitUtils.t('line.stopsBothTitle'))}">
            <span>⇄ ${this.esc(window.TransitUtils.t('line.both'))}</span>
          </button>
        `;

        toolbarContainer.style.display = 'flex';
        toolbarContainer.innerHTML = tabsHtml;
      }
    }

    if (cardPillsContainer) {
      cardPillsContainer.innerHTML = '';
    }
  }
  });
})();
