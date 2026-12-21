/**
 * Observatori Rail and Moventis scope adapters and extras.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    // The other operators to list beside Mataró: only with the network scope
    // "Tot" (public/js/screens/observatori/operators.js sets body[data-dades-scope]) and with observations.
    networkOpsInScope() {
      if (document.body.dataset.dadesScope !== 'all') return [];
      const ops = (this.networkReport?.operators || []).filter(o => (o.agencyStats?.totalVisits || 0) > 0);
      if (this.moventisData?.delays?.summary?.observations > 0) {
        const movRep = this.moventisReportFor(this.moventisData);
        ops.push({
          ...movRep.railOp,
          agencyStats: movRep.agencyStats[0],
          rankingMostDelayed: movRep.rankingMostDelayed,
          allStopDelays: movRep.allStopDelays
        });
      }
      return ops;
    },

    // A train operator's delay by hour of the day, in the hourly chart's
    // component (.hourly-chart-*), coloured by its own rule: up to 2 min,
    // up to its on-time bound, beyond. Heights are set after rendering
    // (data-bar-h), so no inline styles.
    renderRailHourly(op, inner = false, selectHtml = '') {
      const rows = (op.hourlyDelays || []).filter(h => h.visitCount > 0);
      if (!rows.length) return '';
      const byHour = new Map(rows.map(h => [Number(h.hour), h]));
      const max = Math.max(2, ...rows.map(h => Math.abs(Number(h.avgDelay) || 0)));
      const on = op.onTimeMaxMins || 5;
      // The hours trains are scheduled in this period (from the operator's
      // timetable) and any hour with data; a scheduled hour without data is
      // a "—" gap, an hour with nothing scheduled is left out. In service-day
      // order: from 04 h, after-midnight trains last.
      const scheduled = Array.isArray(op.scheduledHours) ? op.scheduledHours.map(Number) : null;
      const shown = scheduled
        ? [...new Set([...scheduled, ...byHour.keys()])]
        : (() => {
          const hs = [...byHour.keys()];
          const a = Math.min(6, ...hs);
          const b = Math.max(21, ...hs);
          return Array.from({ length: b - a + 1 }, (_, i) => a + i);
        })();
      const serviceOrder = hr => (hr + 20) % 24; // 04 h first
      shown.sort((a, b) => serviceOrder(a) - serviceOrder(b));
      const cols = [];
      for (const hr of shown) {
        const h = byHour.get(hr);
        const label = `${String(hr).padStart(2, '0')}h`;
        if (!h) {
          cols.push(`<div class="hourly-bar-col" title="${this.esc(this.t('ops.hourNoData', { hour: hr }))}"><div class="hourly-bar-track"><span class="hourly-bar-val">—</span><div class="hourly-bar-fill op-fill-none" data-bar-h="4"></div></div><span class="hourly-bar-label">${label}</span></div>`);
          continue;
        }
        const d = Number(h.avgDelay) || 0;
        const tone = d > on ? 'bad' : d > 2 ? 'mid' : 'good';
        const tip = this.t('dades.railHourTip', { win: h.timeWindow, d: this.formatSignedDelay(d), pct: h.latePercentage ?? 0, n: h.visitCount });
        cols.push(`<div class="hourly-bar-col" title="${this.esc(tip)}"><div class="hourly-bar-track"><span class="hourly-bar-val">${this.formatSignedDelay(d, 'm')}</span><div class="hourly-bar-fill op-fill-${tone}" data-bar-h="${Math.round(Math.max(6, (Math.abs(d) / max) * 100))}"></div></div><span class="hourly-bar-label">${label}</span></div>`);
      }
      const legend = [['good', this.t('ops.hourBandGood')], ['mid', this.t('ops.hourBandMid', { max: on })], ['bad', this.t('ops.hourBandBad', { max: on })]]
        .map(([tone, text]) => `<div class="hourly-legend-item"><span class="hourly-legend-dot op-fill-${tone}" aria-hidden="true"></span><span>${this.esc(text)}</span></div>`).join('');
      const title = inner ? this.t('dades.hourlyTitle') : this.t('dades.hourlyTitleOp', { op: op.shortName || op.agency });
      const headerLeft = selectHtml
        ? `<div class="dades-hourly-controls"><h3 class="hourly-chart-title"><span>${this.esc(title)}</span></h3>${selectHtml}</div>`
        : `<h3 class="hourly-chart-title"><span>${this.esc(title)}</span></h3>`;
      const chartHtml = window.TransitUtils.renderScrollableRegion({
        className: 'hourly-chart-container op-chart',
        label: title,
        content: `<div class="hourly-chart-track" role="img" aria-label="${this.esc(title)}">${cols.join('')}</div>`
      });
      const body = `<div class="hourly-chart-header">${headerLeft}<div class="hourly-chart-legend">${legend}</div></div>
        ${chartHtml}`;
      return inner ? body : `<div class="hourly-delays-section dades-rail-hourly">${body}</div>`;
    },

    // The train operator the network scope names (Rodalies, FGC), with its
    // figures from /api/analytics/network; null for "Tot" and "Mataró Bus".
    railOpInScope() {
      if (document.body.dataset.dadesScope !== 'rail') return null;
      let id = '';
      try { id = new URLSearchParams(window.location.search).get('xarxa') || ''; } catch { /* none */ }
      return (this.networkReport?.operators || []).find(o => o.agencyId === id) || null;
    },

    // A train operator's figures in the shape of Mataró's report, so the page
    // draws every operator with the same blocks. Peak hours: the three hours
    // with most average delay among those with a real share of the visits,
    // with their worst stations from the per-hour cells.
    railReportFor(op) {
      const st = op.agencyStats || {};
      const onTimeMaxMins = op.onTimeMaxMins ?? 5;
      const stops = (op.allStopDelays || []).map(x => ({ ...x, onTimeMaxMins: x.onTimeMaxMins ?? onTimeMaxMins }));
      const hourly = op.hourlyDelays || [];
      const total = hourly.reduce((n, h) => n + (h.visitCount || 0), 0);
      const minVisits = Math.max(20, total * 0.02);
      const peakHours = hourly
        .filter(h => h.visitCount >= minVisits && h.avgDelay !== null && h.avgDelay !== undefined)
        .sort((a, b) => b.avgDelay - a.avgDelay)
        .slice(0, 3)
        .map(h => ({
          ...h,
          sampleCount: h.visitCount,
          latePercentage: h.latePercentage ?? 0,
          severeFrom: op.onTimeMaxMins || 5,
          worstStopsDuringHour: stops
            .map(x => ({ x, c: (x.hourly || [])[Number(h.hour)] }))
            .filter(e => e.c && e.c.sampleCount >= 2 && e.c.avgDelay !== null)
            .sort((a, b) => b.c.avgDelay - a.c.avgDelay)
            .slice(0, 3)
            .map(e => ({ stopName: e.x.stopName, lineCode: e.x.lineCode, agencyId: op.agencyId, avgDelay: e.c.avgDelay, arrivalCount: e.c.sampleCount }))
        }));
      return {
        isRail: true,
        railOp: op,
        summary: {
          totalRecordedArrivals: st.totalVisits || 0,
          totalStopVisits: st.totalVisits || 0,
          monitoredLinesCount: st.linesCount || 0,
          hoursAnalyzed: this.currentHours,
          networkPunctualityPct: st.onTimePct,
          earlyPct: st.earlyPct,
          latePct: st.latePct,
          networkAvgDelay: st.avgDelay,
          networkMaxDelay: st.maxDelay
        },
        hourlyDelays: [],
        peakHours,
        rankingMostDelayed: op.rankingMostDelayed || [],
        allStopDelays: stops,
        rankingWorstStops: stops.filter(x => x.isBottleneck),
        agencyStats: [{ ...st, onTimeMaxMins: op.onTimeMaxMins, tier: op.tier }]
      };
    },

    // The operator header above the toolbar: Mataró Bus, or the train
    // operator the scope names (name, data tier, method).
    updateScopeHeader(op) {
      const name = document.getElementById('mataro-bus-title');
      const head = document.getElementById('mataro-bus-tier-header');
      if (!name || !head) return;
      const chip = head.querySelector('[data-tier]');
      const method = head.querySelector('.op-method');
      const tier = op ? (op.tier || 'measured') : 'measured';
      const methodKey = op ? `tier.method.${op.method}` : 'tier.method.gps';
      name.textContent = op ? op.agency : 'Mataró Bus';
      if (chip) {
        chip.dataset.tier = tier;
        chip.classList.remove('chip-live', 'chip-estimated', 'chip-scheduled');
        chip.classList.add(tier === 'predicted' ? 'chip-estimated' : (tier === 'timetable' ? 'chip-scheduled' : 'chip-live'));
        chip.setAttribute('data-i18n', `tier.${tier}`);
        chip.textContent = this.t(`tier.${tier}`);
      }
      if (method) {
        method.dataset.method = op ? op.method : 'gps';
        method.setAttribute('data-i18n', methodKey);
        method.textContent = this.t(methodKey);
      }
    },

    // Moventis figures (/api/moventis?hours=H) shaped like Mataró's & Rodalies's
    // report so /dades?xarxa=moventis renders the same full dashboard: KPIs,
    // hourly bar chart, top peak congestion hours, sortable line ranking,
    // bottleneck/all-stops table and 24-hour stop heatmap.
    moventisReportFor(m) {
      const delays = m?.delays || {};
      const sum = delays.summary || {};
      const onMax = Number(sum.onTimeMaxMins) || 3;
      const lineMeta = new Map((m?.lines || []).map(l => [l.code, l]));
      const byHourRaw = new Map((delays.byHour || []).map(h => [Number(h.hour), h]));
      const hourlyDelays = Array.from({ length: 24 }, (_, hr) => {
        const hh = String(hr).padStart(2, '0');
        const next = String((hr + 1) % 24).padStart(2, '0');
        const r = byHourRaw.get(hr);
        return {
          hour: hh,
          timeWindow: r?.timeWindow || `${hh}:00 - ${next}:00`,
          visitCount: r ? (Number(r.observations) || 0) : 0,
          sampleCount: r ? (Number(r.observations) || 0) : 0,
          avgDelay: r ? Number(r.avgDelayMins) : null,
          maxDelay: r && r.maxDelayMins !== undefined ? Number(r.maxDelayMins) : null,
          onTimePercentage: r && r.onTimePct !== undefined ? Number(r.onTimePct) : null,
          earlyPercentage: r && r.earlyPct !== undefined ? Number(r.earlyPct) : null,
          latePercentage: r && r.latePct !== undefined ? Number(r.latePct) : null,
          severeLatePercentage: r && r.severeLatePct !== undefined ? Number(r.severeLatePct) : null
        };
      });

      const stops = (delays.byStop || []).map(s => ({
        stopId: String(s.stopId || ''),
        stopName: s.stopName || this.t('dades.stopFallback', { id: s.stopId }),
        lineCode: s.lineCode,
        agency: 'Moventis',
        agencyId: 'moventis',
        arrivalCount: Number(s.observations) || 0,
        visitCount: Number(s.observations) || 0,
        sampleCount: Number(s.observations) || 0,
        avgDelay: Number(s.avgDelayMins) || 0,
        maxDelay: Number(s.maxDelayMins) || 0,
        onTimePct: s.onTimePct !== undefined ? Number(s.onTimePct) : null,
        severeLatePct: Number(s.severeLatePct) || 0,
        isBottleneck: Boolean(s.isBottleneck),
        criticalHour: s.criticalHour || '--',
        criticalHourAvgDelay: Number(s.criticalHourAvgDelay) || 0,
        hourly: Array.isArray(s.hourly) ? s.hourly : null
      }));

      const totalHourly = hourlyDelays.reduce((n, h) => n + (h.visitCount || 0), 0);
      const minVisits = Math.max(5, totalHourly * 0.02);
      const peakHours = hourlyDelays
        .filter(h => h.visitCount >= minVisits && h.avgDelay !== null && h.avgDelay !== undefined)
        .sort((a, b) => b.avgDelay - a.avgDelay)
        .slice(0, 3)
        .map(h => ({
          ...h,
          sampleCount: h.visitCount,
          latePercentage: h.latePercentage ?? 0,
          severeFrom: onMax,
          worstStopsDuringHour: stops
            .map(x => ({ x, c: (x.hourly || [])[Number(h.hour)] }))
            .filter(e => e.c && e.c.sampleCount >= 1 && e.c.avgDelay !== null && e.c.avgDelay > 0)
            .sort((a, b) => b.c.avgDelay - a.c.avgDelay)
            .slice(0, 3)
            .map(e => ({ stopName: e.x.stopName, lineCode: e.x.lineCode, agencyId: 'moventis', avgDelay: e.c.avgDelay, arrivalCount: e.c.sampleCount }))
        }));

      const rankingMostDelayed = (delays.byLine || []).map(l => ({
        lineCode: l.lineCode,
        name: l.lineName || lineMeta.get(l.lineCode)?.name || 'Moventis',
        agency: 'Moventis',
        agencyId: 'moventis',
        visitCount: Number(l.observations) || 0,
        sampleCount: Number(l.observations) || 0,
        avgDelay: Number(l.avgDelayMins) || 0,
        maxDelay: Number(l.maxDelayMins) || 0,
        onTimePercentage: Number(l.onTimePct) || 0,
        earlyPercentage: Number(l.earlyPct) || 0,
        latePercentage: Number(l.latePct) || 0
      }));

      const movOp = {
        agencyId: 'moventis',
        agency: 'Moventis',
        shortName: 'Moventis',
        mode: 'bus',
        tier: 'predicted',
        method: 'stop_predictions',
        onTimeMaxMins: onMax,
        hourlyDelays
      };

      const obsCount = Number(sum.observations) || 0;
      const linesCount = Number(sum.linesCount) || rankingMostDelayed.length;
      return {
        isRail: true,
        isMoventis: true,
        railOp: movOp,
        summary: {
          totalRecordedArrivals: obsCount,
          totalStopVisits: obsCount,
          monitoredLinesCount: linesCount,
          hoursAnalyzed: sum.hours || this.currentHours || 24,
          networkPunctualityPct: sum.onTimePct,
          earlyPct: sum.earlyPct ?? 0,
          latePct: sum.latePct ?? 0,
          networkAvgDelay: sum.avgDelayMins,
          networkMaxDelay: sum.maxDelayMins
        },
        hourlyDelays: [],
        peakHours,
        rankingMostDelayed,
        allStopDelays: stops,
        rankingWorstStops: stops.filter(x => x.isBottleneck),
        agencyStats: [{
          agency: 'Moventis',
          agencyId: 'moventis',
          mode: 'bus',
          totalVisits: obsCount,
          totalSamples: obsCount,
          linesCount,
          avgDelay: sum.avgDelayMins,
          maxDelay: sum.maxDelayMins,
          onTimePct: sum.onTimePct,
          earlyPct: sum.earlyPct ?? 0,
          latePct: sum.latePct ?? 0,
          onTimeMaxMins: onMax,
          tier: 'predicted'
        }]
      };
    },

    // Delay distribution bucket bar + 7-day daily punctuality trend + live
    // followed lines table, appended below the core report for Moventis.
    renderMoventisExtras(m) {
      const delays = m?.delays || {};
      const sum = delays.summary || {};
      const onMax = Number(sum.onTimeMaxMins) || 3;
      const b = sum.buckets || {};
      const parts = [
        ['early', Number(b.early) || 0, this.t('ops.bucketEarly')],
        ['ontime', Number(b.onTime) || 0, this.t('ops.bucketOnTime', { max: onMax })],
        ['late', Number(b.late15) || 0, this.t('ops.bucketLate15', { from: onMax + 1 })],
        ['late30', Number(b.late30) || 0, this.t('ops.bucketLate30')],
        ['late60', Number(b.late60) || 0, this.t('ops.bucketLate60')],
        ['severe', Number(b.lateOver60) || 0, this.t('ops.bucketSevere')]
      ];
      const bucketTotal = parts.reduce((n, p) => n + p[1], 0);
      let bucketHtml = '';
      if (bucketTotal > 0) {
        let x = 0;
        const rects = parts.filter(p => p[1] > 0).map(([cls, n, label]) => {
          const w = (n / bucketTotal) * 100;
          const r = `<rect class="op-seg op-seg-${cls}" x="${x.toFixed(3)}%" y="0" width="${w.toFixed(3)}%" height="100%"><title>${this.esc(label)}: ${n}</title></rect>`;
          x += w;
          return r;
        }).join('');
        const pctSuffix = this.lang() === 'en' ? '%' : ' %';
        const legend = parts.map(([cls, n, label]) => `<li><span class="op-dot op-seg-${cls}" aria-hidden="true"></span>${this.esc(label)} <strong>${Math.round((n / bucketTotal) * 100)}${pctSuffix}</strong></li>`).join('');
        bucketHtml = `<svg class="op-bar" role="img" aria-label="${this.esc(this.t('ops.distAria'))}" preserveAspectRatio="none" viewBox="0 0 100 10">${rects}</svg><ul class="op-legend">${legend}</ul>`;
      }

      const daily = Array.isArray(delays.daily) ? delays.daily : [];
      let dailyHtml = '';
      if (daily.length > 0) {
        const todayIso = new Date().toISOString().slice(0, 10);
        const fmtDay = iso => new Date(`${iso}T12:00:00Z`).toLocaleDateString(this.locale(), { day: 'numeric', month: 'short', timeZone: 'UTC' });
        const cols = daily.map(r => {
          const pct = Number(r.onTimePct) || 0;
          const tone = pct >= 85 ? 'good' : pct >= 65 ? 'mid' : 'bad';
          const dt = new Date(`${r.date}T12:00:00Z`);
          const lbl = r.date === todayIso ? this.t('ops.trendToday') : `${dt.getUTCDate()}/${dt.getUTCMonth() + 1}`;
          const avgStr = `${Number(r.avgDelayMins) > 0 ? '+' : ''}${this.dec(Number(r.avgDelayMins || 0).toFixed(1))} min`;
          const tip = this.t('ops.trendTooltip', { day: fmtDay(r.date), pct: `${this.dec(pct.toFixed(1))}%`, avg: avgStr, visits: r.observations });
          return `<div class="hourly-bar-col" title="${this.esc(tip)}"><div class="hourly-bar-track"><span class="hourly-bar-val">${Math.round(pct)}%</span><div class="hourly-bar-fill op-fill-${tone}" data-bar-h="${Math.round(Math.max(6, pct))}"></div></div><span class="hourly-bar-label">${this.esc(lbl)}</span></div>`;
        }).join('');
        const trendTitle = this.t('dades.movDailyTitle', { max: onMax });
        const trendChart = window.TransitUtils.renderScrollableRegion({
          className: 'hourly-chart-container op-chart is-trend',
          label: trendTitle,
          content: `<div class="hourly-chart-track" role="img" aria-label="${this.esc(trendTitle)}">${cols}</div>`
        });
        dailyHtml = `<div class="op-trend-block"><div class="hourly-chart-header"><h4 class="hourly-chart-title">${this.esc(trendTitle)}</h4></div>${trendChart}</div>`;
      }

      const distCard = (bucketHtml || dailyHtml) ? `
        <div class="observatori-table-container dades-mov-section">
          <div class="observatori-table-header-row"><h3 class="observatori-table-title"><span>${this.esc(this.t('dades.movDistTitle'))}</span></h3></div>
          <div class="dades-mov-dist-body">${bucketHtml}${dailyHtml}</div>
        </div>` : '';

      return distCard + this.renderMoventisLinesTableHtml(m);
    },

    renderMoventisLinesTableHtml(m) {
      const lines = m?.lines || [];
      const counts = new Map();
      const byLineCounts = m?.vehicleCountsByLine;
      if (byLineCounts && typeof byLineCounts === 'object') {
        for (const [code, cnt] of Object.entries(byLineCounts)) {
          const num = Number(cnt);
          if (Number.isFinite(num)) counts.set(code, num);
        }
      } else {
        for (const v of m?.vehicles || []) counts.set(v.lineCode, (counts.get(v.lineCode) || 0) + 1);
      }
      const byLine = new Map();
      for (const r of m?.delays?.byLine || []) byLine.set(r.lineCode, r);
      const fmtSignedMin = v => {
        if (v === null || v === undefined || !Number.isFinite(Number(v))) return '—';
        const n = Number(v);
        return `${n > 0 ? '+' : ''}${this.dec(n.toFixed(1))} min`;
      };
      const fmtPct = v => (v === null || v === undefined || !Number.isFinite(Number(v)) ? '—' : `${this.dec(Number(v).toFixed(1))}%`);
      const rows = lines.map(l => {
        const routes = l.routes || [];
        const n = counts.get(l.code) || 0;
        const dl = byLine.get(l.code);
        return `<tr><td class="sticky-col"><span class="observatori-line-badge" data-line="${this.esc(`moventis:${l.code}`)}">${this.esc(l.code)}</span> <span class="dades-mov-name">${this.esc(l.name || '')}</span></td>
          <td>${routes.length ? this.esc([...new Set(routes.map(r => r.dest).filter(Boolean))].join(' · ')) : `<span class="dades-mov-muted">${this.esc(this.t('dades.movNoRoutes'))}</span>`}</td>
          <td>${routes.reduce((a, r) => a + (r.stops || 0), 0)}</td>
          <td>${n}</td>
          <td>${dl ? this.esc(fmtSignedMin(dl.avgDelayMins)) : '—'}</td>
          <td>${dl ? this.esc(`${fmtPct(dl.onTimePct)} (${dl.observations})`) : '—'}</td>
          <td>${l.lineRef && routes.length ? `<a class="btn-secondary dades-mov-open" href="/#l${this.esc(l.lineRef)}">${this.esc(this.t('dades.movOpen'))}</a>` : ''}</td></tr>`;
      }).join('');
      return `
        <div class="observatori-table-container dades-mov-section">
          <div class="observatori-table-header-row"><h3 class="observatori-table-title"><span>${this.esc(this.t('dades.movLinesTitle'))}</span></h3></div>
          ${lines.length ? this.renderScrollableTableWrapper({
            label: this.t('dades.movLinesTitle'),
            content: `<table class="observatori-table"><caption class="sr-only">${this.esc(this.t('dades.movLinesTitle'))}</caption><thead><tr>
            <th class="sticky-col" scope="col">${this.esc(this.t('dades.contrastColLine'))}</th><th scope="col">${this.esc(this.t('dades.movColRoutes'))}</th><th scope="col">${this.esc(this.t('dades.ecColStops'))}</th><th scope="col">${this.esc(this.t('dades.movColBuses'))}</th><th scope="col">${this.esc(this.t('dades.movColAvgDelay'))}</th><th scope="col">${this.esc(this.t('dades.movColOnTime'))}</th><th scope="col"><span class="sr-only">${this.esc(this.t('dades.movOpen'))}</span></th>
          </tr></thead><tbody>${rows}</tbody></table>`
          }) : `<p class="dades-mov-muted">${this.esc(this.t('dades.movNoLines'))}</p>`}
        </div>`;
    },

    // Fallback warming view while Moventis has 0 delay observations in the period.
    renderMoventisScope(container, m) {
      container.innerHTML = `
        <p class="dades-rail-scope-note">${this.esc(this.t('dades.movScopeNote'))}</p>
        <p class="dades-mov-muted">${this.esc(this.t('dades.movDelayWarming'))}</p>
        ${this.renderMoventisLinesTableHtml(m)}`;
      this.initObservatoriTableScrolls();
    },

    clearOperatorComparison() {
      const operators = document.getElementById('journalism-operators-container');
      if (operators) operators.innerHTML = '';
    },

    _formatObservatoriError(err, fallbackKey = 'common.errUnavailable') {
      if (!err) return this.t(fallbackKey);
      if (err.name === 'TimeoutError') return this.t('common.errTimeout');
      if (typeof err.status === 'number' && err.status > 0) return this.t('common.errHttp', { status: err.status });
      return this.t('common.errNetwork');
    },

    renderObservatoriError(container, message, { onRetry = null, retryLabel = null, compact = false, retryId = '' } = {}) {
      if (!container) return;
      container._onObservatoriRetry = typeof onRetry === 'function' ? onRetry : null;
      const idAttr = retryId ? ` id="${this.esc(retryId)}"` : '';
      const retryHtml = typeof onRetry === 'function'
        ? `<button type="button" class="btn-primary observatori-retry-btn"${idAttr} data-observatori-retry><span>${this.esc(retryLabel || this.t('dades.mRetryBtn'))}</span></button>`
        : '';
      container.innerHTML = `<div class="observatori-error-state${compact ? ' is-compact' : ''}" role="alert"><div class="observatori-error-msg u-text-danger">${this.esc(message)}</div>${retryHtml}</div>`;
      if (typeof onRetry === 'function') {
        const btn = (retryId && document.getElementById(retryId)) || container.querySelector?.('[data-observatori-retry]');
        if (btn && typeof btn.addEventListener === 'function') btn.addEventListener('click', () => onRetry());
      }
    },

    _scopeTabLabel(tab) {
      if (tab === 'termometre') return this.t('dades.tabTermometre');
      if (tab === 'incidents') return this.t('dades.tabIncidents');
      if (tab === 'monthly') return this.t('dades.tabMonthly');
      return tab || '';
    },

    _renderScopeNotice(tab) {
      const el = document.getElementById('dades-scope-notice');
      this._scopeNoticeTab = tab || null;
      if (!el) return;
      if (!tab) { el.hidden = true; el.innerHTML = ''; return; }
      const tabName = this._scopeTabLabel(tab);
      el.hidden = false;
      el.innerHTML = `<div class="observatori-filter-notice-body"><span>${this.esc(this.t('common.scopeBusOnlyNotice', { tab: tabName }))}</span></div><div class="dades-scope-notice-actions"><button type="button" class="observatori-action-btn btn-secondary btn-sm" data-scope-return-bus>${this.esc(this.t('common.scopeReturnBus'))}</button><button type="button" class="observatori-action-btn btn-secondary btn-sm" data-scope-notice-dismiss aria-label="${this.esc(this.t('common.scopeDismissNotice'))}">✕</button></div>`;
    },

    _clearScopeNotice() {
      this._scopeNoticeTab = null;
      const el = document.getElementById('dades-scope-notice');
      if (el) { el.hidden = true; el.innerHTML = ''; }
    },

    _handleBusOnlyScopeTab(curScope) {
      if (curScope && curScope !== 'bus' && this.currentTab !== 'journalism') {
        this._savedBusOnlyTab = this.currentTab;
        this.setView('overview', { keepSavedBusTab: true });
        this._renderScopeNotice(this._savedBusOnlyTab);
        this.syncGpsGapScope();
        return true;
      }
      if ((!curScope || curScope === 'bus') && this._savedBusOnlyTab) {
        const restoreTab = this._savedBusOnlyTab;
        this._savedBusOnlyTab = null;
        this._clearScopeNotice();
        this.setView(restoreTab);
        return true;
      }
      if (!curScope || curScope === 'bus') this._clearScopeNotice();
      return false;
    }
  });
})();
