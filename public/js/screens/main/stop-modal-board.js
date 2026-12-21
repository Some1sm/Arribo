/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  shareStop(stop, opts = {}) {
    const s = stop || this.getCurrentTargetStop?.() || {};
    const stopId = String(s.id || s.code || s.mouteStopId || '').trim();
    const stopName = s.name || window.TransitUtils.t('stop.fallbackName');
    const lineId = String(opts.lineId || this.activeLineId || '').trim();
    const dir = opts.direction ?? this.activeDirection ?? '';
    const lineCode = this.activeLineData?.code || (lineId ? (/^\d+$/.test(lineId) ? `L${lineId}` : lineId) : '');
    const origin = window.location.origin || `${window.location.protocol}//${window.location.host}`;
    const params = new URLSearchParams();
    if (dir !== '' && dir !== null && dir !== undefined) params.set('dir', String(dir));
    if (stopId) params.set('stop', stopId);
    const qs = params.toString();
    const shareUrl = lineId ? `${origin}${window.location.pathname}#l${lineId}${qs ? `?${qs}` : ''}` : `${origin}${window.location.pathname}`;
    const etaPart = opts.nextEta ? ` — ${opts.nextEta}` : '';
    const shareText = window.TransitUtils.t('share.stopText', { stop: stopName, line: lineCode || 'Arribo!', eta: etaPart });
    return window.TransitUtils.shareContent({
      title: `Arribo! — ${stopName}${lineCode ? ` (${lineCode})` : ''}`,
      text: shareText,
      url: shareUrl,
      clipboardText: `${shareText} ${shareUrl}`,
      button: opts.button || null,
      sharedMessage: window.TransitUtils.t('share.stopShared'),
      copiedMessage: window.TransitUtils.t('share.stopCopied'),
      copyFn: (txt, msg) => this.copyToClipboard(txt, msg),
      onToast: (msg) => this.showToast(msg)
    });
  },

  _cancelHubLineDeps() {
    if (Array.isArray(this._modalHubDepsReqs)) {
      this._modalHubDepsReqs.forEach(r => r?.cancel?.());
    }
    this._modalHubDepsReqs = [];
  },

  _syncModalActionLinks(stopObj, deps = []) {
    const s = stopObj || {};
    const mapsLink = document.getElementById('modal-maps-link');
    if (mapsLink && (s.lat || s.lon || s.lat === 0 || s.lon === 0 || s.name)) {
      mapsLink.href = window.TransitUtils.buildWalkingMapsUrl(s);
    }
    const planFrom = document.getElementById('modal-plan-from-link');
    if (planFrom) {
      planFrom.href = window.TransitUtils.buildPlanHandoffUrl('from', s);
      if (s.name) planFrom.title = window.TransitUtils.t('action.departFromStopTitle', { name: s.name });
    }
    const planTo = document.getElementById('modal-plan-to-link');
    if (planTo) {
      planTo.href = window.TransitUtils.buildPlanHandoffUrl('to', s);
      if (s.name) planTo.title = window.TransitUtils.t('action.directionsToStopTitle', { name: s.name });
    }
    const shareBtn = document.getElementById('modal-share-btn');
    if (shareBtn) {
      const next = Array.isArray(deps) ? deps[0] : null;
      const nextEta = next ? (Number.isFinite(Number(next.minutesAway)) ? `${next.minutesAway} min` : (next.departureTime || '')) : '';
      shareBtn.onclick = (e) => {
        e.preventDefault();
        this.shareStop?.(s, { nextEta, button: shareBtn });
      };
    }
  },

  setModalLineFilter(lineId) {
    if (!this._modalBoard) return;
    this._modalBoard.filterLineId = lineId ? String(lineId) : 'all';
    this._renderModalLineFilters();
    this._renderModalBoard();
  },

  _renderModalLineFilters() {
    const bar = document.getElementById('modal-line-filters');
    const board = this._modalBoard;
    if (!bar || !board) return;
    if (!board.hubLines || board.hubLines.length === 0) {
      bar.hidden = true;
      bar.innerHTML = '';
      return;
    }
    const active = board.filterLineId || 'all';
    const items = [{ lineId: 'all', code: window.TransitUtils.t('modal.allLines'), color: '', textColor: '' }];
    if (board.primaryLine?.lineId) items.push(board.primaryLine);
    for (const c of board.hubLines) {
      if (c.lineId && !items.some(x => String(x.lineId).toLowerCase() === String(c.lineId).toLowerCase())) {
        items.push({ lineId: String(c.lineId), code: c.code || c.lineId, color: c.color || '#0ea5e9', textColor: c.textColor || '' });
      }
    }
    bar.innerHTML = '';
    for (const item of items) {
      const btn = document.createElement('button');
      btn.type = 'button';
      const isSelected = String(active).toLowerCase() === String(item.lineId).toLowerCase();
      btn.className = `modal-line-filter-pill${isSelected ? ' active' : ''}`;
      btn.dataset.lineFilter = item.lineId;
      btn.setAttribute('aria-pressed', isSelected ? 'true' : 'false');
      if (item.color) {
        const dot = document.createElement('span');
        dot.className = 'modal-hub-pill-code';
        dot.textContent = item.code;
        dot.style.background = item.color;
        dot.style.color = window.TransitUtils?.contrastInk?.(item.color, item.textColor) || '#ffffff';
        btn.appendChild(dot);
      } else {
        btn.textContent = item.code;
      }
      btn.addEventListener('click', () => this.setModalLineFilter(item.lineId));
      bar.appendChild(btn);
    }
    bar.hidden = false;
  },

  _renderModalBoard() {
    const board = this._modalBoard;
    const listEl = document.getElementById('modal-departures-list');
    const countBadge = document.getElementById('modal-departures-count-badge');
    const partialNote = document.getElementById('modal-partial-note');
    if (!board || !listEl) return;

    const groups = [];
    if (board.primaryDeps.length > 0) {
      groups.push({
        lineId: board.primaryLine.lineId,
        lineCode: board.primaryLine.code,
        color: board.primaryLine.color,
        textColor: board.primaryLine.textColor,
        departures: board.primaryDeps
      });
    }
    for (const c of board.hubLines) {
      const deps = board.hubDepsByLine.get(String(c.lineId));
      if (Array.isArray(deps) && deps.length > 0) {
        groups.push({ lineId: String(c.lineId), lineCode: c.code || c.lineId, color: c.color || '#0ea5e9', textColor: c.textColor || '', departures: deps });
      }
    }
    const allMerged = window.TransitUtils.sortAndMergeStopDepartures(groups);
    const filter = String(board.filterLineId || 'all').toLowerCase();
    const filtered = filter === 'all'
      ? allMerged
      : allMerged.filter(d => String(d._filterLineId || d.lineId || '').toLowerCase() === filter);

    if (countBadge) countBadge.textContent = window.TransitUtils.t(filtered.length === 1 ? 'dep.countOne' : 'dep.count', { n: filtered.length });
    if (partialNote) {
      if (board.failedLines.length > 0) {
        partialNote.textContent = window.TransitUtils.t('modal.partialError', { lines: board.failedLines.join(', ') });
        partialNote.hidden = false;
      } else {
        partialNote.hidden = true;
        partialNote.textContent = '';
      }
    }
    if (filtered.length === 0) {
      listEl.innerHTML = `<div class="modal-departures-empty">${this.esc(window.TransitUtils.t('modal.none'))}</div>`;
      return;
    }
    const currStop = (board.currIndex >= 0 && board.stopsList) ? board.stopsList[board.currIndex] : board.currStop;
    const stopSeq = currStop?.seq || (board.currIndex >= 0 ? board.currIndex + 1 : null);
    listEl.innerHTML = this.buildDepartureRowsHtml(filtered, { stopSeq, stopId: board.stopId, showLineBadge: true, fallbackLineId: '' });
    this.applyBadgeColors?.(listEl);
  },

  async _fetchHubLineDepartures(conns, reqSeq) {
    const board = this._modalBoard;
    if (!board || !Array.isArray(conns) || conns.length === 0) return;
    this._cancelHubLineDeps();
    const queue = conns.filter(c => c && c.lineId && c.stopId).slice(0, 8);
    const workers = Math.min(3, queue.length);
    const reqs = Array.from({ length: workers }, () => this._createRequest());
    this._modalHubDepsReqs = reqs;
    let idx = 0;
    const worker = async (req) => {
      while (idx < queue.length) {
        const c = queue[idx++];
        if (this._hubConnSeq !== reqSeq || this._modalBoard !== board) return;
        const url = `/api/line/${encodeURIComponent(c.lineId)}/stop/${encodeURIComponent(c.stopId)}/departures?direction=both`;
        try {
          const json = await req.json(url);
          if (this._hubConnSeq !== reqSeq || this._modalBoard !== board) return;
          if (json && json.success && Array.isArray(json.data?.departures)) {
            board.hubDepsByLine.set(String(c.lineId), json.data.departures);
          } else {
            board.failedLines.push(c.code || c.lineId);
          }
        } catch (err) {
          if (err?.name === 'AbortError') return;
          if (this._hubConnSeq !== reqSeq || this._modalBoard !== board) return;
          board.failedLines.push(c.code || c.lineId);
        }
        this._renderModalBoard();
      }
    };
    await Promise.all(reqs.map(r => worker(r)));
  }
  });
})();
