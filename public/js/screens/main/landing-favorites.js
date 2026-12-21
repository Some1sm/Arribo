/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  syncLandingLineFavButtons() {
    for (const btn of document.querySelectorAll('#landing-lines-container .btn-line-card-fav[data-fav-line-id]')) {
      const id = btn.getAttribute('data-fav-line-id');
      const isFav = this.isFavoriteLine(id);
      const label = window.TransitUtils.t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
      btn.classList.toggle('is-favorite', isFav);
      btn.setAttribute('aria-pressed', String(isFav));
      btn.setAttribute('title', label);
      btn.setAttribute('aria-label', label);
      btn.textContent = isFav ? '★' : '☆';
    }
  },

  updateActiveLineFavButton() {
    const btn = document.getElementById('btn-active-line-fav');
    const icon = document.getElementById('active-line-star-icon');
    const label = document.getElementById('active-line-star-label');
    if (!btn) return;
    const isFav = this.isFavoriteLine(this.activeLineId);
    const tip = window.TransitUtils.t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
    btn.classList.toggle('is-favorite', isFav);
    btn.setAttribute('aria-pressed', String(isFav));
    btn.setAttribute('title', tip);
    btn.setAttribute('aria-label', tip);
    if (icon) icon.textContent = isFav ? '★' : '☆';
    if (label) label.textContent = window.TransitUtils.t('fav.label');
  },

  renderLandingFavoriteLines() {
    const section = document.getElementById('landing-favorite-lines-section');
    const grid = document.getElementById('landing-favorite-lines-grid');
    const badge = document.getElementById('fav-lines-count-badge');
    if (!section || !grid) return;

    if (!this.favoriteLines || this.favoriteLines.length === 0) {
      section.hidden = true;
      grid.innerHTML = '';
      if (badge) badge.textContent = window.TransitUtils.t('landing.favLinesCountZero');
      return;
    }

    section.hidden = false;
    if (badge) {
      badge.textContent = window.TransitUtils.t(this.favoriteLines.length === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: this.favoriteLines.length });
    }
    this.ensureLandingDisruptions?.();

    grid.innerHTML = this.favoriteLines.map(fav => {
      const liveMeta = this.catalogLine?.(fav.id) || this.railCatalogLine?.(fav.id) || fav;
      const openId = liveMeta.lineRef || fav.id;
      const code = liveMeta.code || fav.code || fav.id;
      const name = liveMeta.name || fav.name || code;
      const agency = liveMeta.agency || fav.agency || '';
      const sub = liveMeta.mode || (liveMeta.directions ? window.TransitUtils.t('common.directions', { n: liveMeta.directions.length }) : '');
      const liveCount = this.getFavoriteLineLiveCount ? this.getFavoriteLineLiveCount(fav, liveMeta) : null;
      const alertCount = this.getFavoriteLineDisruptionsCount ? this.getFavoriteLineDisruptionsCount(fav, liveMeta) : 0;
      const livePill = (typeof liveCount === 'number' && liveCount > 0)
        ? `<span class="fav-line-live-pill"><span class="fav-line-live-dot" aria-hidden="true"></span>${this.esc(window.TransitUtils.t(liveCount === 1 ? 'fav.liveOne' : 'fav.liveMany', { n: liveCount }))}</span>`
        : '';
      const alertPill = alertCount > 0
        ? `<span class="fav-line-alert-pill"><span aria-hidden="true">⚠️</span>${this.esc(window.TransitUtils.t(alertCount === 1 ? 'fav.alertOne' : 'fav.alertMany', { n: alertCount }))}</span>`
        : '';
      const statusRow = (livePill || alertPill) ? `<span class="fav-line-status-row">${livePill}${alertPill}</span>` : '';
      return `
        <div class="landing-line-card landing-fav-line-card" data-line-id="${this.esc(openId)}">
          <button type="button" class="landing-line-card-main" data-line-id="${this.esc(openId)}" title="${this.esc(window.TransitUtils.t('landing.followLine', { code }))}">
            <span class="landing-line-badge"${this.lineAttr(liveMeta)}>${this.esc(code)}</span>
            <span class="landing-line-info">
              <span class="landing-line-title">${this.esc(name)}</span>
              <span class="landing-line-operator">
                ${agency ? `<span>${this.esc(agency)}</span>` : ''}
                ${agency && sub ? '<span>•</span>' : ''}
                ${sub ? `<span>${this.esc(sub)}</span>` : ''}
              </span>
              ${statusRow}
            </span>
          </button>
          <button type="button" class="btn-fav-remove btn-fav-line-remove" data-fav-line-id="${this.esc(fav.id)}" title="${this.esc(window.TransitUtils.t('landing.favRemove'))}" aria-label="${this.esc(window.TransitUtils.t('landing.favRemove'))}">&times;</button>
          <span class="landing-line-arrow" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
          </span>
        </div>
      `;
    }).join('');
  },

  resolveFavoriteStopLines(stop) {
    const mataro = [];
    const external = [];
    const seenExt = new Set();
    for (const l of (stop?.lines || [])) {
      const rawId = String((typeof l === 'object' && l !== null) ? (l.id || l.lineRef || l.code || '') : (l ?? '')).trim();
      if (!rawId) continue;
      const meta = this.catalogLine?.(rawId) || this.railCatalogLine?.(rawId) || (typeof l === 'object' && l !== null ? l : null);
      const lineRef = String(meta?.lineRef || rawId).trim();
      if (lineRef.includes(':')) {
        if (!seenExt.has(lineRef)) {
          seenExt.add(lineRef);
          external.push({ lineRef, meta: meta || { id: lineRef, code: lineRef.split(':').pop() } });
        }
      } else {
        mataro.push(lineRef);
      }
    }
    return { mataro, external };
  },

  renderLandingFavorites({ reuseCache = false, fetchMissing = false } = {}) {
    const section = document.getElementById('landing-favorites-section');
    const grid = document.getElementById('landing-favorites-grid');
    const badge = document.getElementById('fav-stops-count-badge');
    if (!section || !grid) return;

    if (!this.favoriteStops || this.favoriteStops.length === 0) {
      if (this._favArrivalsCache) this._favArrivalsCache.clear();
      this.cancelFavArrivalBatchRequests();
      section.hidden = false;
      section.classList?.remove('u-hidden');
      section.style.display = 'block';
      if (badge) badge.textContent = window.TransitUtils.t('landing.favCountZero');
      grid.innerHTML = this.renderFavoritesOnboardingCard ? this.renderFavoritesOnboardingCard() : '';
      return;
    }

    const activeFavIds = new Set(this.favoriteStops.map(s => String(s.id)));
    if (this._favArrivalsCache) {
      for (const cachedId of this._favArrivalsCache.keys()) {
        if (!activeFavIds.has(cachedId)) this._favArrivalsCache.delete(cachedId);
      }
    }

    section.hidden = false;
    section.classList?.remove('u-hidden');
    section.style.display = 'block';
    if (badge) badge.textContent = window.TransitUtils.t(this.favoriteStops.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: this.favoriteStops.length });

    const totalFavs = this.favoriteStops.length;
    grid.innerHTML = this.favoriteStops.map((stop, idx) => {
      const linePills = (stop.lines && stop.lines.length > 0)
        ? stop.lines.map(l => {
          const rawId = String((typeof l === 'object' && l !== null) ? (l.id || l.code || '') : (l ?? ''));
          const meta = this.catalogLine?.(rawId) || this.railCatalogLine?.(rawId) || (typeof l === 'object' ? l : null);
          const rawCode = (meta?.code || (typeof l === 'object' ? l?.code : '') || rawId);
          const displayCode = String(rawCode).includes(':') ? String(rawCode).split(':').pop() : String(rawCode);
          return `<span class="line-badge landing-fav-line-badge"${this.lineAttr(meta || { id: rawId })}>${this.esc(displayCode)}</span>`;
        }).join('')
        : '<span class="line-badge landing-fav-line-badge">L1..L8</span>';

      const { external: extLines } = this.resolveFavoriteStopLines(stop);
      const primaryExtLineId = extLines.length > 0 ? extLines[0].lineRef : '';
      const lineIdAttr = primaryExtLineId ? ` data-line-id="${this.esc(primaryExtLineId)}"` : '';
      const aliasBadge = this.renderFavStopAliasBadge ? this.renderFavStopAliasBadge(stop) : '';
      const aliasEditor = this.renderFavStopAliasEditor ? this.renderFavStopAliasEditor(stop) : '';
      const isEditing = this._editingFavAliasStopId === String(stop.id);
      const cardName = (this.getFavStopAliasLabel && this.getFavStopAliasLabel(stop)) || stop.name;
      const upLabel = window.TransitUtils.t('fav.moveUpAria', { name: cardName });
      const downLabel = window.TransitUtils.t('fav.moveDownAria', { name: cardName });
      const aliasLabel = window.TransitUtils.t('fav.editAliasAria', { name: stop.name });
      const reorderBtns = totalFavs > 1
        ? `<button type="button" class="btn-fav-action btn-fav-move-up" data-stop-id="${this.esc(stop.id)}" data-fav-move="up" ${idx === 0 ? 'disabled' : ''} title="${this.esc(upLabel)}" aria-label="${this.esc(upLabel)}">↑</button><button type="button" class="btn-fav-action btn-fav-move-down" data-stop-id="${this.esc(stop.id)}" data-fav-move="down" ${idx === totalFavs - 1 ? 'disabled' : ''} title="${this.esc(downLabel)}" aria-label="${this.esc(downLabel)}">↓</button>`
        : '';

      return `
        <div class="landing-fav-card" data-stop-id="${this.esc(stop.id)}" data-stop-name="${this.esc(stop.name)}"${lineIdAttr}>
          <div class="landing-fav-card-header">
            <button type="button" class="landing-fav-card-main" data-stop-id="${this.esc(stop.id)}" data-stop-name="${this.esc(stop.name)}"${lineIdAttr}>
              ${aliasBadge}
              <span class="landing-fav-title">${this.esc(stop.name)}</span>
              <span class="landing-fav-code">${this.esc(window.TransitUtils.t('landing.favCode', { code: stop.code || stop.id }))}</span>
            </button>
            <div class="landing-fav-card-actions">
              ${reorderBtns}
              <button type="button" class="btn-fav-action btn-fav-alias-toggle ${isEditing ? 'is-active' : ''}" data-stop-id="${this.esc(stop.id)}" aria-expanded="${isEditing}" title="${this.esc(aliasLabel)}" aria-label="${this.esc(aliasLabel)}">🏷️</button>
              <button type="button" class="btn-fav-remove" data-stop-id="${this.esc(stop.id)}" title="${this.esc(window.TransitUtils.t('landing.favRemove'))}" aria-label="${this.esc(window.TransitUtils.t('landing.favRemove'))}">&times;</button>
            </div>
          </div>
          ${aliasEditor}
          <div class="landing-fav-lines">${linePills}</div>
          <div class="landing-fav-arrivals" id="fav-arrivals-${this.esc(stop.id)}">
            <div class="u-text-xs u-text-muted u-flex-center u-gap-xs">
              <span class="loading-spinner-inline loading-spinner-inline--xs"></span> ${this.esc(window.TransitUtils.t('landing.favLoading'))}
            </div>
          </div>
        </div>
      `;
    }).join('');

    if (reuseCache) {
      const missingIds = [];
      for (const stop of this.favoriteStops) {
        const stopId = String(stop.id);
        const cached = this._favArrivalsCache?.get(stopId);
        if (cached) {
          this.renderFavArrivals(stop.id, cached);
        } else {
          missingIds.push(stopId);
        }
      }
      if (fetchMissing && missingIds.length > 0) {
        this.fetchAndRenderFavArrivalsBatch(missingIds);
      } else if (missingIds.length === 0) {
        this.cancelFavArrivalBatchRequests();
      }
    } else {
      this.fetchAndRenderFavArrivalsBatch(this.favoriteStops.map(stop => stop.id));
    }
  },

  renderFavArrivals(stopId, cached) {
    const el = document.getElementById(`fav-arrivals-${stopId}`);
    if (!el || !cached) return;

    if (cached.status === 'error') {
      el.innerHTML = `<div class="u-text-xs u-text-muted">${this.esc(window.TransitUtils.t('fav.fallback'))}</div>`;
      return;
    }

    const deps = cached.departures || [];
    if (deps.length === 0) {
      el.innerHTML = `<div class="u-text-xs u-text-muted">${this.esc(window.TransitUtils.t('fav.none'))}</div>`;
      return;
    }

    const topDeps = deps.slice(0, 4);
    el.innerHTML = topDeps.map(d => {
      const rawLineId = d.lineId ? String(d.lineId) : '';
      const isExternal = rawLineId.includes(':');
      const lineMeta = isExternal
        ? (this.catalogLine?.(rawLineId) || this.railCatalogLine?.(rawLineId) || null)
        : null;
      const lineCode = d.lineCode
        || (isExternal
          ? (lineMeta?.code || rawLineId.split(':').pop())
          : (rawLineId ? `L${rawLineId.replace(/^L/i, '')}` : 'Bus'));
      const lineObj = isExternal
        ? lineMeta
        : this.availableLines?.find(l => String(l.id) === rawLineId || String(l.code) === lineCode);
      const lineColor = lineObj?.color || d.lineColor || '#0ea5e9';
      const lineTextColor = lineObj?.textColor || d.lineTextColor || d.textColor || null;
      const contrastColor = window.TransitUtils?.contrastInk
        ? window.TransitUtils.contrastInk(lineColor, lineTextColor)
        : this.getContrastColor(lineColor, lineTextColor);

      const minsAway = d.minutesAway !== undefined && d.minutesAway !== null ? d.minutesAway : null;
      const minsText = minsAway !== null
        ? (minsAway <= 0 ? window.TransitUtils.t('common.now') : (minsAway === 1 ? '1 min' : `${minsAway} min`))
        : (d.departureTime || '--:--');

      const rawDelay = d.delayMins !== undefined && d.delayMins !== null ? Number(d.delayMins) : Number(d.delayMinutes);
      const delayMins = Number.isFinite(rawDelay) ? Math.round(rawDelay) : 0;
      let delayBadge = '';
      if (d.isRealTime) {
        const rawText = String(d.delayBadgeText || '').replace(/^[🟢⏱️⚠️]\s*/, '').trim();
        if (d.delayStatus === 'regulating' || d.isRegulating || rawText.toLowerCase().includes('regulaci') || (d.delayBadgeText && d.delayBadgeText.includes('⏱️'))) {
          delayBadge = `<span class="fav-status-badge status-regulation">${this.esc(window.TransitUtils.t('fav.regulation'))}</span>`;
        } else if (delayMins > 3 || rawText.toLowerCase().includes('retard')) {
          delayBadge = `<span class="fav-status-badge status-delay">+${delayMins > 0 ? delayMins : 4}m</span>`;
        } else if (delayMins > 0) {
          delayBadge = `<span class="fav-status-badge status-ontime">+${delayMins}m</span>`;
        } else {
          delayBadge = `<span class="fav-status-badge status-ontime">${this.esc(window.TransitUtils.t('dep.onTime'))}</span>`;
        }
      } else if (d.isEstimated) {
        const estText = window.TransitUtils.t('dep.estUpstreamTag');
        delayBadge = `<span class="fav-status-badge status-estimated">${this.esc(delayMins > 0 ? `${estText} +${delayMins}m` : estText)}</span>`;
      } else {
        delayBadge = `<span class="fav-status-badge status-scheduled">${this.esc(window.TransitUtils.t('fav.scheduled'))}</span>`;
      }

      const cleanDest = (d.destination || window.TransitUtils.t('common.destination')).replace(/^Cap a\s+/i, '').trim();

      return `
        <div class="landing-fav-arrival-pill">
          <div class="fav-arrival-route">
            <span class="fav-line-chip" style="background:${this.esc(lineColor)}; color:${this.esc(contrastColor)};">${this.esc(lineCode)}</span>
            <span class="fav-dest-text" title="${this.esc(cleanDest)}">${this.esc(cleanDest)}</span>
          </div>
          ${delayBadge}
          <span class="fav-countdown-badge ${minsAway !== null && minsAway <= 1 ? 'countdown-now' : ''}">${this.esc(minsText)}</span>
        </div>
      `;
    }).join('');
  },

  cancelFavArrivalBatchRequests() {
    this._favArrivalBatchSeq = (this._favArrivalBatchSeq || 0) + 1;
    if (this._favArrivalBatchReqs) {
      for (const req of this._favArrivalBatchReqs.values()) req.cancel();
      this._favArrivalBatchReqs.clear();
    }
  },

  async fetchAndRenderFavArrivalsBatch(stopIds, { cancelExisting = true } = {}) {
    const uniqueIds = [];
    const seen = new Set();
    for (const rawId of stopIds || []) {
      const id = String(rawId ?? '').trim();
      if (!id || seen.has(id)) continue;
      if (!document.getElementById(`fav-arrivals-${id}`)) continue;
      seen.add(id);
      uniqueIds.push(id);
    }

    if (cancelExisting) {
      this.cancelFavArrivalBatchRequests();
    } else {
      this._favArrivalBatchSeq = (this._favArrivalBatchSeq || 0) + 1;
    }

    if (uniqueIds.length === 0) return;

    if (!this._favArrivalsCache) this._favArrivalsCache = new Map();
    this._favArrivalBatchReqs ||= new Map();

    const batchSeq = this._favArrivalBatchSeq;
    const favById = new Map((this.favoriteStops || []).map(s => [String(s.id).trim(), s]));
    const mataroIds = [];
    const externalStops = [];
    const mixedStopIds = new Set();

    for (const id of uniqueIds) {
      const stop = favById.get(id);
      const { mataro, external } = this.resolveFavoriteStopLines(stop);
      if (external.length > 0) {
        externalStops.push({ id, external });
        if (mataro.length > 0) {
          mataroIds.push(id);
          mixedStopIds.add(id);
        }
      } else {
        mataroIds.push(id);
      }
    }

    const compareDeps = (a, b) => {
      const am = (a?.minutesAway !== undefined && a?.minutesAway !== null && Number.isFinite(Number(a.minutesAway)))
        ? Number(a.minutesAway)
        : Infinity;
      const bm = (b?.minutesAway !== undefined && b?.minutesAway !== null && Number.isFinite(Number(b.minutesAway)))
        ? Number(b.minutesAway)
        : Infinity;
      if (am !== bm) return am - bm;
      return String(a?.expectedIso || a?.departureTime || '').localeCompare(String(b?.expectedIso || b?.departureTime || ''));
    };

    const isActiveFav = (stopId) => (
      this._favArrivalBatchSeq === batchSeq &&
      (this.favoriteStops || []).some(s => String(s.id) === stopId)
    );

    const writeEntry = (stopId, entry) => {
      if (!isActiveFav(stopId)) return;
      this._favArrivalsCache.set(stopId, entry);
      this.renderFavArrivals(stopId, entry);
    };

    const mixedMataroResults = new Map();
    const mixedMataroPromises = new Map();

    const batchSize = 50;
    const chunks = [];
    for (let i = 0; i < mataroIds.length; i += batchSize) {
      chunks.push(mataroIds.slice(i, i + batchSize));
    }

    const tasks = chunks.map((chunk, chunkIdx) => {
      const reqKey = `${batchSeq}:${chunkIdx}`;
      const req = this._createRequest();
      this._favArrivalBatchReqs.set(reqKey, req);
      const promise = (async () => {
        try {
          const res = await req.json(`/api/mataro/stops/departures?stopIds=${encodeURIComponent(chunk.join(','))}`);
          if (this._favArrivalBatchSeq !== batchSeq) return;
          const batchData = res?.data && typeof res.data === 'object' ? res.data : {};
          for (const stopId of chunk) {
            const stopData = batchData[stopId];
            const entry = (!stopData || stopData.error)
              ? { status: 'error', departures: [] }
              : { status: 'ok', departures: stopData.departures || [] };
            if (mixedStopIds.has(stopId)) {
              mixedMataroResults.set(stopId, entry);
            } else {
              writeEntry(stopId, entry);
            }
          }
        } catch (err) {
          if (err?.name === 'AbortError') return;
          if (this._favArrivalBatchSeq !== batchSeq) return;
          for (const stopId of chunk) {
            const entry = { status: 'error', departures: [] };
            if (mixedStopIds.has(stopId)) {
              mixedMataroResults.set(stopId, entry);
            } else {
              writeEntry(stopId, entry);
            }
          }
        } finally {
          if (this._favArrivalBatchReqs?.get(reqKey) === req) {
            this._favArrivalBatchReqs.delete(reqKey);
          }
        }
      })();
      for (const stopId of chunk) {
        if (mixedStopIds.has(stopId)) mixedMataroPromises.set(stopId, promise);
      }
      return promise;
    });

    const MAX_CONCURRENT_EXT = 4;
    let activeExt = 0;
    const extQueue = [];
    const runBoundedExt = (fn) => new Promise((resolve) => {
      const start = () => {
        activeExt += 1;
        Promise.resolve(fn()).then(resolve).finally(() => {
          activeExt -= 1;
          if (extQueue.length > 0) extQueue.shift()();
        });
      };
      if (activeExt < MAX_CONCURRENT_EXT) start();
      else extQueue.push(start);
    });

    for (const { id: stopId, external } of externalStops) {
      tasks.push((async () => {
        const lineResults = await Promise.all(external.map(({ lineRef, meta }) => runBoundedExt(async () => {
          if (this._favArrivalBatchSeq !== batchSeq) return { aborted: true, ok: false, departures: [] };
          const reqKey = `${batchSeq}:ext:${stopId}:${lineRef}`;
          const req = this._createRequest();
          this._favArrivalBatchReqs.set(reqKey, req);
          try {
            const res = await req.json(`/api/line/${encodeURIComponent(lineRef)}/stop/${encodeURIComponent(stopId)}/departures?direction=both`);
            if (res?.success && res?.data && !res.data.error) {
              const fallbackCode = meta?.code || lineRef.split(':').pop();
              const rawDeps = Array.isArray(res.data.departures) ? res.data.departures : [];
              const tagged = rawDeps.map(d => ({
                ...d,
                lineId: d.lineId || lineRef,
                lineCode: d.lineCode || fallbackCode,
                lineColor: d.lineColor || meta?.color || null,
                lineTextColor: d.lineTextColor || meta?.textColor || null
              }));
              return { ok: true, departures: tagged };
            }
            return { ok: false, departures: [] };
          } catch (err) {
            if (err?.name === 'AbortError') return { aborted: true, ok: false, departures: [] };
            return { ok: false, departures: [] };
          } finally {
            if (this._favArrivalBatchReqs?.get(reqKey) === req) {
              this._favArrivalBatchReqs.delete(reqKey);
            }
          }
        })));

        if (this._favArrivalBatchSeq !== batchSeq) return;
        if (lineResults.some(r => r.aborted)) return;

        let anyOk = lineResults.some(r => r.ok);
        const merged = [];
        for (const r of lineResults) {
          if (r.ok && r.departures.length > 0) merged.push(...r.departures);
        }

        if (mixedStopIds.has(stopId)) {
          await mixedMataroPromises.get(stopId);
          if (this._favArrivalBatchSeq !== batchSeq) return;
          const mataroEntry = mixedMataroResults.get(stopId);
          if (mataroEntry?.status === 'ok') {
            anyOk = true;
            if (Array.isArray(mataroEntry.departures) && mataroEntry.departures.length > 0) {
              merged.push(...mataroEntry.departures);
            }
          }
        }

        merged.sort(compareDeps);
        writeEntry(stopId, { status: anyOk ? 'ok' : 'error', departures: merged });
      })());
    }

    await Promise.all(tasks);
  }
  });
})();
