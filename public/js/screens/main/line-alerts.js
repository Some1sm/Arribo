import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';
import { CANONICAL_BUS_ICON_SVG } from './app-store.js';
import { renderRailPanel } from './line-rail-panel.js';

export function platformChip(d) {
  if (!d || !d.platform) return '';
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  let cls = 'dep-platform';
  let label = t('dep.platform', { n: d.platform });
  let title = t('dep.platformTimetable');
  if (d.platformChanged) {
    cls += ' is-changed';
    label = t('dep.platformMoved', { n: d.platform });
    title = t('dep.platformChanged', { from: d.scheduledPlatform });
  } else if (d.platformSource === 'usual') {
    cls += ' is-usual';
    label = t('dep.platformUsual', { n: d.platform });
    title = t('dep.platformUsualHint');
  } else if (d.platformSource === 'live') {
    title = t('dep.platformLive');
  }
  return `<span class="${cls}" title="${this.esc(title)}">${this.esc(label)}</span>`;
}

export function accessibleChip(d) {
  if (!d || d.accessible !== true) return '';
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  return `<span class="dep-accessible" title="${this.esc(t('dep.accessibleTitle'))}" aria-label="${this.esc(t('dep.accessibleTitle'))}">♿ ${this.esc(t('dep.accessible'))}</span>`;
}

export function turnaroundDelayChip(d) {
  const late = Number(d?.turnaroundDelayMins);
  if (!Number.isFinite(late) || late < 2) return '';
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  return `<span class="dep-turnaround-late" title="${this.esc(t('dep.turnaroundLateTitle', { n: late }))}">${this.esc(t('dep.turnaroundLate', { n: late }))}</span>`;
}

export function stopRestrictionChip(s) {
  if (!s || (!s.boardOnly && !s.alightOnly)) return '';
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const key = s.alightOnly ? 'stop.alightOnly' : 'stop.boardOnly';
  const cls = s.alightOnly ? 'is-alight-only' : 'is-board-only';
  return `<span class="stop-restriction-badge ${cls}">${this.esc(t(key))}</span>`;
}

export function esc(value) {
  return TransitUtils.esc(value);
}

export function timeStringToSeconds(value) {
  if (TransitUtils && typeof TransitUtils.timeStringToSeconds === 'function') {
    return TransitUtils.timeStringToSeconds(value);
  }
  if (!value || typeof value !== 'string' || !value.includes(':')) return 0;
  const [h, m] = value.split(':').map(Number);
  return (isNaN(h) || isNaN(m)) ? 0 : (h * 3600 + m * 60);
}

export function formatTimeHHMM(value) {
  if (TransitUtils && typeof TransitUtils.formatTimeHHMM === 'function') {
    return TransitUtils.formatTimeHHMM(value);
  }
  if (!value || typeof value !== 'string') return value || '--:--';
  return value.replace(/^(\d{1,2}:\d{2}):\d{2}$/, '$1');
}

export function safeUrl(value) {
  return TransitUtils.safeUrl(value);
}

export function decodeHtml(str) {
  if (!str) return '';
  const txt = document.createElement('textarea');
  txt.innerHTML = str;
  return txt.value
    .replace(/&nbsp;/gi, ' ')
    .replace(/&middot;/gi, '·')
    .replace(/&#39;/g, "'")
    .replace(/<[^>]*>?/gm, ' ')
    .replace(/\s+/g, ' ')
    .trim();
}

export function renderDisruptionsBanner(lData) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const banner = document.getElementById('route-disruption-banner');
  const titleEl = document.getElementById('disruption-banner-title');
  const descEl = document.getElementById('disruption-banner-desc');
  const chipCount = document.getElementById('incidents-count-text');

  if (TransitUtils?.isRailLineId?.(this.activeLineId)) {
    this.renderRailAlertsBanner(lData, { banner, titleEl, descEl, chipCount, t });
    return;
  }

  const lId = String(lData.lineId || lData.id || this.activeLineId || '');
  const disruptions = (lData.disruptions || []).filter(d =>
    this.isDisruptionActive(d) &&
    d.severity === 'warning' && (
      (Array.isArray(d.linesAffected) && d.linesAffected.includes(lId)) ||
      (!d.linesAffected || d.linesAffected.length === 0)
    )
  );

  if (chipCount) {
    chipCount.textContent = disruptions.length > 0
      ? t(disruptions.length === 1 ? 'banner.noticesOne' : 'banner.noticesMany', { n: disruptions.length })
      : t('banner.notices');
  }

  if (!banner || !titleEl || !descEl) return;

  if (disruptions.length > 0) {
    const wasVisible = banner.style.display === 'flex';
    const d = disruptions[0];
    titleEl.textContent = t('banner.alert', { title: this.decodeHtml(d.title) });
    descEl.textContent = this.decodeHtml(d.description || d.affectedStops || t('banner.defaultDesc'));

    const btn = document.getElementById('btn-view-disruption-details');
    if (btn) {
      btn.textContent = t('banner.details');
      btn.onclick = (e) => {
        e.preventDefault();
        this.openDisruptionsModal();
      };
    }
    banner.style.display = 'flex';
    const announcement = [titleEl.textContent, descEl.textContent].filter(Boolean).join('. ');
    if (!wasVisible || this._lastDisruptionAnnouncement !== announcement) {
      this._lastDisruptionAnnouncement = announcement;
      TransitUtils?.announceStatus?.(announcement, 'assertive');
    }
  } else {
    banner.style.display = 'none';
    this._lastDisruptionAnnouncement = null;
  }
}

export function renderRailAlertsBanner(lData, { banner, titleEl, descEl, chipCount, t }) {
  const alerts = Array.isArray(lData?.railAlerts) ? lData.railAlerts : [];
  if (chipCount) {
    chipCount.textContent = alerts.length > 0
      ? t(alerts.length === 1 ? 'banner.noticesOne' : 'banner.noticesMany', { n: alerts.length })
      : t('banner.notices');
  }
  if (!banner || !titleEl || !descEl) return;
  let drawer = document.getElementById('rail-alerts-drawer');
  if (alerts.length === 0) {
    banner.style.display = 'none';
    banner.classList.remove('is-expanded');
    drawer?.remove();
    this._lastDisruptionAnnouncement = null;
    return;
  }
  const wasVisible = banner.style.display === 'flex';
  const lang = ArriboI18n?.lang || 'ca';
  const firstSentence = (s) => {
    const m = String(s || '').match(/^(.{20,140}?[.!?])(\s|$)/);
    return m ? m[1] : String(s || '').slice(0, 140);
  };
  const titleOf = (a) => a.header || firstSentence(a.description) || t('banner.defaultDesc');
  const langTag = (a) => (a.lang && a.lang !== lang ? ` [${String(a.lang).toUpperCase()}]` : '');
  const stopsOf = (a) => (Array.isArray(a.stops) && a.stops.length ? t('railAlert.stations', { names: a.stops.map(s => s.name).join(', ') }) : '');
  const extraDescOf = (a) => {
    const desc = String(a.description || '').trim();
    const hdr = String(a.header || '').trim();
    if (!desc) return '';
    if (hdr && hdr.toLowerCase().includes(desc.toLowerCase())) return '';
    if (!hdr && titleOf(a).toLowerCase() === desc.toLowerCase()) return '';
    return desc;
  };
  const isSafeHttpUrl = (u) => /^https?:\/\//i.test(String(u || ''));
  const first = alerts[0];
  titleEl.textContent = t('banner.alert', { title: titleOf(first) }) + langTag(first);
  descEl.textContent = [extraDescOf(first), stopsOf(first)].filter(Boolean).join(' · ');

  const contentEl = banner.querySelector('.disruption-banner-content');
  const wasOpen = Boolean(drawer && drawer.classList.contains('is-open'));
  if (!drawer && contentEl) {
    drawer = document.createElement('div');
    drawer.id = 'rail-alerts-drawer';
    drawer.className = 'rail-alerts-drawer';
    drawer.innerHTML = '<div class="rail-alerts-drawer-inner"><ul id="rail-alerts-list" class="rail-alerts-list"></ul></div>';
    contentEl.appendChild(drawer);
  }
  const list = drawer?.querySelector('#rail-alerts-list');
  if (list) {
    list.innerHTML = alerts.map(a => {
      const extra = extraDescOf(a);
      const stops = stopsOf(a);
      return `<li><strong>${this.esc(titleOf(a))}${this.esc(langTag(a))}</strong>${extra ? `<p>${this.esc(extra)}</p>` : ''}${stops ? `<p class="rail-alerts-stops">${this.esc(stops)}</p>` : ''}${isSafeHttpUrl(a.url) ? `<a class="rail-alerts-link" href="${this.esc(a.url)}" target="_blank" rel="noopener noreferrer">${this.esc(t('railAlert.more'))}<span aria-hidden="true">↗</span></a>` : ''}</li>`;
    }).join('');
  }
  if (drawer) {
    drawer.classList.toggle('is-open', wasOpen);
    drawer.setAttribute('aria-hidden', wasOpen ? 'false' : 'true');
  }
  banner.classList.toggle('is-expanded', wasOpen);

  const btn = document.getElementById('btn-view-disruption-details');
  if (btn) {
    btn.hidden = false;
    const btnLabel = alerts.length > 1 ? t('railAlert.showAll', { n: alerts.length }) : t('banner.details');
    btn.innerHTML = `<span>${this.esc(btnLabel)}</span><svg class="disruption-banner-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg>`;
    btn.setAttribute('aria-expanded', wasOpen ? 'true' : 'false');
    btn.setAttribute('aria-controls', 'rail-alerts-drawer');
    btn.onclick = (e) => {
      e.preventDefault();
      const curDrawer = document.getElementById('rail-alerts-drawer');
      if (!curDrawer) return;
      const nextOpen = !curDrawer.classList.contains('is-open');
      curDrawer.classList.toggle('is-open', nextOpen);
      curDrawer.setAttribute('aria-hidden', nextOpen ? 'false' : 'true');
      banner.classList.toggle('is-expanded', nextOpen);
      btn.setAttribute('aria-expanded', nextOpen ? 'true' : 'false');
    };
  }
  banner.style.display = 'flex';
  const announcement = [titleEl.textContent, descEl.textContent].filter(Boolean).join('. ');
  if (!wasVisible || this._lastDisruptionAnnouncement !== announcement) {
    this._lastDisruptionAnnouncement = announcement;
    TransitUtils?.announceStatus?.(announcement, 'assertive');
  }
}

export function renderUpstreamOutageBanner(isOutage) {
  const banner = document.getElementById('upstream-outage-banner');
  if (!banner) return;
  const onRail = TransitUtils?.isRailLineId?.(this.activeLineId);
  const wasVisible = banner.style.display === 'flex';
  const shouldShow = Boolean(isOutage && !onRail);
  banner.style.display = shouldShow ? 'flex' : 'none';
  if (shouldShow && !wasVisible) {
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const title = document.getElementById('upstream-outage-banner-title')?.textContent?.trim() || t('line.outageTitle');
    const desc = document.getElementById('upstream-outage-banner-desc')?.textContent?.trim() || t('line.outageDesc');
    TransitUtils?.announceStatus?.([title, desc].filter(Boolean).join('. '), 'assertive');
  }
}

export async function checkUpstreamStatus() {
  try {
    const res = await fetch('/api/ready').then(r => r.json());
    const isOutage = res.status === 'degraded' && (res.fleet?.anomaly === 'no_vehicles_during_service' || res.upstream?.canaryOk === false);
    this.renderUpstreamOutageBanner(isOutage);
  } catch {
    // Ignore network errors
  }
}

export function isDisruptionActive(d) {
  if (!d) return false;
  if (d.active === false) return false;
  const now = Date.now();
  if (d.expiresAt) {
    const expTime = new Date(d.expiresAt).getTime();
    if (!isNaN(expTime) && expTime < now) return false;
  }

  const text = ((d.title || '') + ' ' + (d.description || '')).toLowerCase();
  if (/fins(?:\s+a)?\s+nou\s+av[ií]s|hasta\s+nuevo\s+aviso/i.test(text)) {
    return true;
  }

  const currentYear = new Date().getFullYear();
  const dates = [];

  const rangeRegex = /(?:del|des de|des del)\s+(\d{1,2})[\/\.-](\d{1,2})(?:[\/\.-](\d{2,4}))?\s+(?:al|fins al|fins el|fins a|fins|a|fins les|hasta el)\s+(\d{1,2})[\/\.-](\d{1,2})(?:[\/\.-](\d{2,4}))?/gi;
  let m;
  while ((m = rangeRegex.exec(text)) !== null) {
    const day = parseInt(m[4], 10);
    const month = parseInt(m[5], 10);
    let year = m[6] ? parseInt(m[6], 10) : currentYear;
    if (year < 100) year += 2000;
    dates.push(new Date(year, month - 1, day, 23, 59, 59));
  }

  const standaloneRegex = /\b(\d{1,2})[\/\.-](\d{1,2})[\/\.-](\d{4})\b/g;
  while ((m = standaloneRegex.exec(text)) !== null) {
    const day = parseInt(m[1], 10);
    const month = parseInt(m[2], 10);
    const year = parseInt(m[3], 10);
    dates.push(new Date(year, month - 1, day, 23, 59, 59));
  }

  const timeRegex = /(?:a|fins a|fins les|fins a les)\s+(\d{1,2})[.:](\d{2})\s*(?:h|hores)?/gi;
  let lastTime = null;
  while ((m = timeRegex.exec(text)) !== null) {
    lastTime = m;
  }

  if (dates.length > 0) {
    dates.sort((a, b) => b.getTime() - a.getTime());
    const expiry = dates[0];
    if (lastTime) {
      const h = parseInt(lastTime[1], 10);
      const min = parseInt(lastTime[2], 10);
      if (h >= 0 && h <= 23 && min >= 0 && min <= 59) {
        expiry.setHours(h, min, 0, 0);
      }
    }
    if (expiry.getTime() < now) {
      return false;
    }
  }

  return true;
}

export function _openModalBackdrop(backdrop, focusEl, opts = {}) {
  if (!backdrop) return;
  const mgr = TransitUtils?.ModalFocusManager;
  if (mgr) {
    mgr.open(backdrop, {
      initialFocus: focusEl || undefined,
      onClose: opts.onClose || (() => this._closeModalBackdrop(backdrop)),
      fallbackFocus: opts.fallbackFocus,
      trigger: opts.trigger
    });
    return;
  }
  backdrop.classList.add('active');
  const target = focusEl || backdrop.querySelector('.modal-close-btn, [tabindex], button, input, a');
  if (target && typeof target.focus === 'function') {
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(() => target.focus());
    } else {
      target.focus();
    }
  }
}

export function _closeModalBackdrop(backdrop, opts = {}) {
  if (!backdrop) return;
  const mgr = TransitUtils?.ModalFocusManager;
  if (mgr) {
    mgr.close(backdrop, opts);
    return;
  }
  backdrop.classList.remove('active');
}

export async function openDisruptionsModal(filterQuery = '') {
  const backdrop = document.getElementById('disruptions-modal-backdrop');
  const container = document.getElementById('disruptions-list-container');
  const searchInput = document.getElementById('disruptions-search-input');
  if (!backdrop || !container) return;

  this._openModalBackdrop(backdrop, searchInput);
  if (searchInput && filterQuery) {
    searchInput.value = filterQuery;
  }

  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const reqId = (this._disruptionsReq = (this._disruptionsReq || 0) + 1);
  this._disruptionsAbort?.abort();
  this._disruptionsAbort = new AbortController();
  try {
    container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsLoading'))}</div>`;
    const res = await fetch('/api/disruptions', { signal: this._disruptionsAbort.signal }).then(r => r.json());
    if (reqId !== this._disruptionsReq) return;
    const mataroDisruptions = (res.disruptions || []).filter(d => this.isDisruptionActive(d));
    const railAlerts = (this.activeLineId && Array.isArray(this.activeLineData?.railAlerts))
      ? this.activeLineData.railAlerts.map(a => ({
          title: a.header || a.title || '',
          description: a.description || '',
          affectedLines: Array.isArray(a.lines) && a.lines.length ? a.lines.join(', ') : (this.activeLineData?.code || ''),
          affectedCities: this.activeLineData?.agency || '',
          url: a.url || '',
          active: true
        }))
      : [];
    const seenKeys = new Set(railAlerts.map(a => `${a.title}|${a.description}`));
    const merged = [...railAlerts];
    for (const d of mataroDisruptions) {
      const k = `${d.title || ''}|${d.description || ''}`;
      if (seenKeys.has(k)) continue;
      seenKeys.add(k);
      merged.push(d);
    }
    const disruptions = merged;
    this._lastDisruptions = disruptions;

    this.renderDisruptionsList(disruptions, searchInput ? searchInput.value : '');

    if (searchInput) {
      searchInput.oninput = (e) => {
        this.renderDisruptionsList(disruptions, e.target.value);
      };
    }
  } catch (err) {
    if (err?.name === 'AbortError' || reqId !== this._disruptionsReq) return;
    container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsError', { err: err.message }))}</div>`;
  }
}

export function renderDisruptionsList(disruptions, query = '') {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  const container = document.getElementById('disruptions-list-container');
  if (!container) return;

  const q = (query || '').toLowerCase().trim();
  const filtered = disruptions.filter(d => {
    if (!this.isDisruptionActive(d)) return false;
    if (!q) return true;
    return (d.title || '').toLowerCase().includes(q) ||
           (d.affectedLines || '').toLowerCase().includes(q) ||
           (d.affectedCities || '').toLowerCase().includes(q) ||
           (d.description || '').toLowerCase().includes(q);
  });

  if (filtered.length === 0) {
    container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsEmpty'))}</div>`;
    return;
  }

  container.innerHTML = filtered.map(d => `
    <div class="disruption-item-card">
      <div class="disruption-header-row">
        <span class="disruption-title">⚠️ ${this.esc(this.decodeHtml(d.title))}</span>
        ${d.affectedCities ? `<span class="disruption-tag">📍 ${this.esc(this.decodeHtml(d.affectedCities.trim()))}</span>` : ''}
      </div>
      ${d.affectedLines ? `<div class="disruption-lines-badge">${CANONICAL_BUS_ICON_SVG} ${this.esc(this.decodeHtml(d.affectedLines))}</div>` : ''}
      ${d.affectedStops ? `<div style="font-size:0.75rem; color:var(--text-muted); margin-bottom:0.4rem;">🚏 ${this.esc(this.decodeHtml(d.affectedStops))}</div>` : ''}
      <div class="disruption-body-text">${this.esc(this.decodeHtml(d.description))}</div>
    </div>
  `).join('');
}

export function openJournalismModal(hours = 24, initialFilter = null, agencyId = null) {
  const params = new URLSearchParams();
  if (hours && Number(hours) !== 24) params.set('h', String(hours));
  if (agencyId && agencyId !== 'mataro') {
    params.set('xarxa', String(agencyId));
  }
  if (initialFilter) params.set('q', String(initialFilter));
  const qs = params.toString() ? '?' + params.toString() : '';
  window.location.href = `/dades${qs}`;
}

export const lineAlertsMethods = {
  platformChip,
  accessibleChip,
  turnaroundDelayChip,
  stopRestrictionChip,
  esc,
  timeStringToSeconds,
  formatTimeHHMM,
  safeUrl,
  decodeHtml,
  renderDisruptionsBanner,
  renderRailAlertsBanner,
  renderUpstreamOutageBanner,
  renderRailPanel,
  checkUpstreamStatus,
  isDisruptionActive,
  _openModalBackdrop,
  _closeModalBackdrop,
  openDisruptionsModal,
  renderDisruptionsList,
  openJournalismModal
};
