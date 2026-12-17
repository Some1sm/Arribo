/**
 * Observatori stop delay heatmap matrix, drilldown modals, and accessible table scroll indicators.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    // A line's colour by code within its operator: FGC's L6 is not Mataró's L6.
    getLineColor(code, agencyId = 'mataro') {
      const match = (this.availableLines || []).find(l => (l.agencyId || 'mataro') === (agencyId || 'mataro')
        && String(l.code || l.id).toUpperCase() === String(code).toUpperCase());
      if (match?.color) return this.sanitizeColor(match.color);
      if (agencyId === 'moventis') {
        const mov = (this.moventisData?.lines || []).find(l => String(l.code || '').toUpperCase() === String(code).toUpperCase());
        if (mov?.color) return this.sanitizeColor(mov.color);
      }
      return 'var(--brand-primary)';
    },

    // Text ink for a line-colour chip. Luminance-aware, so pale lines (L5/L6/L7)
    // get dark text instead of the 1.19-1.66:1 white they used to carry. Falls
    // back to white when the colour is a var() we cannot measure.
    chipInk(lineColour) {
      return window.TransitUtils?.chipTextColor?.(lineColour) || 'var(--on-action)';
    },

    renderStopHeatmap(stops) {
      if (!stops.length) return '';
      const withHourly = stops.filter(stop => Array.isArray(stop.hourly));
      if (!withHourly.length) return '';
      stops = withHourly;

      this._heatmapStops = stops;
      const hasData = h => stops.some(s => (s.hourly?.[h]?.sampleCount || 0) > 0);
      let visibleHours = Array.from({ length: 24 }, (_, h) => h).filter(hasData);
      if (!visibleHours.length) {
        visibleHours = Array.from({ length: 17 }, (_, i) => i + 6);
      }
      this._heatmapVisibleHours = visibleHours;

      const cell = (bucket, stop, stopIdx, h) => {
        const b = bucket || { sampleCount: 0 };
        const label = b.sampleCount
          ? this.t('dades.heatCellLabel', { avg: b.avgDelay, n: b.sampleCount, max: b.maxDelay, severe: b.severeLatePct })
          : this.t('dades.dhNoData');
        const level = !b.sampleCount ? 'empty' : b.avgDelay >= 5 ? 'late' : b.avgDelay >= 3 ? 'moderate' : 'regular';
        const padH = String(h).padStart(2, '0');
        const btn = this.renderCellButton({
          className: 'stop-heat-cell-btn',
          attrs: `data-stop-idx="${stopIdx}" data-hour="${h}"`,
          title: this.t('dades.heatCellTip', { label }),
          ariaLabel: `${stop.stopName} (${stop.lineCode}) ${padH}:00 — ${label}`,
          content: `<span>${b.sampleCount ? this.esc(b.avgDelay) : '—'}</span>${b.sampleCount > 0 && b.sampleCount < 5 ? '<small aria-hidden="true"> *</small>' : ''}`
        });
        return `<td class="stop-heat-cell heat-${level}">${btn}</td>`;
      };

      const shortStopLabel = (name) => {
        const clean = String(name || '').trim();
        if (!clean) return '—';
        const firstWord = clean.split(/[\s/\-–]+/).find(Boolean) || clean;
        return firstWord.length > 10 ? `${firstWord.slice(0, 9)}…` : firstWord;
      };

      const heatTableId = 'stop-heatmap-table';
      const heatColExpandLabel = this.t('dades.heatColExpand');
      const heatColCollapseLabel = this.t('dades.heatColCollapse');
      const heatColDisclosureAttrs = window.__ArriboShared?.disclosureAttrs
        ? window.__ArriboShared.disclosureAttrs({
          expanded: false,
          expandLabel: heatColExpandLabel,
          collapseLabel: heatColCollapseLabel,
          controlsId: heatTableId
        })
        : `aria-expanded="false" aria-label="${this.esc(heatColExpandLabel)}" title="${this.esc(heatColExpandLabel)}" aria-controls="${heatTableId}"`;

      return `<section class="stop-hourly-section"><h3>${this.esc(this.t('dades.heatTitle'))}</h3>
        <p>${this.t('dades.heatDesc')}</p>
        <p class="stop-heat-legend"><span class="heat-regular">${this.esc(this.t('dades.heatLegendLow'))}</span> <span class="heat-moderate">${this.esc(this.t('dades.heatLegendMid'))}</span> <span class="heat-late">${this.esc(this.t('dades.heatLegendHigh'))}</span> <span>${this.esc(this.t('dades.heatLegendEmpty'))}</span></p>
        ${this.renderScrollableTableWrapper({
          label: this.t('dades.heatCaption'),
          className: 'observatori-table-wrapper stop-heatmap-wrapper',
          content: `<table id="${heatTableId}" class="observatori-table stop-heatmap"><caption>${this.esc(this.t('dades.heatCaption'))}</caption><thead><tr><th scope="col" class="stop-heat-corner-th"><div class="stop-heat-corner-inner"><span>${this.esc(this.t('dades.heatColStopLine'))}</span><button type="button" class="stop-heat-col-expand" ${heatColDisclosureAttrs}><svg class="stop-heat-col-expand-icon" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="9 18 15 12 9 6"/></svg></button></div></th>${visibleHours.map(h => {
            const padH = String(h).padStart(2, '0');
            return `<th scope="col">${this.renderCellButton({
              className: 'stop-heat-col-btn',
              attrs: `data-hour="${h}"`,
              title: this.t('dades.heatColHourTip', { h: padH }),
              ariaLabel: this.t('dades.heatColHourTip', { h: padH }),
              label: padH
            })}</th>`;
          }).join('')}</tr></thead>
        <tbody>${stops.map((stop, stopIdx) => `<tr><th scope="row">${this.renderCellButton({
          className: 'stop-heat-row-btn',
          attrs: `data-stop-idx="${stopIdx}"`,
          title: this.t('dades.heatRowStopTip', { stop: stop.stopName }),
          ariaLabel: `${stop.stopName} / ${stop.lineCode}`,
          content: `<span class="stop-heat-name-short">${this.esc(shortStopLabel(stop.stopName))} <span class="stop-heat-line-code">${this.esc(stop.lineCode)}</span></span><span class="stop-heat-name-full">${this.esc(stop.stopName)} / ${this.esc(stop.lineCode)}</span>`
        })}</th>${visibleHours.map(h => cell(stop.hourly?.[h], stop, stopIdx, h)).join('')}</tr>`).join('')}</tbody></table>`
        })}
        
        <!-- Single Drilldown Modal Menu -->
        <div class="modal-backdrop" id="stop-drilldown-modal-backdrop" role="dialog" aria-modal="true" aria-labelledby="stop-drilldown-modal-title" style="display:none;">
          <div class="modal-card stop-drilldown-modal" id="stop-drilldown-modal-content"></div>
        </div>
      </section>`;
    },

    _renderDrilldownMetricCells(bucket, { avgFontWeight = '600', onTimeMaxMins = 3 } = {}) {
      const avgColor = this.delayColor(bucket.avgDelay, onTimeMaxMins);
      return `
        <td>${bucket.sampleCount}${bucket.sampleCount > 0 && bucket.sampleCount < 5 ? ' *' : ''}</td>
        <td style="font-weight:${avgFontWeight}; color:${avgColor};">
          ${this.formatSignedDelay(bucket.avgDelay)}
        </td>
        <td>${this.formatSignedDelay(bucket.maxDelay)}</td>
        <td>${bucket.severeLatePct !== null && bucket.severeLatePct !== undefined ? `${bucket.severeLatePct}%` : '—'}</td>
      `;
    },

    _openDrilldownModal({ activeModal, badgeHtml, title, subtitleHtml, bodyHtml }) {
      if (!this._activeModal) {
        this._modalTriggerEl = document.activeElement || null;
      }
      this._activeModal = activeModal;

      const backdrop = document.getElementById('stop-drilldown-modal-backdrop');
      const content = document.getElementById('stop-drilldown-modal-content');
      if (!backdrop || !content) return;

      content.innerHTML = `
        <button type="button" class="modal-close-btn" id="stop-drilldown-close-btn" aria-label="${this.esc(this.t('dades.modalCloseAria'))}">&times;</button>
        <div class="stop-drilldown-header">
          <div style="display:flex; align-items:center; gap:0.6rem; flex-wrap:wrap;">
            ${badgeHtml}
            <h3 class="stop-drilldown-title" id="stop-drilldown-modal-title">${this.esc(title)}</h3>
          </div>
          <p class="stop-drilldown-subtitle">
            ${subtitleHtml}
          </p>
        </div>

        ${bodyHtml}
      `;

      this.initObservatoriTableScrolls();
      backdrop.style.display = 'flex';
      requestAnimationFrame(() => {
        backdrop.classList.add('active');
      });
      document.body.style.overflow = 'hidden';
      document.getElementById('stop-drilldown-close-btn')?.focus();
    },

    openStopHourlyDrilldown(stopIdx, selectedHour = null) {
      const stops = this._heatmapStops || [];
      const stop = stops[stopIdx];
      if (!stop) return;

      this._activeDrilldownStopIdx = stopIdx;
      this._activeDrilldownHour = selectedHour !== null ? parseInt(selectedHour, 10) : null;

      const visibleHours = this._heatmapVisibleHours || Array.from({ length: 24 }, (_, i) => i);
      const selH = this._activeDrilldownHour;
      const selectedBucket = selH !== null ? stop.hourly?.[selH] : null;
      const onTimeMaxMins = stop.onTimeMaxMins ?? this.railOpInScope()?.onTimeMaxMins ?? 3;
      const agency = stop.agencyId || 'mataro';
      const rawCode = String(stop.lineCode || '').trim();
      const mataroMatch = agency === 'mataro' ? /^L([1-8])$/i.exec(rawCode) : null;
      const catalogLine = !mataroMatch
        ? (this.availableLines || []).find(l => (l.agencyId || 'mataro') === agency
          && String(l.code || l.id).toUpperCase() === rawCode.toUpperCase()
          && l.color)
        : null;
      let lineBadgeHtml;
      if (mataroMatch) {
        lineBadgeHtml = `<span class="stop-drilldown-line-badge line-badge line-${mataroMatch[1]}">${this.esc(stop.lineCode)}</span>`;
      } else if (catalogLine) {
        const lineKey = window.TransitUtils?.lineKey?.(catalogLine) || `${agency}:${catalogLine.id ?? rawCode}`;
        lineBadgeHtml = `<span class="stop-drilldown-line-badge line-badge" data-line="${this.esc(lineKey)}">${this.esc(stop.lineCode)}</span>`;
      } else {
        const lColor = this.getLineColor(stop.lineCode, stop.agencyId);
        const inlineColor = lColor && lColor !== 'var(--brand-primary)'
          ? ` style="background:${lColor};color:${this.chipInk(lColor)};"`
          : '';
        lineBadgeHtml = `<span class="stop-drilldown-line-badge"${inlineColor}>${this.esc(stop.lineCode)}</span>`;
      }

      const bodyHtml = `
        ${selH !== null && selectedBucket ? `
          <div class="drilldown-hour-highlight">
            <div class="drilldown-kpi">
              <span class="drilldown-kpi-label">${this.esc(this.t('dades.modalHourRange'))}</span>
              <strong class="drilldown-kpi-val">${String(selH).padStart(2, '0')}:00 - ${String(selH).padStart(2, '0')}:59</strong>
            </div>
            <div class="drilldown-kpi">
              <span class="drilldown-kpi-label">${this.esc(this.t('dades.modalAvgDelay'))}</span>
              <strong class="drilldown-kpi-val" style="color:${this.delayColor(selectedBucket.sampleCount ? selectedBucket.avgDelay : null, onTimeMaxMins)};">
                ${selectedBucket.sampleCount ? this.formatSignedDelay(selectedBucket.avgDelay) : this.esc(this.t('dades.dhNoData'))}
              </strong>
            </div>
            <div class="drilldown-kpi">
              <span class="drilldown-kpi-label">${this.esc(this.t('dades.modalSamples'))}</span>
              <strong class="drilldown-kpi-val">${selectedBucket.sampleCount || 0}</strong>
            </div>
            <div class="drilldown-kpi">
              <span class="drilldown-kpi-label">${this.esc(this.t('dades.modalMaxDelay'))}</span>
              <strong class="drilldown-kpi-val">${this.formatSignedDelay(selectedBucket.maxDelay)}</strong>
            </div>
            <div class="drilldown-kpi">
              <span class="drilldown-kpi-label">${this.esc(this.t('dades.modalSevereTrips'))}</span>
              <strong class="drilldown-kpi-val ${selectedBucket.severeLatePct >= 30 ? 'severe' : selectedBucket.severeLatePct >= 15 ? 'warning' : 'ok'}">
                ${selectedBucket.severeLatePct !== null ? `${selectedBucket.severeLatePct}%` : '—'}
              </strong>
            </div>
          </div>
        ` : ''}

        <div style="font-size:0.78rem; color:var(--text-muted); margin-bottom:0.4rem; display:flex; justify-content:space-between; align-items:center;">
          <span>${this.esc(this.t('dades.modalClickHourHint'))}</span>
          <span>${this.esc(this.t('dades.modalLessThan5'))}</span>
        </div>

        ${this.renderScrollableTableWrapper({
          label: this.t('dades.modalStopTableCaption', { stop: stop.stopName, line: stop.lineCode }),
          style: 'max-height: 48vh; overflow:auto;',
          content: `
          <table class="observatori-table stop-drilldown-table">
            <caption class="sr-only">${this.esc(this.t('dades.modalStopTableCaption', { stop: stop.stopName, line: stop.lineCode }))}</caption>
            <thead>
              <tr>
                <th scope="col">${this.esc(this.t('dades.modalColHour'))}</th>
                <th scope="col">${this.esc(this.t('dades.modalColSamples'))}</th>
                <th scope="col">${this.esc(this.t('dades.modalColAvgMin'))}</th>
                <th scope="col">${this.esc(this.t('dades.modalColMaxMin'))}</th>
                <th scope="col">${this.esc(this.t('dades.modalColSevere'))}</th>
              </tr>
            </thead>
            <tbody>
              ${stop.hourly.filter(b => visibleHours.includes(parseInt(b.hour, 10))).map(b => {
                const bHour = parseInt(b.hour, 10);
                const isSelected = selH !== null && bHour === selH;
                return `
                  <tr class="${isSelected ? 'drilldown-selected-row' : ''}">
                    <th scope="row">${this.renderCellButton({
                      className: 'drilldown-row-btn',
                      attrs: `data-select-drilldown-hour="${bHour}"`,
                      title: this.t('dades.modalSelectHourTip', { h: b.hour }),
                      ariaPressed: isSelected,
                      label: `${b.hour}:00${isSelected ? ' •' : ''}`
                    })}</th>
                    ${this._renderDrilldownMetricCells(b, { avgFontWeight: isSelected ? '800' : '600', onTimeMaxMins })}
                  </tr>
                `;
              }).join('')}
            </tbody>
          </table>`
        })}
      `;

      this._openDrilldownModal({
        activeModal: { type: 'stop', stopIdx, hour: this._activeDrilldownHour },
        badgeHtml: lineBadgeHtml,
        title: stop.stopName,
        subtitleHtml: this.t('dades.modalStopSub', {
          count: this.esc(stop.arrivalCount),
          avg: this.esc(this.formatSignedDelay(stop.avgDelay)),
          max: this.esc(this.formatSignedDelay(stop.maxDelay))
        }),
        bodyHtml
      });
    },

    openHourSummaryDrilldown(hour) {
      const stops = this._heatmapStops || [];
      const h = parseInt(hour, 10);
      const stopsAtHour = stops.map((s, idx) => ({ ...s, stopIdx: idx, bucket: s.hourly?.[h] }))
        .filter(s => (s.bucket?.sampleCount || 0) > 0)
        .sort((a, b) => (b.bucket.avgDelay || 0) - (a.bucket.avgDelay || 0));

      const padH = String(h).padStart(2, '0');
      const scopeOnTimeMaxMins = this.railOpInScope()?.onTimeMaxMins ?? 3;
      const bodyHtml = `
        <div style="font-size:0.78rem; color:var(--text-muted); margin-bottom:0.4rem;">
          ${this.esc(this.t('dades.modalClickStopHint'))}
        </div>

        ${this.renderScrollableTableWrapper({
          label: this.t('dades.modalHourTitle', { h: padH }),
          style: 'max-height: 55vh; overflow:auto;',
          content: `
          <table class="observatori-table stop-drilldown-table">
            <caption class="sr-only">${this.esc(this.t('dades.modalHourTitle', { h: padH }))}</caption>
            <thead>
              <tr>
                <th scope="col" style="width:40px; text-align:center;">#</th>
                <th scope="col">${this.esc(this.t('dades.heatColStopLine'))}</th>
                <th scope="col">${this.esc(this.t('dades.modalColSamples'))}</th>
                <th scope="col">${this.esc(this.t('dades.colAvgDelay'))}</th>
                <th scope="col">${this.esc(this.t('dades.colMaxDelay'))}</th>
                <th scope="col">${this.esc(this.t('dades.modalColSevere'))}</th>
              </tr>
            </thead>
            <tbody>
              ${stopsAtHour.length === 0 ? `
                <tr><td colspan="6" style="text-align:center; padding:1.5rem; color:var(--text-muted);">${this.esc(this.t('dades.modalHourEmpty'))}</td></tr>
              ` : stopsAtHour.map((s, idx) => {
                const b = s.bucket;
                const lColor = this.getLineColor(s.lineCode);
                const stopBtn = this.renderCellButton({
                  className: 'drilldown-stop-btn',
                  attrs: `data-switch-stop-idx="${s.stopIdx}" data-switch-hour="${h}"`,
                  title: this.t('dades.modalOpenStopTip', { stop: s.stopName }),
                  content: `<span class="drilldown-stop-btn-inner"><span style="background:${lColor}; color:${this.chipInk(lColor)}; padding:0.1rem 0.35rem; border-radius:4px; font-size:0.7rem; font-weight:800;">${this.esc(s.lineCode)}</span><span>${this.esc(s.stopName)}</span></span>`
                });
                return `
                  <tr>
                    <td style="font-weight:700; color:var(--text-muted); text-align:center;">${idx + 1}</td>
                    <th scope="row">${stopBtn}</th>
                    ${this._renderDrilldownMetricCells(b, { avgFontWeight: '700', onTimeMaxMins: s.onTimeMaxMins ?? scopeOnTimeMaxMins })}
                  </tr>
                `;
              }).join('')}
            </tbody>
          </table>`
        })}
      `;

      this._openDrilldownModal({
        activeModal: { type: 'hour', hour: h },
        badgeHtml: `<span class="stop-drilldown-line-badge">⏰ ${padH}:00h</span>`,
        title: this.t('dades.modalHourTitle', { h: padH }),
        subtitleHtml: this.esc(this.t('dades.modalHourSub', { n: stopsAtHour.length })),
        bodyHtml
      });
    },

    _handleModalTabTrap(e) {
      const modal = document.querySelector('.stop-drilldown-modal');
      if (!modal) return;
      const focusables = [...modal.querySelectorAll(
        'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
      )];
      if (!focusables.length) {
        e.preventDefault();
        return;
      }
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      const active = document.activeElement;
      if (e.shiftKey) {
        if (active === first || !modal.contains(active)) {
          e.preventDefault();
          last.focus();
        }
      } else if (active === last || !modal.contains(active)) {
        e.preventDefault();
        first.focus();
      }
    },

    _handleTablistKeydown(e) {
      const tab = e.target?.closest?.('[role="tablist"] [role="tab"]');
      if (!tab) return false;
      const tablist = tab.closest('[role="tablist"]');
      if (!tablist) return false;
      const tabs = [...tablist.querySelectorAll('[role="tab"]')].filter(
        el => !el.disabled && !el.hidden && (typeof el.offsetParent === 'undefined' || el.offsetParent !== null)
      );
      const idx = tabs.indexOf(tab);
      if (idx < 0 || tabs.length < 2) return false;
      let nextIdx = idx;
      if (e.key === 'ArrowRight') nextIdx = (idx + 1) % tabs.length;
      else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + tabs.length) % tabs.length;
      else if (e.key === 'Home') nextIdx = 0;
      else if (e.key === 'End') nextIdx = tabs.length - 1;
      else return false;
      e.preventDefault();
      const nextTab = tabs[nextIdx];
      nextTab.focus();
      nextTab.click();
      return true;
    },

    closeStopHourlyDrilldown() {
      this._activeModal = null;
      const backdrop = document.getElementById('stop-drilldown-modal-backdrop');
      if (backdrop) {
        backdrop.classList.remove('active');
        setTimeout(() => {
          backdrop.style.display = 'none';
        }, 200);
      }
      document.body.style.overflow = '';
      const trigger = this._modalTriggerEl;
      this._modalTriggerEl = null;
      if (trigger && trigger.isConnected && typeof trigger.focus === 'function') {
        trigger.focus();
      }
    },

    initObservatoriTableScrolls() {
      const schedule = typeof requestAnimationFrame === 'function' ? requestAnimationFrame : (fn => fn());
      schedule(() => {
        const wrappers = document.querySelectorAll('.observatori-table-wrapper, .drilldown-table-scroll');
        wrappers.forEach(wrapper => {
          const updateScrollState = () => {
            const maxScroll = wrapper.scrollWidth - wrapper.clientWidth;
            const canScroll = maxScroll > 4;

            const parentContainer = wrapper.closest('.observatori-table-container');
            const hint = parentContainer ? parentContainer.querySelector('.observatori-table-scroll-hint') : null;

            if (canScroll) {
              wrapper.classList.toggle('has-scroll-left', wrapper.scrollLeft > 5);
              wrapper.classList.toggle('has-scroll-right', wrapper.scrollLeft < maxScroll - 5);
              wrapper.classList.toggle('is-scrolled', wrapper.scrollLeft > 5);
              if (hint) {
                hint.style.display = (window.innerWidth <= 768) ? 'inline-flex' : 'none';
              }
            } else {
              wrapper.classList.remove('has-scroll-left', 'has-scroll-right', 'is-scrolled');
              if (hint) {
                hint.style.display = 'none';
              }
            }

            const maxScrollY = wrapper.scrollHeight - wrapper.clientHeight;
            if (maxScrollY > 4) {
              wrapper.classList.toggle('is-scrolled-vertical', wrapper.scrollTop > 5);
            } else {
              wrapper.classList.remove('is-scrolled-vertical');
            }
          };

          if (wrapper._observatoriScrollHandler) {
            wrapper.removeEventListener('scroll', wrapper._observatoriScrollHandler);
          }
          wrapper._observatoriScrollHandler = updateScrollState;
          wrapper.addEventListener('scroll', updateScrollState, { passive: true });

          updateScrollState();
        });
      });
    }
  });
})();
