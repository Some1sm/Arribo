/**
 * Observatori stop delay heatmap matrix, drilldown modals, and accessible table scroll indicators.
 */
import { TransitUtils } from '../../shared/utils.js';

export class ObsHeatmapController {
  constructor(app) {
    this.app = app;
  }

  getLineColor(code, agencyId = 'mataro') {
    const app = this.app;
    const match = (app.availableLines || []).find(l => (l.agencyId || 'mataro') === (agencyId || 'mataro')
      && String(l.code || l.id).toUpperCase() === String(code).toUpperCase());
    if (match?.color) return app.sanitizeColor(match.color);
    if (agencyId === 'moventis') {
      const mov = (app.moventisData?.lines || []).find(l => String(l.code || '').toUpperCase() === String(code).toUpperCase());
      if (mov?.color) return app.sanitizeColor(mov.color);
    }
    return 'var(--brand-primary)';
  }

  chipInk(lineColour) {
    return TransitUtils.chipTextColor?.(lineColour) || 'var(--on-action)';
  }

  renderStopHeatmap(stops) {
    const app = this.app;
    if (!stops.length) return '';
    const withHourly = stops.filter(stop => Array.isArray(stop.hourly));
    if (!withHourly.length) return '';
    stops = withHourly;

    app._heatmapStops = stops;
    const hasData = h => stops.some(s => (s.hourly?.[h]?.sampleCount || 0) > 0);
    let visibleHours = Array.from({ length: 24 }, (_, h) => h).filter(hasData);
    if (!visibleHours.length) {
      visibleHours = Array.from({ length: 17 }, (_, i) => i + 6);
    }
    app._heatmapVisibleHours = visibleHours;

    const cell = (bucket, stop, stopIdx, h) => {
      const b = bucket || { sampleCount: 0 };
      const label = b.sampleCount
        ? app.t('dades.heatCellLabel', { avg: b.avgDelay, n: b.sampleCount, max: b.maxDelay, severe: b.severeLatePct })
        : app.t('dades.dhNoData');
      const level = !b.sampleCount ? 'empty' : b.avgDelay >= 5 ? 'late' : b.avgDelay >= 3 ? 'moderate' : 'regular';
      const padH = String(h).padStart(2, '0');
      const btn = app.renderCellButton({
        className: 'stop-heat-cell-btn',
        attrs: `data-stop-idx="${stopIdx}" data-hour="${h}"`,
        title: app.t('dades.heatCellTip', { label }),
        ariaLabel: `${stop.stopName} (${stop.lineCode}) ${padH}:00 — ${label}`,
        content: `<span>${b.sampleCount ? app.esc(b.avgDelay) : '—'}</span>${b.sampleCount > 0 && b.sampleCount < 5 ? '<small aria-hidden="true"> *</small>' : ''}`
      });
      return `<td class="stop-heat-cell heat-${level}">${btn}</td>`;
    };

    const shortStopLabel = (name) => {
      const clean = String(name || '').trim();
      if (!clean) return '—';
      const firstWord = clean.split(/[\s/\-–]+/).find(Boolean) || clean;
      return firstWord.length > 10 ? `${firstWord.slice(0, 9)}…` : firstWord;
    };

    return `<section class="stop-hourly-section"><h3>${app.esc(app.t('dades.heatTitle'))}</h3>
      <p>${app.t('dades.heatDesc')}</p>
      <p class="stop-heat-legend"><span class="heat-regular">${app.esc(app.t('dades.heatLegendLow'))}</span> <span class="heat-moderate">${app.esc(app.t('dades.heatLegendMid'))}</span> <span class="heat-late">${app.esc(app.t('dades.heatLegendHigh'))}</span> <span>${app.esc(app.t('dades.heatLegendEmpty'))}</span></p>
      ${app.renderScrollableTableWrapper({
        label: app.t('dades.heatCaption'),
        className: 'observatori-table-wrapper stop-heatmap-wrapper',
        content: `<table class="observatori-table stop-heatmap"><caption>${app.esc(app.t('dades.heatCaption'))}</caption><thead><tr><th scope="col" class="stop-heat-corner-th"><div class="stop-heat-corner-inner"><span>${app.esc(app.t('dades.heatColStopLine'))}</span><button type="button" class="stop-heat-col-expand" aria-expanded="false" aria-label="${app.esc(app.t('dades.heatColStopLine'))}" title="${app.esc(app.t('dades.heatColStopLine'))}"><svg class="stop-heat-col-expand-icon" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="9 18 15 12 9 6"/></svg></button></div></th>${visibleHours.map(h => {
          const padH = String(h).padStart(2, '0');
          return `<th scope="col">${app.renderCellButton({
            className: 'stop-heat-col-btn',
            attrs: `data-hour="${h}"`,
            title: app.t('dades.heatColHourTip', { h: padH }),
            ariaLabel: app.t('dades.heatColHourTip', { h: padH }),
            label: padH
          })}</th>`;
        }).join('')}</tr></thead>
      <tbody>${stops.map((stop, stopIdx) => `<tr><th scope="row">${app.renderCellButton({
        className: 'stop-heat-row-btn',
        attrs: `data-stop-idx="${stopIdx}"`,
        title: app.t('dades.heatRowStopTip', { stop: stop.stopName }),
        ariaLabel: `${stop.stopName} / ${stop.lineCode}`,
        content: `<span class="stop-heat-name-short">${app.esc(shortStopLabel(stop.stopName))} <span class="stop-heat-line-code">${app.esc(stop.lineCode)}</span></span><span class="stop-heat-name-full">${app.esc(stop.stopName)} / ${app.esc(stop.lineCode)}</span>`
      })}</th>${visibleHours.map(h => cell(stop.hourly?.[h], stop, stopIdx, h)).join('')}</tr>`).join('')}</tbody></table>`
      })}
      
      <div class="modal-backdrop" id="stop-drilldown-modal-backdrop" role="dialog" aria-modal="true" aria-labelledby="stop-drilldown-modal-title" style="display:none;">
        <div class="modal-card stop-drilldown-modal" id="stop-drilldown-modal-content"></div>
      </div>
    </section>`;
  }

  _renderDrilldownMetricCells(bucket, { avgFontWeight = '600', onTimeMaxMins = 3 } = {}) {
    const app = this.app;
    const avgColor = app.delayColor(bucket.avgDelay, onTimeMaxMins);
    return `
      <td>${bucket.sampleCount}${bucket.sampleCount > 0 && bucket.sampleCount < 5 ? ' *' : ''}</td>
      <td style="font-weight:${avgFontWeight}; color:${avgColor};">
        ${app.formatSignedDelay(bucket.avgDelay)}
      </td>
      <td>${app.formatSignedDelay(bucket.maxDelay)}</td>
      <td>${bucket.severeLatePct !== null && bucket.severeLatePct !== undefined ? `${bucket.severeLatePct}%` : '—'}</td>
    `;
  }

  _openDrilldownModal({ activeModal, badgeHtml, title, subtitleHtml, bodyHtml }) {
    const app = this.app;
    if (!app._activeModal) {
      app._modalTriggerEl = document.activeElement || null;
    }
    app._activeModal = activeModal;

    const backdrop = document.getElementById('stop-drilldown-modal-backdrop');
    const content = document.getElementById('stop-drilldown-modal-content');
    if (!backdrop || !content) return;

    content.innerHTML = `
      <button type="button" class="modal-close-btn" id="stop-drilldown-close-btn" aria-label="${app.esc(app.t('dades.modalCloseAria'))}">&times;</button>
      <div class="stop-drilldown-header">
        <div style="display:flex; align-items:center; gap:0.6rem; flex-wrap:wrap;">
          ${badgeHtml}
          <h3 class="stop-drilldown-title" id="stop-drilldown-modal-title">${app.esc(title)}</h3>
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
  }

  openStopHourlyDrilldown(stopIdx, selectedHour = null) {
    const app = this.app;
    const stops = app._heatmapStops || [];
    const stop = stops[stopIdx];
    if (!stop) return;

    app._activeDrilldownStopIdx = stopIdx;
    app._activeDrilldownHour = selectedHour !== null ? parseInt(selectedHour, 10) : null;

    const visibleHours = app._heatmapVisibleHours || Array.from({ length: 24 }, (_, i) => i);
    const selH = app._activeDrilldownHour;
    const selectedBucket = selH !== null ? stop.hourly?.[selH] : null;
    const onTimeMaxMins = stop.onTimeMaxMins ?? app.railOpInScope()?.onTimeMaxMins ?? 3;
    const agency = stop.agencyId || 'mataro';
    const rawCode = String(stop.lineCode || '').trim();
    const mataroMatch = agency === 'mataro' ? /^L([1-8])$/i.exec(rawCode) : null;
    const catalogLine = !mataroMatch
      ? (app.availableLines || []).find(l => (l.agencyId || 'mataro') === agency
        && String(l.code || l.id).toUpperCase() === rawCode.toUpperCase()
        && l.color)
      : null;
    let lineBadgeHtml;
    if (mataroMatch) {
      lineBadgeHtml = `<span class="stop-drilldown-line-badge line-badge line-${mataroMatch[1]}">${app.esc(stop.lineCode)}</span>`;
    } else if (catalogLine) {
      const lineKey = TransitUtils.lineKey?.(catalogLine) || `${agency}:${catalogLine.id ?? rawCode}`;
      lineBadgeHtml = `<span class="stop-drilldown-line-badge line-badge" data-line="${app.esc(lineKey)}">${app.esc(stop.lineCode)}</span>`;
    } else {
      const lColor = this.getLineColor(stop.lineCode, stop.agencyId);
      const inlineColor = lColor && lColor !== 'var(--brand-primary)'
        ? ` style="background:${lColor};color:${this.chipInk(lColor)};"`
        : '';
      lineBadgeHtml = `<span class="stop-drilldown-line-badge"${inlineColor}>${app.esc(stop.lineCode)}</span>`;
    }

    const bodyHtml = `
      ${selH !== null && selectedBucket ? `
        <div class="drilldown-hour-highlight">
          <div class="drilldown-kpi">
            <span class="drilldown-kpi-label">${app.esc(app.t('dades.modalHourRange'))}</span>
            <strong class="drilldown-kpi-val">${String(selH).padStart(2, '0')}:00 - ${String(selH).padStart(2, '0')}:59</strong>
          </div>
          <div class="drilldown-kpi">
            <span class="drilldown-kpi-label">${app.esc(app.t('dades.modalAvgDelay'))}</span>
            <strong class="drilldown-kpi-val" style="color:${app.delayColor(selectedBucket.sampleCount ? selectedBucket.avgDelay : null, onTimeMaxMins)};">
              ${selectedBucket.sampleCount ? app.formatSignedDelay(selectedBucket.avgDelay) : app.esc(app.t('dades.dhNoData'))}
            </strong>
          </div>
          <div class="drilldown-kpi">
            <span class="drilldown-kpi-label">${app.esc(app.t('dades.modalSamples'))}</span>
            <strong class="drilldown-kpi-val">${selectedBucket.sampleCount || 0}</strong>
          </div>
          <div class="drilldown-kpi">
            <span class="drilldown-kpi-label">${app.esc(app.t('dades.modalMaxDelay'))}</span>
            <strong class="drilldown-kpi-val">${app.formatSignedDelay(selectedBucket.maxDelay)}</strong>
          </div>
          <div class="drilldown-kpi">
            <span class="drilldown-kpi-label">${app.esc(app.t('dades.modalSevereTrips'))}</span>
            <strong class="drilldown-kpi-val ${selectedBucket.severeLatePct >= 30 ? 'severe' : selectedBucket.severeLatePct >= 15 ? 'warning' : 'ok'}">
              ${selectedBucket.severeLatePct !== null ? `${selectedBucket.severeLatePct}%` : '—'}
            </strong>
          </div>
        </div>
      ` : ''}

      <div style="font-size:0.78rem; color:var(--text-muted); margin-bottom:0.4rem; display:flex; justify-content:space-between; align-items:center;">
        <span>${app.esc(app.t('dades.modalClickHourHint'))}</span>
        <span>${app.esc(app.t('dades.modalLessThan5'))}</span>
      </div>

      ${app.renderScrollableTableWrapper({
        label: app.t('dades.modalStopTableCaption', { stop: stop.stopName, line: stop.lineCode }),
        style: 'max-height: 48vh; overflow:auto;',
        content: `
        <table class="observatori-table stop-drilldown-table">
          <caption class="sr-only">${app.esc(app.t('dades.modalStopTableCaption', { stop: stop.stopName, line: stop.lineCode }))}</caption>
          <thead>
            <tr>
              <th scope="col">${app.esc(app.t('dades.modalColHour'))}</th>
              <th scope="col">${app.esc(app.t('dades.modalColSamples'))}</th>
              <th scope="col">${app.esc(app.t('dades.modalColAvgMin'))}</th>
              <th scope="col">${app.esc(app.t('dades.modalColMaxMin'))}</th>
              <th scope="col">${app.esc(app.t('dades.modalColSevere'))}</th>
            </tr>
          </thead>
          <tbody>
            ${stop.hourly.filter(b => visibleHours.includes(parseInt(b.hour, 10))).map(b => {
              const bHour = parseInt(b.hour, 10);
              const isSelected = selH !== null && bHour === selH;
              return `
                <tr class="${isSelected ? 'drilldown-selected-row' : ''}">
                  <th scope="row">${app.renderCellButton({
                    className: 'drilldown-row-btn',
                    attrs: `data-select-drilldown-hour="${bHour}"`,
                    title: app.t('dades.modalSelectHourTip', { h: b.hour }),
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
      activeModal: { type: 'stop', stopIdx, hour: app._activeDrilldownHour },
      badgeHtml: lineBadgeHtml,
      title: stop.stopName,
      subtitleHtml: app.t('dades.modalStopSub', {
        count: app.esc(stop.arrivalCount),
        avg: app.esc(app.formatSignedDelay(stop.avgDelay)),
        max: app.esc(app.formatSignedDelay(stop.maxDelay))
      }),
      bodyHtml
    });
  }

  openHourSummaryDrilldown(hour) {
    const app = this.app;
    const stops = app._heatmapStops || [];
    const h = parseInt(hour, 10);
    const stopsAtHour = stops.map((s, idx) => ({ ...s, stopIdx: idx, bucket: s.hourly?.[h] }))
      .filter(s => (s.bucket?.sampleCount || 0) > 0)
      .sort((a, b) => (b.bucket.avgDelay || 0) - (a.bucket.avgDelay || 0));

    const padH = String(h).padStart(2, '0');
    const scopeOnTimeMaxMins = app.railOpInScope()?.onTimeMaxMins ?? 3;
    const bodyHtml = `
      <div style="font-size:0.78rem; color:var(--text-muted); margin-bottom:0.4rem;">
        ${app.esc(app.t('dades.modalClickStopHint'))}
      </div>

      ${app.renderScrollableTableWrapper({
        label: app.t('dades.modalHourTitle', { h: padH }),
        style: 'max-height: 55vh; overflow:auto;',
        content: `
        <table class="observatori-table stop-drilldown-table">
          <caption class="sr-only">${app.esc(app.t('dades.modalHourTitle', { h: padH }))}</caption>
          <thead>
            <tr>
              <th scope="col" style="width:40px; text-align:center;">#</th>
              <th scope="col">${app.esc(app.t('dades.heatColStopLine'))}</th>
              <th scope="col">${app.esc(app.t('dades.modalColSamples'))}</th>
              <th scope="col">${app.esc(app.t('dades.colAvgDelay'))}</th>
              <th scope="col">${app.esc(app.t('dades.colMaxDelay'))}</th>
              <th scope="col">${app.esc(app.t('dades.modalColSevere'))}</th>
            </tr>
          </thead>
          <tbody>
            ${stopsAtHour.length === 0 ? `
              <tr><td colspan="6" style="text-align:center; padding:1.5rem; color:var(--text-muted);">${app.esc(app.t('dades.modalHourEmpty'))}</td></tr>
            ` : stopsAtHour.map((s, idx) => {
              const b = s.bucket;
              const lColor = this.getLineColor(s.lineCode);
              const stopBtn = app.renderCellButton({
                className: 'drilldown-stop-btn',
                attrs: `data-switch-stop-idx="${s.stopIdx}" data-switch-hour="${h}"`,
                title: app.t('dades.modalOpenStopTip', { stop: s.stopName }),
                content: `<span class="drilldown-stop-btn-inner"><span style="background:${lColor}; color:${this.chipInk(lColor)}; padding:0.1rem 0.35rem; border-radius:4px; font-size:0.7rem; font-weight:800;">${app.esc(s.lineCode)}</span><span>${app.esc(s.stopName)}</span></span>`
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
      title: app.t('dades.modalHourTitle', { h: padH }),
      subtitleHtml: app.esc(app.t('dades.modalHourSub', { n: stopsAtHour.length })),
      bodyHtml
    });
  }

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
  }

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
  }

  closeStopHourlyDrilldown() {
    const app = this.app;
    app._activeModal = null;
    const backdrop = document.getElementById('stop-drilldown-modal-backdrop');
    if (backdrop) {
      backdrop.classList.remove('active');
      setTimeout(() => {
        backdrop.style.display = 'none';
      }, 200);
    }
    document.body.style.overflow = '';
    const trigger = app._modalTriggerEl;
    app._modalTriggerEl = null;
    if (trigger && trigger.isConnected && typeof trigger.focus === 'function') {
      trigger.focus();
    }
  }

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
}
