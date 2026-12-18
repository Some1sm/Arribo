/* Dades: pure formatting, charts, scorecards, and line drill-down renderers
 * for per-operator punctuality. Attaches helpers to window.__ArriboOperators.
 * Classes and design tokens only: no inline styles (design_system_test). */
(function () {
  'use strict';

  const lang = () => (window.ArriboI18n ? window.ArriboI18n.lang : 'ca');
  const locale = () => (lang() === 'en' ? 'en-GB' : (lang() === 'es' ? 'es-ES' : 'ca-ES'));
  const dec = v => (lang() === 'en' ? String(v) : String(v).replace('.', ','));
  const escCss = (s) => (typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(s) : String(s));

  const fmtMin = v => (v === null || v === undefined) ? '—' : `${v > 0 ? '+' : ''}${dec(v)} min`;
  const fmtPct = v => (v === null || v === undefined) ? '—' : (lang() === 'en' ? `${v}%` : `${dec(v)} %`);
  const resolveOnTimeMax = onTimeMax => (onTimeMax !== null && onTimeMax !== undefined && onTimeMax !== '' && Number.isFinite(Number(onTimeMax))) ? Number(onTimeMax) : 5;
  const delayClass = (v, onTimeMax = 5) => {
    const max = resolveOnTimeMax(onTimeMax);
    return v === null || v === undefined ? '' : v > 15 ? 'op-severe' : v > max ? 'op-late' : v < -1 ? 'op-early' : 'op-ontime';
  };
  // KpiTile verdict modifiers: only for figures that are themselves a verdict.
  const delayVerdict = (v, onTimeMax = 5) => {
    const max = resolveOnTimeMax(onTimeMax);
    return v === null || v === undefined ? '' : v > 15 ? ' is-bad' : v > max ? ' is-warn' : v >= -1 ? ' is-good' : '';
  };

  const TIER_CHIPS = {
    measured: 'chip-live',
    predicted: 'chip-estimated',
    timetable: 'chip-scheduled'
  };
  const KNOWN_METHODS = new Set(['gps', 'operator_delay', 'operator_prediction']);

  function tierBadge(tier, title) {
    const mod = TIER_CHIPS[tier];
    if (!mod) return '';
    const tip = title ? ` title="${window.TransitUtils.esc(title)}"` : '';
    return `<span class="chip chip-plain ${mod}" data-tier="${window.TransitUtils.esc(tier)}"${tip}>${window.TransitUtils.esc(window.TransitUtils.t(`tier.${tier}`))}</span>`;
  }

  function methodLine(method) {
    const key = method === 'operator_gps' ? 'gps' : method;
    if (!KNOWN_METHODS.has(key)) return '';
    return `<p class="op-method" data-method="${window.TransitUtils.esc(method)}">${window.TransitUtils.esc(window.TransitUtils.t(`tier.method.${key}`))}</p>`;
  }

  function dayList(from, to) {
    const out = [];
    const d = new Date(`${from}T00:00:00Z`);
    const end = new Date(`${to}T00:00:00Z`);
    for (let i = 0; d <= end && i < 400; i++) {
      out.push(d.toISOString().slice(0, 10));
      d.setUTCDate(d.getUTCDate() + 1);
    }
    return out;
  }

  const dayFormatters = new Map();
  const fmtDay = iso => {
    const loc = locale();
    let fmt = dayFormatters.get(loc);
    if (!fmt) {
      fmt = new Intl.DateTimeFormat(loc, { day: 'numeric', month: 'short', timeZone: 'UTC' });
      dayFormatters.set(loc, fmt);
    }
    return fmt.format(new Date(`${iso}T12:00:00Z`));
  };

  // Column chart in the component Mataró's hourly delay chart uses
  // (.hourly-chart-*: value above each bar, label under it, gradient fill),
  // so the train charts read like the bus ones. Colours are classes
  // (op-fill-good / mid / bad / none) and heights are set after rendering
  // from data-bar-h (applyBarHeights): no inline style attributes.
  function columnChart({ title, legend, cols, aria, dense, extra, trend }) {
    const legendHtml = legend.map(([tone, label]) => `<div class="hourly-legend-item"><span class="hourly-legend-dot op-fill-${tone}" aria-hidden="true"></span><span>${window.TransitUtils.esc(label)}</span></div>`).join('');
    const colsHtml = cols.map(c => `<div class="hourly-bar-col" title="${window.TransitUtils.esc(c.tip)}"><div class="hourly-bar-track"><span class="hourly-bar-val">${window.TransitUtils.esc(c.val)}</span><div class="hourly-bar-fill op-fill-${c.tone}${c.partial ? ' is-partial' : ''}" data-bar-h="${Math.round(c.h)}"></div></div><span class="hourly-bar-label">${window.TransitUtils.esc(c.label)}</span></div>`).join('');
    return `<div class="hourly-chart-header"><h5 class="hourly-chart-title">${window.TransitUtils.esc(title)}</h5><div class="hourly-chart-legend">${legendHtml}</div></div>
      ${extra || ''}
      <div class="hourly-chart-container op-chart${dense ? ' is-dense' : ''}${trend ? ' is-trend' : ''}" role="img" aria-label="${window.TransitUtils.esc(aria)}">${colsHtml}</div>`;
  }

  function applyBarHeights(root) {
    root?.querySelectorAll('[data-bar-h]').forEach(el => { el.style.height = `${el.dataset.barH}%`; });
  }

  function trendHtml(d, failed, trendDays) {
    const pills = [30, 90].map(n => `<button type="button" class="pill${n === trendDays ? ' is-active' : ''}" aria-pressed="${n === trendDays}" data-op-trend-days="${n}">${window.TransitUtils.esc(window.TransitUtils.t('dades.gpsPeriodDays', { n }))}</button>`).join('');
    const pillGroup = `<div class="op-trend-pills" role="group" aria-label="${window.TransitUtils.esc(window.TransitUtils.t('ops.trendPeriod'))}">${pills}</div>`;
    const title = window.TransitUtils.t('ops.trendTitle', { max: d ? d.onTimeMaxMins : 5 });
    if (!d || !d.firstDate || !d.total) {
      const msg = !d ? window.TransitUtils.t(failed ? 'ops.loadError' : 'ops.loading') : window.TransitUtils.t('ops.trendEmpty');
      return `<div class="hourly-chart-header"><h5 class="hourly-chart-title">${window.TransitUtils.esc(title)}</h5>${pillGroup}</div><p class="op-empty">${window.TransitUtils.esc(msg)}</p>`;
    }
    const start = d.firstDate > d.from ? d.firstDate : d.from;
    const days = dayList(start, d.to);
    const byDate = new Map((d.daily || []).map(r => [r.date, r]));
    const dense = days.length > 31;
    const dayLabel = (day, i) => {
      const dt = new Date(`${day}T12:00:00Z`);
      if (day === d.to) return window.TransitUtils.t('ops.trendToday');
      if (dense && dt.getUTCDay() !== 1) return ''; // dense: Mondays only
      return i === 0 || dt.getUTCDate() === 1 ? `${dt.getUTCDate()}/${dt.getUTCMonth() + 1}` : String(dt.getUTCDate());
    };
    const cols = days.map((day, i) => {
      const r = byDate.get(day);
      if (!r) return { tone: 'none', h: 4, val: '—', label: dayLabel(day, i), tip: window.TransitUtils.t('ops.trendNoData', { day: fmtDay(day) }) };
      const pct = Number(r.onTimePct) || 0;
      const tip = window.TransitUtils.t(r.partialReason === 'first_day' ? 'ops.trendTooltipFirst' : (r.partial ? 'ops.trendTooltipPartial' : 'ops.trendTooltip'), { day: fmtDay(day), pct: fmtPct(r.onTimePct), avg: fmtMin(r.avgDelay), visits: r.visits })
        + (typeof r.cancelled === 'number' ? ` · ${window.TransitUtils.t('ops.trendCancelled', { n: r.cancelled })}` : '');
      return { tone: pct >= 90 ? 'good' : pct >= 75 ? 'mid' : 'bad', partial: r.partial, h: Math.max(6, pct), val: `${Math.round(pct)}%`, label: dayLabel(day, i), tip };
    });
    const tot = d.total;
    const summary = window.TransitUtils.t('ops.trendSummary', { pct: fmtPct(tot.onTimePct), avg: fmtMin(tot.avgDelay), days: tot.daysWithData, visits: tot.visits })
      + (typeof tot.cancelled === 'number' ? ` · ${window.TransitUtils.t('ops.trendSummaryCancelled', { n: tot.cancelled })}` : '');
    const notes = [];
    if (d.firstDate > d.from) notes.push(window.TransitUtils.t('ops.trendSince', { day: fmtDay(d.firstDate) }));
    // Cancellations were collected later than visits: said, so earlier days are not read as none.
    if (d.cancellationsSince && d.cancellationsSince > start) notes.push(window.TransitUtils.t('ops.trendCancelSince', { day: fmtDay(d.cancellationsSince) }));
    if (days.some(day => byDate.get(day)?.partial)) notes.push(window.TransitUtils.t('ops.trendPartialNote'));
    const since = notes.length ? `<p class="op-muted op-trend-note">${window.TransitUtils.esc(notes.join(' '))}</p>` : '';
    return columnChart({
      title,
      legend: [['good', window.TransitUtils.t('ops.trendBandGood')], ['mid', window.TransitUtils.t('ops.trendBandMid')], ['bad', window.TransitUtils.t('ops.trendBandBad')], ['none', window.TransitUtils.t('dades.gpsNoDataShort')]],
      cols,
      dense,
      trend: true,
      aria: window.TransitUtils.t('ops.trendAria', { summary }),
      extra: `<div class="op-trend-sub"><p class="op-trend-summary">${window.TransitUtils.esc(summary)}</p>${pillGroup}</div>`
    }) + since;
  }

  // Average delay by hour of the day for one line. Tones by the hour's
  // average delay: up to 2 min, 2 to the rail on-time bound, beyond it.
  function hourStrip(rows, onTimeMax) {
    if (!rows.length) return '';
    const byHour = new Map(rows.map(r => [Number(r.hour), r]));
    // In service-day order (from 04 h, after-midnight trains last), the
    // span between the first and the last hour with data on that order:
    // the night hours with no trains are not drawn as gaps.
    const serviceOrder = hr => (hr + 20) % 24;
    const ordered = rows.map(r => serviceOrder(Number(r.hour)));
    const first = Math.min(...ordered);
    const last = Math.max(...ordered);
    const max = Math.max(2, ...rows.map(r => Math.abs(Number(r.avgDelay) || 0)));
    const cols = [];
    for (let k = first; k <= last; k++) {
      const hr = (k + 4) % 24;
      const r = byHour.get(hr);
      if (!r) {
        cols.push({ tone: 'none', h: 4, val: '—', label: `${hr}h`, tip: window.TransitUtils.t('ops.hourNoData', { hour: hr }) });
        continue;
      }
      const d = Number(r.avgDelay) || 0;
      const tone = d > onTimeMax ? 'bad' : d > 2 ? 'mid' : 'good';
      cols.push({ tone, h: Math.max(6, (Math.abs(d) / max) * 100), val: `${d > 0 ? '+' : d < 0 ? '−' : ''}${dec(Math.abs(d))}m`, label: `${hr}h`, tip: window.TransitUtils.t('ops.hourTooltip', { hour: hr, avg: fmtMin(r.avgDelay), visits: r.visits }) });
    }
    return columnChart({
      title: window.TransitUtils.t('ops.hourStripCaption'),
      legend: [['good', window.TransitUtils.t('ops.hourBandGood')], ['mid', window.TransitUtils.t('ops.hourBandMid', { max: onTimeMax })], ['bad', window.TransitUtils.t('ops.hourBandBad', { max: onTimeMax })]],
      cols,
      aria: window.TransitUtils.t('ops.hourStripAria')
    });
  }

  // Stacked bar of the delay buckets as SVG (widths are attributes, not styles).
  function bucketBar(op) {
    const b = op.buckets || {};
    const parts = [
      ['early', b.early, window.TransitUtils.t('ops.bucketEarly')],
      ['ontime', b.onTime, window.TransitUtils.t('ops.bucketOnTime', { max: op.onTimeMaxMins })],
      ['late', b.late15, window.TransitUtils.t('ops.bucketLate15', { from: op.onTimeMaxMins + 1 })],
      ['late30', b.late30, window.TransitUtils.t('ops.bucketLate30')],
      ['late60', b.late60, window.TransitUtils.t('ops.bucketLate60')],
      ['severe', b.lateOver60, window.TransitUtils.t('ops.bucketSevere')]
    ];
    const total = parts.reduce((n, p) => n + (p[1] || 0), 0);
    if (!total) return '';
    let x = 0;
    const rects = parts.filter(p => p[1] > 0).map(([cls, n, label]) => {
      const w = (n / total) * 100;
      const r = `<rect class="op-seg op-seg-${cls}" x="${x.toFixed(3)}%" y="0" width="${w.toFixed(3)}%" height="100%"><title>${window.TransitUtils.esc(label)}: ${n}</title></rect>`;
      x += w;
      return r;
    }).join('');
    const pctSuffix = lang() === 'en' ? '%' : ' %';
    const legend = parts.map(([cls, n, label]) => `<li><span class="op-dot op-seg-${cls}" aria-hidden="true"></span>${window.TransitUtils.esc(label)} <strong>${Math.round(((n || 0) / total) * 100)}${pctSuffix}</strong></li>`).join('');
    return `<svg class="op-bar" role="img" aria-label="${window.TransitUtils.esc(window.TransitUtils.t('ops.distAria'))}" preserveAspectRatio="none" viewBox="0 0 100 10">${rects}</svg><ul class="op-legend">${legend}</ul>`;
  }

  function feedLine(op) {
    const f = op.feed;
    if (!f) return `<p class="op-feed"><span class="chip chip-estimated">${window.TransitUtils.esc(window.TransitUtils.t('ops.feedPaused'))}</span></p>`;
    const bits = [];
    const liveKey = op.mode === 'bus' ? 'ops.feedLiveBuses' : (op.mode === 'tram' ? 'ops.feedLiveTrams' : 'ops.feedLiveTrains');
    if (f.vehiclesNow !== undefined) bits.push(window.TransitUtils.t(liveKey, { n: f.vehiclesNow }));
    if (f.fetchAgeSec !== undefined) bits.push(window.TransitUtils.t('ops.feedAgeSec', { n: f.fetchAgeSec }));
    const err = f.vehiclesError || f.tripUpdatesError;
    const chip = err
      ? `<span class="chip chip-danger">${window.TransitUtils.esc(bits.concat(window.TransitUtils.t('ops.feedError', { err })).join(' · '))}</span>`
      : `<span class="chip chip-live">${window.TransitUtils.esc(bits.join(' · ') || window.TransitUtils.t('ops.feedLive'))}</span>`;
    const dropped = f.implausibleDropped
      ? ` <span class="op-dropped-chip" title="${window.TransitUtils.esc(window.TransitUtils.t('ops.feedDropped', { n: f.implausibleDropped }))}">${window.TransitUtils.esc(window.TransitUtils.t('ops.feedDroppedShort', { n: f.implausibleDropped }))}</span>`
      : '';
    return `<p class="op-feed">${chip}${dropped}</p>`;
  }

  function linesTable(op, openLine) {
    if (!op.lines || !op.lines.length) return '';
    // Cancellations per line, when the operator reports them (rail).
    const hasCancel = op.mode === 'rail' && op.lines.some(l => typeof l.cancelled === 'number');
    const rows = op.lines.map(l => `<tr><th scope="row"><button type="button" class="op-line-btn" data-op-agency="${window.TransitUtils.esc(op.id)}" data-op-line="${window.TransitUtils.esc(l.line)}" aria-expanded="${String(Boolean(openLine && openLine.agency === op.id && openLine.line === l.line))}" title="${window.TransitUtils.esc(window.TransitUtils.t('ops.lineDetailTitle', { line: l.line }))}"><span class="line-badge" data-line="${window.TransitUtils.esc(`${op.id}:${l.line}`)}">${window.TransitUtils.esc(l.line)}</span></button></th><td class="${delayClass(l.avgDelay, op.onTimeMaxMins)}">${window.TransitUtils.esc(fmtMin(l.avgDelay))}</td><td>${window.TransitUtils.esc(fmtPct(l.onTimePct))}</td><td>${window.TransitUtils.esc(fmtMin(l.maxDelay))}</td><td>${l.visits}</td>${hasCancel ? `<td class="${l.cancelled > 0 ? 'op-severe' : ''}">${Number(l.cancelled) || 0}</td>` : ''}</tr>`).join('');
    return `<div class="op-table-wrap"><table class="op-table"><caption>${window.TransitUtils.esc(window.TransitUtils.t('ops.linesCaption'))}</caption><thead><tr><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('dades.contrastColLine'))}</th><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('ops.colAvgDelay'))}</th><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('ops.colPunctuality'))}</th><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('ops.colMax'))}</th><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('dades.contrastColVisits'))}</th>${hasCancel ? `<th scope="col" title="${window.TransitUtils.esc(window.TransitUtils.t('ops.kpiCancelledTitle'))}">${window.TransitUtils.esc(window.TransitUtils.t('ops.colCancelled'))}</th>` : ''}</tr></thead><tbody>${rows}</tbody></table></div>`;
  }

  function stationsList(op) {
    if (!op.worstStations || !op.worstStations.length) return '';
    const items = op.worstStations.map(s => `<li><span class="op-station">${window.TransitUtils.esc(s.station)}</span><span class="${delayClass(s.avgDelay, op.onTimeMaxMins)}">${window.TransitUtils.esc(fmtMin(s.avgDelay))}</span><span class="op-muted">${window.TransitUtils.esc(window.TransitUtils.t('dades.contrastVisitsTip', { n: s.visits }))}</span></li>`).join('');
    const titleKey = op.mode === 'rail' ? 'ops.worstStationsTitle' : 'ops.worstStopsTitle';
    return `<div class="op-stations"><h4>${window.TransitUtils.esc(window.TransitUtils.t(titleKey))}</h4><ol>${items}</ol></div>`;
  }

  function card(op, ctx) {
    const isTimetable = op.tier === 'timetable';
    const empty = !op.visits;
    const isBus = op.mode === 'bus';
    const isTram = op.mode === 'tram';
    const visitsKey = isBus || isTram ? 'dades.colVisits' : 'ops.kpiVisits';
    const vehiclesKey = isBus ? 'ops.kpiBuses' : (isTram ? 'ops.kpiTrams' : 'ops.kpiTrains');
    const showCancelled = op.mode === 'rail' && typeof op.cancelled === 'number';
    const badge = tierBadge(op.tier, op.source);
    const method = methodLine(op.method);
    const fallbackChip = badge || isTimetable
      ? ''
      : `<span class="chip chip-scheduled" title="${window.TransitUtils.esc(op.source)}">${window.TransitUtils.esc(window.TransitUtils.t('ops.realtimeForecast'))}</span>`;
    const trendEntry = ctx.getTrend(op.id, '');
    return `<article class="card-inset op-operator" aria-labelledby="op-${window.TransitUtils.esc(op.id)}"${op.tier ? ` data-operator-tier="${window.TransitUtils.esc(op.tier)}"` : ''}>
      <header class="op-card-header">
        <div class="op-card-head">
          <div class="op-head-title">
            <h4 id="op-${window.TransitUtils.esc(op.id)}" class="op-name">${window.TransitUtils.esc(op.name)}</h4>
            ${badge}
          </div>
          ${fallbackChip}
        </div>
        ${method}
      </header>
      ${isTimetable ? `<p class="op-empty" data-tier-empty="timetable">${window.TransitUtils.esc(window.TransitUtils.t('tier.noRealtime'))}</p>` : (empty ? `<p class="op-empty">${window.TransitUtils.esc(window.TransitUtils.t('ops.noVisitsPeriod'))}</p>` : `
      <div class="op-kpis">
        <div class="kpi"><span class="kpi-label">${window.TransitUtils.esc(window.TransitUtils.t('ops.kpiPunctuality', { max: op.onTimeMaxMins }))}</span><span class="kpi-value">${window.TransitUtils.esc(fmtPct(op.onTimePct))}</span></div>
        <div class="kpi"><span class="kpi-label">${window.TransitUtils.esc(window.TransitUtils.t('ops.colAvgDelay'))}</span><span class="kpi-value${delayVerdict(op.avgDelay, op.onTimeMaxMins)}">${window.TransitUtils.esc(fmtMin(op.avgDelay))}</span></div>
        <div class="kpi"><span class="kpi-label">${window.TransitUtils.esc(window.TransitUtils.t('ops.kpiMaxDelay'))}</span><span class="kpi-value">${window.TransitUtils.esc(fmtMin(op.maxDelay))}</span></div>
        <div class="kpi"><span class="kpi-label">${window.TransitUtils.esc(window.TransitUtils.t(visitsKey))}</span><span class="kpi-value">${op.visits}</span></div>
        <div class="kpi"><span class="kpi-label">${window.TransitUtils.esc(window.TransitUtils.t(vehiclesKey))}</span><span class="kpi-value">${op.trips}</span></div>
        ${showCancelled ? `<div class="kpi" title="${window.TransitUtils.esc(window.TransitUtils.t('ops.kpiCancelledTitle'))}"><span class="kpi-label">${window.TransitUtils.esc(window.TransitUtils.t('dades.allKpiCancelled'))}</span><span class="kpi-value${op.cancelled > 0 ? ' is-bad' : ''}">${op.cancelled}</span></div>` : ''}
      </div>
      ${bucketBar(op)}
      ${op.hasHistory === false ? '' : `<div class="op-trend-block" id="op-trend-${window.TransitUtils.esc(op.id)}">${trendHtml(trendEntry.data, trendEntry.failed, ctx.trendDays)}</div>`}
      ${linesTable(op, ctx.openLine)}
      <div class="op-line-detail" id="op-line-detail-${window.TransitUtils.esc(op.id)}" aria-live="polite"></div>
      ${stationsList(op)}`)}
      ${op.source ? `<details class="op-source"><summary>${window.TransitUtils.esc(window.TransitUtils.t('ops.sourceQuestion'))}</summary><p>${window.TransitUtils.esc(op.source)}</p></details>` : ''}
      <div class="op-card-footer">
        ${isTimetable ? '' : feedLine(op)}
        ${isTimetable ? '' : `<button type="button" class="btn btn-ghost btn-sm op-card-inspect" data-jump-scope="${window.TransitUtils.esc(op.id)}">${window.TransitUtils.esc(window.TransitUtils.t('ops.inspectOperator'))}</button>`}
      </div>
    </article>`;
  }

  function renderTierGroup(tier, ops, headingKey, noteKey, ctx) {
    if (!ops.length) return '';
    const headingId = `op-tier-heading-${tier}`;
    return `<section class="op-tier-group" data-tier-group="${window.TransitUtils.esc(tier)}" aria-labelledby="${headingId}">
      <header class="op-tier-group-head">
        <h4 id="${headingId}" class="op-tier-group-title">${window.TransitUtils.esc(window.TransitUtils.t(headingKey))}</h4>
        ${tierBadge(tier)}
      </header>
      ${noteKey ? `<p class="op-tier-group-note">${window.TransitUtils.esc(window.TransitUtils.t(noteKey))}</p>` : ''}
      <div class="op-grid">${ops.map(op => card(op, ctx)).join('')}</div>
    </section>`;
  }

  function lineDetailHtml(d, ctx) {
    if (!d.visits) return `<p class="op-empty">${window.TransitUtils.esc(window.TransitUtils.t('ops.lineEmpty', { line: d.line }))}</p>`;
    const opMeta = ctx.lastOps.find(o => o.id === d.agencyId);
    const hasHist = !opMeta || opMeta.hasHistory !== false;
    const rows = d.stations.map(s => `<tr${s.onProfile === false ? ' class="op-off-profile"' : ''}><th scope="row">${window.TransitUtils.esc(s.station)}</th><td class="${delayClass(s.avgDelay, d.onTimeMaxMins || opMeta?.onTimeMaxMins)}">${window.TransitUtils.esc(fmtMin(s.avgDelay))}</td><td>${window.TransitUtils.esc(fmtPct(s.onTimePct))}</td><td>${window.TransitUtils.esc(fmtMin(s.maxDelay))}</td><td>${s.visits}</td></tr>`).join('');
    const order = d.stationOrder === 'line' ? window.TransitUtils.t('ops.orderLine') : window.TransitUtils.t('ops.orderDelay');
    const trendEntry = ctx.getTrend(d.agencyId, d.line);
    return `<div class="op-line-detail-head"><h5><span class="line-badge" data-line="${window.TransitUtils.esc(`${d.agencyId}:${d.line}`)}">${window.TransitUtils.esc(d.line)}</span> ${window.TransitUtils.esc(window.TransitUtils.t('dades.contrastVisitsTip', { n: d.visits }))}</h5><button type="button" class="btn btn-ghost btn-sm" data-op-line-close>${window.TransitUtils.esc(window.TransitUtils.t('ops.close'))}</button></div>
      ${hourStrip(d.byHour || [], d.onTimeMaxMins || 5)}
      ${hasHist ? `<div class="op-trend-block" id="op-trend-line-${window.TransitUtils.esc(d.agencyId)}" data-line="${window.TransitUtils.esc(d.line)}">${trendHtml(trendEntry.data, trendEntry.failed, ctx.trendDays)}</div>` : ''}
      <div class="op-table-wrap"><table class="op-table"><caption>${window.TransitUtils.esc(window.TransitUtils.t('ops.byStationCaption', { order }))}</caption><thead><tr><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('ops.colStation'))}</th><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('ops.colAvgDelay'))}</th><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('ops.colPunctuality'))}</th><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('ops.colMax'))}</th><th scope="col">${window.TransitUtils.esc(window.TransitUtils.t('dades.contrastColVisits'))}</th></tr></thead><tbody>${rows}</tbody></table></div>`;
  }

  Object.assign((window.__ArriboOperators = window.__ArriboOperators || {}), {
    locale,
    escCss,
    applyBarHeights,
    trendHtml,
    card,
    renderTierGroup,
    lineDetailHtml
  });
})();
