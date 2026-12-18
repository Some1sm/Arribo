/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  shareLiveBus(vehicleId, lineHint) {
    if (!vehicleId) return;
    let resolvedLineId = (this.activeLineId !== null && this.activeLineId !== undefined && String(this.activeLineId).trim() !== '')
      ? String(this.activeLineId).trim()
      : '';
    if (!resolvedLineId && lineHint) {
      const rawHint = String(lineHint).trim();
      resolvedLineId = /^l\d+$/i.test(rawHint) ? rawHint.slice(1) : rawHint;
    }
    const line = this.activeLineData || {};
    const lineCode = line.code || (resolvedLineId ? (/^\d+$/.test(resolvedLineId) ? `L${resolvedLineId}` : resolvedLineId) : '');

    // Dynamically derive current origin and pathname (works on arribo.cat, localhost, or domain)
    const origin = window.location.origin || `${window.location.protocol}//${window.location.host}`;
    const shareUrl = resolvedLineId
      ? `${origin}${window.location.pathname}#l${resolvedLineId}?bus=${encodeURIComponent(vehicleId)}`
      : `${origin}${window.location.pathname}`;

    const shareTitle = lineCode ? `Arribo! — Bus #${vehicleId} (${lineCode})` : `Arribo! — Bus #${vehicleId}`;
    const shareText = window.TransitUtils.t('app.shareText', { id: vehicleId, line: lineCode });

    if (navigator.share && /mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
      navigator.share({
        title: shareTitle,
        text: shareText,
        url: shareUrl
      }).then(() => {
        this.showToast(window.TransitUtils.t('app.shareDone'));
      }).catch((err) => {
        if (err.name !== 'AbortError') {
          this.copyToClipboard(shareUrl, window.TransitUtils.t('app.shareCopiedBus', { id: vehicleId }));
        }
      });
    } else {
      this.copyToClipboard(shareUrl, window.TransitUtils.t('app.shareCopied'));
    }
  },

  copyToClipboard(text, successMsg) {
    const msg = successMsg || window.TransitUtils.t('app.shareCopied');
    return window.TransitUtils.copyTextWithFeedback(text, null, {
      promptLabel: window.TransitUtils.t('app.sharePrompt'),
      onSuccess: () => this.showToast(msg)
    });
  },

  showToast(message, duration = 3500) {
    let toast = document.getElementById('app-toast-container');
    if (!toast) {
      toast = document.createElement('div');
      toast.id = 'app-toast-container';
      toast.className = 'app-toast-container';
      document.body.appendChild(toast);
    }
    const item = document.createElement('div');
    item.className = 'app-toast-item';
    item.innerHTML = `
      <span class="app-toast-msg">${this.esc(message)}</span>
      <button type="button" class="app-toast-close" aria-label="${this.esc(window.TransitUtils.t('common.close'))}">✕</button>
    `;
    item.querySelector('.app-toast-close')?.addEventListener('click', () => {
      item.classList.add('hide');
      setTimeout(() => item.remove(), 250);
    });
    toast.appendChild(item);
    window.TransitUtils?.announceStatus?.(message, 'polite');
    requestAnimationFrame(() => item.classList.add('show'));
    setTimeout(() => {
      if (item.parentNode) {
        item.classList.remove('show');
        item.classList.add('hide');
        setTimeout(() => item.remove(), 300);
      }
    }, duration);
  },

  processPendingSharedFocus(lData) {
    if (this.pendingDirection && this.pendingDirection !== this.activeDirection) {
      const targetDir = this.pendingDirection;
      this.pendingDirection = null;
      this.switchLine(this.activeLineId, targetDir);
      return;
    }

    if (this.pendingFocusBusId) {
      const busId = this.pendingFocusBusId;
      this.pendingFocusBusId = null;
      setTimeout(() => {
        const found = (this.activeBuses || []).find(b => 
          String(b.vehicleId || b.tripId || '').trim() === String(busId).trim() ||
          String(b.vehicleId || '').replace(/[^0-9]/g, '') === String(busId).replace(/[^0-9]/g, '')
        );
        if (found) {
          const vId = found.vehicleId || found.tripId;
          this.focusBusOnMap(vId, { lat: found.lat, lon: found.lon });
          this.mapController?.openBusPopup(vId);
          this.highlightSchematicBus(vId);
          this.showToast(window.TransitUtils.t('app.focusBusLive', { id: vId, line: lData?.code || window.TransitUtils.t('timeline.lineFallback') }));
        } else {
          this.showToast(window.TransitUtils.t('app.focusBusNotFound', { id: busId }));
        }
      }, 400);
    }

    if (this.pendingFocusStopId) {
      const rawTarget = this.pendingFocusStopId;
      const targetQuery = rawTarget.toLowerCase().trim();
      this.pendingFocusStopId = null;
      setTimeout(() => {
        const stopObj = (this.allStops || []).find(s => 
          String(s.id || '').toLowerCase() === targetQuery ||
          String(s.code || '').toLowerCase() === targetQuery ||
          String(s.name || '').toLowerCase() === targetQuery ||
          String(s.name || '').toLowerCase().includes(targetQuery) ||
          targetQuery.includes(String(s.name || '').toLowerCase())
        );

        const sId = stopObj ? String(stopObj.id || stopObj.code) : rawTarget;
        const sName = stopObj?.name || rawTarget;
        this.setTargetStop(sId);

        if (stopObj && stopObj.lat && stopObj.lon) {
          this.mapController?.focusTargetStop(stopObj.lat, stopObj.lon);
          this.inspectStop(sId, sName);
        }

        const sBlock = document.querySelector(`.schematic-stop-block [data-stop-id="${sId}"]`);
        if (sBlock) {
          sBlock.scrollIntoView({ behavior: 'smooth', block: 'center' });
        }
      }, 400);
    }

    if (this.pendingSearchQuery) {
      const q = this.pendingSearchQuery;
      this.pendingSearchQuery = null;
      const searchInput = document.getElementById('stop-search-input');
      if (searchInput) {
        searchInput.value = q;
        if (this.stopsViewMode === 'schematic') {
          this.filterSchematicStops(q);
        } else {
          this.filterListStops(q);
        }
      }
    }
  },

  highlightSchematicBus(busId) {
    if (!busId) return;
    const chips = document.querySelectorAll(`.schematic-bus-chip[data-vehicle-id="${busId}"]`);
    if (chips.length > 0) {
      chips.forEach(chip => {
        chip.classList.add('spotlight-active');
        chip.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      });
      setTimeout(() => {
        chips.forEach(chip => chip.classList.remove('spotlight-active'));
      }, 6000);
    }
  }
  });
})();
