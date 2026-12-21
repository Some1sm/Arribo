/* global TransitApp */
(() => {
  'use strict';

  function parseValidCoords(stop) {
    if (!stop) return null;
    const rawLat = stop.lat ?? stop.latitude;
    const rawLon = stop.lon ?? stop.longitude;
    if (rawLat === null || rawLat === undefined || rawLat === '' || rawLon === null || rawLon === undefined || rawLon === '') {
      return null;
    }
    const lat = Number(rawLat);
    const lon = Number(rawLon);
    if (!Number.isFinite(lat) || !Number.isFinite(lon) || (lat === 0 && lon === 0)) return null;
    return { lat, lon };
  }

  Object.assign(TransitApp.prototype, {
  rtSourceKey(key) {
    return window.TransitUtils?.isRailLineId?.(this.activeLineId) ? `${key}Rail` : key;
  },

  async inspectStop(stopId, stopName, stopSeq = null, dirId = null) {
    this._inspectArgs = [stopId, stopName, stopSeq, dirId];
    this._resolvedStopDirection = dirId ? String(dirId) : null;
    const modal = document.getElementById('stop-modal-backdrop');
    const titleEl = document.getElementById('modal-stop-title');
    const subEl = document.getElementById('modal-stop-subtitle');
    const listEl = document.getElementById('modal-departures-list');
    const countBadge = document.getElementById('modal-departures-count-badge');
    const setTargetBtn = document.getElementById('modal-set-target-btn');
    
    const prevBtn = document.getElementById('modal-prev-stop-btn');
    const prevName = document.getElementById('modal-prev-stop-name');
    const nextBtn = document.getElementById('modal-next-stop-btn');
    const nextName = document.getElementById('modal-next-stop-name');
    const seqBadge = document.getElementById('modal-stop-seq-badge');

    if (!modal) return;

    let stopsList = this.allStops || [];
    let currIndex = -1;

    if (stopSeq !== null && stopSeq !== undefined && Number.isInteger(stopSeq) && stopSeq >= 1 && stopSeq <= stopsList.length) {
      currIndex = stopSeq - 1;
    } else {
      currIndex = stopsList.findIndex(s => String(s.id || s.mouteStopId || s.code) === String(stopId));
    }

    if (currIndex === -1 && this.availableLines) {
      for (const line of this.availableLines) {
        for (const dir of (line.directions || [])) {
          const idx = (dir.stops || []).findIndex(s => String(s.id || s.mouteStopId || s.code) === String(stopId));
          if (idx !== -1) {
            stopsList = dir.stops;
            currIndex = idx;
            // Remember which direction owns this stop so that in 'ambdós'
            // mode the departures fetch targets the correct direction.
            this._resolvedStopDirection = String(dir.dirId || dir.id || '');
            break;
          }
        }
        if (currIndex !== -1) break;
      }
    }

    const totalStops = stopsList.length;
    const currStop = currIndex >= 0 ? stopsList[currIndex] : null;

    const displayName = stopName || currStop?.name || window.TransitUtils.t('stop.fallbackName');
    const displayCode = stopId || currStop?.code || currStop?.id || '--';

    if (titleEl) titleEl.textContent = displayName;
    if (subEl) subEl.textContent = window.TransitUtils.t('inspect.codeId', { code: displayCode });

    const initialStopMeta = {
      name: stopName || currStop?.name || '',
      lat: currStop?.lat ?? currStop?.latitude,
      lon: currStop?.lon ?? currStop?.longitude
    };
    this.syncModalFooterActions(stopId, initialStopMeta, currStop);
    this.loadModalHubConnections(currStop, stopId);

    // SWR Cache Lookup for Instant 0ms Rendering
    const stopCacheKey = `${this.activeLineId}_${this.activeDirection}_${stopId}`;
    const cachedEntry = this.stopDeparturesCache.get(stopCacheKey);

    if (cachedEntry && cachedEntry.data) {
      // 0ms Instant Optimistic Render from memory cache
      this.renderModalDepartures(cachedEntry.data, stopId, currIndex, stopsList);
    } else {
      if (countBadge) countBadge.innerHTML = '<span class="loading-spinner-inline loading-spinner-inline--xs"></span>';
      if (listEl) listEl.innerHTML = `<div class="departures-loading-placeholder"><span class="loading-spinner-inline"></span> ${this.esc(window.TransitUtils.t('stop.loadDepartures'))}</div>`;
    }

    if (seqBadge) {
      seqBadge.textContent = currIndex >= 0 ? window.TransitUtils.t('inspect.seq', { n: currIndex + 1, total: totalStops }) : window.TransitUtils.t('stop.fallbackName');
    }

    let prevStop = null;
    let prevSeq = null;
    let nextStop = null;
    let nextSeq = null;

    if (totalStops > 1 && currIndex >= 0) {
      // Find previous distinct stop
      for (let i = 1; i < totalStops; i++) {
        const pIdx = (currIndex - i + totalStops) % totalStops;
        const cand = stopsList[pIdx];
        if (cand && String(cand.id || cand.mouteStopId || cand.code) !== String(stopId)) {
          prevStop = cand;
          prevSeq = pIdx + 1;
          break;
        }
      }

      // Find next distinct stop
      for (let i = 1; i < totalStops; i++) {
        const nIdx = (currIndex + i) % totalStops;
        const cand = stopsList[nIdx];
        if (cand && String(cand.id || cand.mouteStopId || cand.code) !== String(stopId)) {
          nextStop = cand;
          nextSeq = nIdx + 1;
          break;
        }
      }
    }

    if (prevBtn && prevName) {
      if (prevStop) {
        prevBtn.disabled = false;
        prevName.textContent = prevStop.name;
        prevBtn.onclick = (e) => {
          e.preventDefault();
          const pId = prevStop.id || prevStop.mouteStopId || prevStop.code;
          this.inspectStop(pId, prevStop.name, prevSeq);
          const prevCoords = window.TransitUtils.parseCoordPair(prevStop.lat, prevStop.lon);
          if (prevCoords) this.mapController.focusTargetStop(prevCoords.lat, prevCoords.lon);
        };
      } else {
        prevBtn.disabled = true;
        prevName.textContent = window.TransitUtils.t('inspect.start');
        prevBtn.onclick = null;
      }
    }

    if (nextBtn && nextName) {
      if (nextStop) {
        nextBtn.disabled = false;
        nextName.textContent = nextStop.name;
        nextBtn.onclick = (e) => {
          e.preventDefault();
          const nId = nextStop.id || nextStop.mouteStopId || nextStop.code;
          this.inspectStop(nId, nextStop.name, nextSeq);
          const nextCoords = window.TransitUtils.parseCoordPair(nextStop.lat, nextStop.lon);
          if (nextCoords) this.mapController.focusTargetStop(nextCoords.lat, nextCoords.lon);
        };
      } else {
        nextBtn.disabled = true;
        nextName.textContent = window.TransitUtils.t('inspect.end');
        nextBtn.onclick = null;
      }
    }

    this._openModalBackdrop(modal, null, { onClose: () => this.closeStopModal() });

    if (setTargetBtn) {
      setTargetBtn.onclick = () => {
        this.setTargetStop(stopId);
        this.closeStopModal();
      };
    }

    const favBtn = document.getElementById('modal-toggle-fav-btn');
    const footerFavBtn = document.getElementById('modal-footer-fav-btn');
    const updateFavBtnState = () => {
      const isFav = this.isFavoriteStop(stopId);
      if (favBtn) {
        favBtn.classList.toggle('is-favorite', isFav);
        const starIcon = favBtn.querySelector('#modal-star-icon') || favBtn.querySelector('.star-icon');
        const starLabel = favBtn.querySelector('#modal-star-label') || favBtn.querySelector('.star-label');
        if (starIcon) starIcon.textContent = isFav ? '⭐' : '☆';
        if (starLabel) starLabel.textContent = window.TransitUtils.t('fav.label');
        favBtn.setAttribute('title', window.TransitUtils.t(isFav ? 'modal.favRemoveTitle' : 'modal.favAddTitle'));
      }
      if (footerFavBtn) {
        footerFavBtn.classList.toggle('is-favorite', isFav);
        const footerIcon = footerFavBtn.querySelector('#modal-footer-fav-icon') || footerFavBtn.querySelector('.fav-action-icon');
        const footerText = footerFavBtn.querySelector('#modal-footer-fav-text');
        if (footerIcon) footerIcon.textContent = isFav ? '⭐' : '☆';
        if (footerText) footerText.textContent = isFav ? window.TransitUtils.t('fav.label') : window.TransitUtils.t('modal.favAddText');
        footerFavBtn.setAttribute('title', window.TransitUtils.t(isFav ? 'modal.favRemoveTitle' : 'modal.favAddTitle'));
      }
    };

    updateFavBtnState();

    const handleFavToggle = (e) => {
      e.preventDefault();
      this.toggleFavoriteStop(stopId, displayName, this.activeLineId ? [this.activeLineId] : []);
      updateFavBtnState();
    };

    if (favBtn) {
      favBtn.onclick = handleFavToggle;
    }
    if (footerFavBtn) {
      footerFavBtn.onclick = handleFavToggle;
    }

    // Silent background fetch / SWR revalidation
    this._inspectStopReq ||= this._createRequest();
    const reqSeq = (this._inspectStopSeq = (this._inspectStopSeq || 0) + 1);
    const reqStopId = String(stopId);
    const reqLineId = this.activeLineId;
    this._activeInspectStopId = reqStopId;

    const isCurrentInspect = () => (
      this._inspectStopSeq === reqSeq &&
      this._activeInspectStopId === reqStopId &&
      modal.classList.contains('active')
    );

    try {
      let fetchDirection = this.activeDirection || '0';
      if (String(fetchDirection) === 'both' && this._resolvedStopDirection) {
        fetchDirection = this._resolvedStopDirection;
      }
      const endpoint = this.activeLineId
        ? `/api/line/${encodeURIComponent(this.activeLineId)}/stop/${encodeURIComponent(stopId)}/departures?direction=${fetchDirection}`
        : `/api/mataro/stop/${encodeURIComponent(stopId)}/departures`;
      const res = await this._inspectStopReq.json(endpoint);

      if (!isCurrentInspect()) return;

      // A rail station whose timetable cannot be read: say so, rather than
      // an error or an empty board, which would read as "no trains".
      if (!(res.success && res.data) && window.TransitUtils?.isRailLineId?.(reqLineId)) {
        if (listEl) listEl.innerHTML = `<p class="rail-departures-note">${this.esc(window.TransitUtils.t('inspect.railError'))}</p>`;
        if (countBadge) countBadge.textContent = '—';
        return;
      }

      if (res.success && res.data) {
        // Save to cache for subsequent 0ms opens (bounded LRU-style, cap 50)
        if (this.stopDeparturesCache.size >= 50) {
          const oldestKey = this.stopDeparturesCache.keys().next().value;
          if (oldestKey !== undefined) this.stopDeparturesCache.delete(oldestKey);
        }
        this.stopDeparturesCache.set(stopCacheKey, { ts: Date.now(), data: res.data });

        // Modal is still open and displaying this exact stop and request generation
        this.renderModalDepartures(res.data, stopId, currIndex, stopsList);
      }
    } catch (e) {
      if (e?.name === 'AbortError') return;
      if (!isCurrentInspect()) return;
      console.error('Stop departures fetch error:', e);
      if (!cachedEntry && listEl) {
        listEl.innerHTML = `<div class="modal-departures-error">${this.esc(window.TransitUtils.t('inspect.fetchError'))}</div>`;
      }
    }
  },

  syncModalFooterActions(stopId, stopObj = null, currStop = null) {
    const inspectName = String(this._inspectArgs?.[0]) === String(stopId) ? (this._inspectArgs?.[1] || '') : '';
    const resolvedName = stopObj?.name || currStop?.name || inspectName || '';
    const alarmName = resolvedName || window.TransitUtils.t('stop.fallbackName');
    const coords = parseValidCoords(stopObj) || parseValidCoords(currStop);

    const mapsLink = document.getElementById('modal-maps-link');
    if (mapsLink) {
      if (coords) {
        mapsLink.href = `https://www.google.com/maps/search/?api=1&query=${coords.lat},${coords.lon}`;
      } else {
        const query = encodeURIComponent((resolvedName || 'Mataró') + ' Mataró');
        mapsLink.href = `https://www.google.com/maps/search/?api=1&query=${query}`;
      }
    }

    const planLink = document.getElementById('modal-plan-from-link');
    if (planLink) {
      planLink.href = `/plan?from=${encodeURIComponent(resolvedName)}`;
      planLink.title = resolvedName
        ? window.TransitUtils.t('stop.planFrom', { name: resolvedName })
        : window.TransitUtils.t('stop.planTitle');
    }

    const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
    const alarmBtnText = document.getElementById('modal-alarm-btn-text');
    if (alarmBtn && alarmBtnText) {
      const isAlarmActive = Boolean(this.activeProximityAlarm && this.activeProximityAlarm.stopId === String(stopId));
      alarmBtn.classList.toggle('active', isAlarmActive);
      alarmBtnText.textContent = isAlarmActive ? window.TransitUtils.t('modal.alarmOn') : window.TransitUtils.t('modal.alarmOff');
      alarmBtn.onclick = (e) => {
        e.preventDefault();
        this.toggleProximityAlarm({
          id: String(stopId),
          name: alarmName,
          lat: coords?.lat,
          lon: coords?.lon
        });
      };
    }
  },

  renderModalDepartures(data, stopId, currIndex, stopsList) {
    const listEl = document.getElementById('modal-departures-list');
    const countBadge = document.getElementById('modal-departures-count-badge');
    if (!listEl) return;

    const deps = data?.departures || [];
    const stopObj = data?.stop || {};
    const currStop = (currIndex >= 0 && stopsList) ? stopsList[currIndex] : null;

    if (countBadge) countBadge.textContent = window.TransitUtils.t(deps.length === 1 ? 'dep.countOne' : 'dep.count', { n: deps.length });

    this.syncModalFooterActions(stopId, stopObj, currStop);

    if (this._hubLookupPending && parseValidCoords(stopObj)) {
      this._hubLookupPending = false;
      this.loadModalHubConnections(stopObj, stopId);
    }

    if (deps.length === 0) {
      listEl.innerHTML = `<div class="modal-departures-empty">${this.esc(window.TransitUtils.t('modal.none'))}</div>`;
      return;
    }

    const stopSeq = currStop?.seq || (currIndex >= 0 ? currIndex + 1 : null);

    listEl.innerHTML = this.buildDepartureRowsHtml(deps, {
      stopSeq,
      stopId,
      showLineBadge: true,
      fallbackLineId: ''
    });
  },

  closeStopModal() {
    this._inspectStopSeq = (this._inspectStopSeq || 0) + 1;
    this._activeInspectStopId = null;
    this._hubLookupPending = false;
    this._inspectStopReq?.cancel();
    this._hubConnSeq = (this._hubConnSeq || 0) + 1;
    this._hubConnReq?.cancel();
    this._closeModalBackdrop(document.getElementById('stop-modal-backdrop'));
  },

  async loadModalHubConnections(currStop, stopId) {
    const box = document.getElementById('modal-hub-connections');
    if (!box) {
      this._hubLookupPending = false;
      this._hubConnSeq = (this._hubConnSeq || 0) + 1;
      this._hubConnReq?.cancel();
      return;
    }
    box.hidden = true;
    box.innerHTML = '';
    const coords = parseValidCoords(currStop);
    if (!coords) {
      this._hubLookupPending = true;
      this._hubConnSeq = (this._hubConnSeq || 0) + 1;
      this._hubConnReq?.cancel();
      return;
    }
    this._hubLookupPending = false;
    const { lat, lon } = coords;
    const reqSeq = (this._hubConnSeq = (this._hubConnSeq || 0) + 1);
    this._hubConnReq ||= this._createRequest();
    const exclude = this.activeLineId ? `&excludeLineId=${encodeURIComponent(this.activeLineId)}` : '';
    try {
      const data = await this._hubConnReq.json(`/api/hub/connections?lat=${lat.toFixed(6)}&lon=${lon.toFixed(6)}&radius=180${exclude}`);
      if (this._hubConnSeq !== reqSeq) return;
      const conns = Array.isArray(data?.connections) ? data.connections : [];
      if (conns.length === 0) return;

      const visible = conns.slice(0, 12);
      const COLLAPSED_LIMIT = 3;
      const hasOverflow = visible.length > COLLAPSED_LIMIT;
      box.classList.remove('is-expanded');

      const header = document.createElement('div');
      header.className = 'modal-hub-header';
      const heading = document.createElement('div');
      heading.className = 'modal-hub-heading';
      heading.textContent = `⇄ ${window.TransitUtils.t('modal.hubConnections')} (${conns.length})`;
      header.appendChild(heading);

      const pillsId = 'modal-hub-pills';

      if (hasOverflow) {
        const extraCount = visible.length - COLLAPSED_LIMIT;
        const expandLabel = window.TransitUtils.t('modal.hubToggleExpand', { count: extraCount });
        const collapseLabel = window.TransitUtils.t('modal.hubToggleCollapse');
        const syncDisclosure = (btn, expanded) => {
          if (window.__ArriboShared?.syncDisclosureButton) {
            window.__ArriboShared.syncDisclosureButton(btn, {
              expanded,
              expandLabel,
              collapseLabel,
              controlsId: pillsId
            });
          } else {
            const label = expanded ? collapseLabel : expandLabel;
            btn.setAttribute('aria-expanded', String(expanded));
            btn.setAttribute('aria-label', label);
            btn.setAttribute('title', label);
            btn.setAttribute('aria-controls', pillsId);
          }
        };
        const toggleBtn = document.createElement('button');
        toggleBtn.type = 'button';
        toggleBtn.className = 'modal-hub-toggle';
        syncDisclosure(toggleBtn, false);
        const countSpan = document.createElement('span');
        countSpan.className = 'modal-hub-toggle-count';
        countSpan.textContent = `+${extraCount}`;
        toggleBtn.appendChild(countSpan);
        if (typeof toggleBtn.insertAdjacentHTML === 'function') {
          toggleBtn.insertAdjacentHTML('beforeend', '<svg class="modal-hub-toggle-chevron" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg>');
        }
        toggleBtn.addEventListener('click', () => {
          const expanded = box.classList.toggle('is-expanded');
          syncDisclosure(toggleBtn, expanded);
          countSpan.hidden = expanded;
        });
        header.appendChild(toggleBtn);
      }

      const pills = document.createElement('div');
      pills.id = pillsId;
      pills.className = 'modal-hub-pills';

      visible.forEach((c, idx) => {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = idx >= COLLAPSED_LIMIT ? 'modal-hub-pill modal-hub-pill--extra' : 'modal-hub-pill';
        const distTxt = Number.isFinite(Number(c.distanceMeters)) ? ` · ${Math.round(Number(c.distanceMeters))} m` : '';
        btn.title = `${c.agency || ''} — ${c.stopName || ''}${distTxt}`;

        const badge = document.createElement('span');
        badge.className = 'modal-hub-pill-code';
        badge.textContent = c.code || c.lineId;
        const bg = c.color || '#0ea5e9';
        badge.style.background = bg;
        badge.style.color = window.TransitUtils?.contrastInk?.(bg, c.textColor) || '#ffffff';

        const meta = document.createElement('span');
        meta.className = 'modal-hub-pill-meta';
        meta.textContent = c.agency || '';

        btn.appendChild(badge);
        btn.appendChild(meta);
        btn.addEventListener('click', () => {
          this.closeStopModal();
          if (c.lineId) {
            const focusTarget = c.stopId || c.stopName || null;
            this.pendingFocusStopId = focusTarget ? String(focusTarget) : null;
            this.switchLine(c.lineId, null);
          }
        });
        pills.appendChild(btn);
      });

      box.appendChild(header);
      box.appendChild(pills);
      box.hidden = false;
    } catch (err) {
      if (err?.name === 'AbortError') return;
      // Non-critical enhancement; ignore network errors.
    }
  }
  });
})();
