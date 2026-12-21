/**
 * Contextual, privacy-safe Report-a-problem drawer for Arribo!.
 * Collects only public transit identifiers and client state (never raw GPS
 * coordinates, IP addresses, or personal data), supports one-tap clipboard copy
 * via shared/clipboard.js and prefilled mailto:suport@arribo.cat handoff, and
 * uses ModalFocusManager for WCAG 2.2 focus trapping and Escape dismissal.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});
  const SUPPORT_EMAIL = 'suport@arribo.cat';
  const DRAWER_ID = 'arribo-report-drawer-backdrop';
  const RAW_COORDS_RE = /-?\d{1,2}\.\d{3,}\s*,\s*-?\d{1,3}\.\d{3,}/g;

  let currentContext = null;
  let selectedCategory = 'timetable';
  let drawerBound = false;

  function t(key, vars, fallback) {
    if (typeof shared.t === 'function') return shared.t(key, vars, fallback);
    return fallback !== undefined ? fallback : key;
  }

  function esc(str) {
    if (typeof shared.esc === 'function') return shared.esc(str);
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function sanitizeLabel(val) {
    const str = String(val ?? '').trim();
    if (!str) return '';
    const cleaned = str.replace(RAW_COORDS_RE, '').replace(/\s+/g, ' ').trim();
    return cleaned.slice(0, 120);
  }

  function detectActiveScreen(overrides = {}) {
    if (overrides.screen) return String(overrides.screen).trim();
    const doc = global.document;
    const path = String(global.location?.pathname || '').toLowerCase();
    if (path.includes('plan') || path.includes('com-anar-hi') || path.includes('itinerari') || path.includes('rutes')) {
      return 'planner';
    }
    if (path.includes('dades') || path.includes('observatori') || path.includes('analytics')) {
      return 'observatori';
    }
    if (path.includes('fonts') || path.includes('sources') || path.includes('fuentes')) {
      return 'sources';
    }
    if (path.includes('sobre') || path.includes('about') || path.includes('contact')) {
      return 'about';
    }
    const stopModal = doc?.getElementById?.('stop-modal-backdrop');
    if (stopModal && stopModal.classList?.contains?.('active')) return 'stop';
    if (global.transitApp?.activeLineId) return 'line';
    return 'landing';
  }

  function collectReportDiagnostics(overrides = {}) {
    const doc = global.document;
    const app = global.transitApp || null;
    const planApp = global.planApp || null;
    const screen = detectActiveScreen(overrides);

    const lineId = sanitizeLabel(overrides.lineId ?? app?.activeLineId ?? '');
    const lineCode = sanitizeLabel(
      overrides.lineCode
      ?? app?.activeLineData?.code
      ?? (lineId ? app?.availableLines?.find?.((l) => String(l.id) === String(lineId))?.code : '')
      ?? ''
    );

    const activeStopModal = doc?.getElementById?.('stop-modal-backdrop')?.classList?.contains?.('active');
    const stopId = sanitizeLabel(
      overrides.stopId
      ?? (activeStopModal ? (app?._activeInspectStopId || null) : null)
      ?? app?.currentTargetStop?.id
      ?? app?.currentTargetStop?.code
      ?? ''
    );
    const stopName = sanitizeLabel(
      overrides.stopName
      ?? (activeStopModal ? (doc?.getElementById?.('modal-stop-title')?.textContent || null) : null)
      ?? app?.currentTargetStop?.name
      ?? ''
    );

    const originInput = doc?.getElementById?.('page-planner-origin');
    const destInput = doc?.getElementById?.('page-planner-dest');
    const originLabel = sanitizeLabel(
      overrides.originLabel
      ?? originInput?.value
      ?? planApp?.lastOriginStop?.name
      ?? ''
    );
    const destinationLabel = sanitizeLabel(
      overrides.destinationLabel
      ?? destInput?.value
      ?? planApp?.lastDestStop?.name
      ?? ''
    );

    const language = sanitizeLabel(
      overrides.language
      || global.ArriboI18n?.lang
      || doc?.documentElement?.lang
      || 'ca'
    ) || 'ca';

    const offline = typeof global.ArriboConnectivity?.isOffline === 'function'
      ? global.ArriboConnectivity.isOffline()
      : (global.navigator?.onLine === false);
    const connectivity = overrides.connectivity || (offline ? 'offline' : 'online');

    const lastErr = typeof shared.getLastError === 'function' ? shared.getLastError() : null;
    const errorCode = sanitizeLabel(overrides.errorCode || lastErr?.code || 'none') || 'none';

    return {
      screen,
      lineId: lineId || '—',
      lineCode: lineCode || '—',
      stopId: stopId || '—',
      stopName: stopName || '—',
      originLabel: originLabel || '—',
      destinationLabel: destinationLabel || '—',
      language,
      connectivity,
      errorCode
    };
  }

  function categoryLabel(catKey) {
    const map = {
      timetable: t('report.catTimetable', null, 'Horari incorrecte'),
      vehicle: t('report.catMissingVehicle', null, 'Vehicle absent / GPS'),
      stop: t('report.catStopInfo', null, 'Parada o mapa'),
      app: t('report.catAppError', null, 'Error de càrrega')
    };
    return map[catKey] || map.timetable;
  }

  function formatReportDiagnostics(diag, opts = {}) {
    const d = diag || collectReportDiagnostics();
    const lines = [
      `${t('report.fieldScreen', null, 'Pantalla')}: ${d.screen}`,
      `${t('report.fieldLine', null, 'Línia')}: ${d.lineCode !== '—' ? `${d.lineCode} (${d.lineId})` : d.lineId}`,
      `${t('report.fieldStop', null, 'Parada')}: ${d.stopName !== '—' ? `${d.stopName} (${d.stopId})` : d.stopId}`,
      `${t('report.fieldOrigin', null, 'Origen')}: ${d.originLabel}`,
      `${t('report.fieldDestination', null, 'Destinació')}: ${d.destinationLabel}`,
      `${t('report.fieldLanguage', null, 'Idioma')}: ${d.language}`,
      `${t('report.fieldConnectivity', null, 'Connexió')}: ${d.connectivity === 'offline' ? t('report.connOffline', null, 'Sense connexió') : t('report.connOnline', null, 'En línia')}`,
      `${t('report.fieldErrorCode', null, "Codi d'error")}: ${d.errorCode}`
    ];
    if (opts.category) {
      lines.unshift(`${t('report.fieldCategory', null, 'Tipus')}: ${categoryLabel(opts.category)}`);
    }
    const note = sanitizeLabel(opts.note || '');
    if (note) {
      lines.push('', `${t('report.noteLabel', null, 'Detall opcional')}:`, note);
    }
    return lines.join('\n');
  }

  function buildMailtoHref(diag, opts = {}) {
    const cat = categoryLabel(opts.category || selectedCategory);
    const subjectParts = [t('report.emailSubjectPrefix', null, 'Incidència Arribo!'), cat];
    if (diag.lineCode && diag.lineCode !== '—') subjectParts.push(diag.lineCode);
    const subject = subjectParts.join(' · ');
    const body = `${t('report.emailBodyIntro', null, 'Descriu breument el problema que has trobat:')}\n\n---\n${formatReportDiagnostics(diag, opts)}`;
    return `mailto:${SUPPORT_EMAIL}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(body)}`;
  }

  function ensureDrawerElement() {
    const doc = global.document;
    if (!doc || !doc.body || typeof doc.createElement !== 'function') return null;
    let backdrop = doc.getElementById(DRAWER_ID);
    if (backdrop) return backdrop;

    backdrop = doc.createElement('div');
    backdrop.id = DRAWER_ID;
    backdrop.className = 'modal-backdrop report-drawer-backdrop';
    backdrop.setAttribute('role', 'dialog');
    backdrop.setAttribute('aria-modal', 'true');
    backdrop.setAttribute('aria-labelledby', 'arribo-report-drawer-title');
    backdrop.hidden = true;
    backdrop.innerHTML = `
      <div class="modal-card report-drawer">
        <div class="report-drawer-header">
          <div>
            <h2 class="report-drawer-title" id="arribo-report-drawer-title"></h2>
            <p class="report-drawer-subtitle" id="arribo-report-drawer-subtitle"></p>
          </div>
          <button type="button" class="modal-close-btn report-drawer-close" id="arribo-report-close-btn">&times;</button>
        </div>
        <div class="report-drawer-body">
          <div class="report-drawer-cats" id="arribo-report-cats" role="group"></div>
          <div class="report-drawer-field">
            <label for="arribo-report-note" class="report-drawer-label" id="arribo-report-note-label"></label>
            <textarea id="arribo-report-note" class="report-drawer-textarea" rows="2"></textarea>
          </div>
          <div class="report-drawer-diag-box">
            <div class="report-drawer-diag-head" id="arribo-report-diag-heading"></div>
            <dl class="report-drawer-diag-list" id="arribo-report-diag-list"></dl>
          </div>
          <p class="report-drawer-privacy" id="arribo-report-privacy"></p>
        </div>
        <div class="report-drawer-actions">
          <button type="button" class="btn btn-secondary report-drawer-copy-btn" id="arribo-report-copy-btn"></button>
          <a class="btn btn-primary report-drawer-mailto-btn" id="arribo-report-mailto-btn" href="mailto:${SUPPORT_EMAIL}"></a>
        </div>
      </div>
    `;
    doc.body.appendChild(backdrop);

    backdrop.addEventListener('click', (e) => {
      if (e.target === backdrop) closeReportDrawer();
    });
    backdrop.querySelector('#arribo-report-close-btn')?.addEventListener('click', () => closeReportDrawer());
    backdrop.querySelector('#arribo-report-cats')?.addEventListener('click', (e) => {
      const btn = e.target?.closest?.('[data-report-cat]');
      if (!btn) return;
      selectedCategory = btn.getAttribute('data-report-cat') || 'timetable';
      renderDrawerContent();
    });
    backdrop.querySelector('#arribo-report-note')?.addEventListener('input', () => syncActionLinks());
    backdrop.querySelector('#arribo-report-copy-btn')?.addEventListener('click', (e) => {
      const btn = e.currentTarget;
      const diag = collectReportDiagnostics(currentContext || {});
      const note = doc.getElementById('arribo-report-note')?.value || '';
      const text = formatReportDiagnostics(diag, { category: selectedCategory, note });
      const copyFn = global.TransitUtils?.copyTextWithFeedback || shared.copyTextWithFeedback;
      copyFn?.(text, btn, {
        feedbackText: t('report.copied', null, 'Diagnòstic copiat!'),
        announce: true
      });
    });

    return backdrop;
  }

  function syncActionLinks() {
    const doc = global.document;
    if (!doc) return;
    const mailBtn = doc.getElementById('arribo-report-mailto-btn');
    if (!mailBtn) return;
    const diag = collectReportDiagnostics(currentContext || {});
    const note = doc.getElementById('arribo-report-note')?.value || '';
    mailBtn.setAttribute('href', buildMailtoHref(diag, { category: selectedCategory, note }));
  }

  function renderDrawerContent() {
    const doc = global.document;
    const backdrop = doc?.getElementById?.(DRAWER_ID);
    if (!backdrop) return;
    const diag = collectReportDiagnostics(currentContext || {});

    const setText = (id, text) => {
      const el = doc.getElementById(id);
      if (el) el.textContent = text;
    };
    setText('arribo-report-drawer-title', t('report.title', null, 'Reportar un problema'));
    setText('arribo-report-drawer-subtitle', t('report.subtitle', null, 'Inclou automàticament el context del trajecte sense dades personals.'));
    setText('arribo-report-note-label', t('report.noteLabel', null, 'Detall opcional'));
    setText('arribo-report-diag-heading', t('report.diagHeading', null, 'Diagnòstic adjunt (només lectura)'));
    setText('arribo-report-privacy', t('report.privacyNote', null, "Privacitat: mai s'inclouen coordenades GPS, adreça IP ni dades personals."));
    setText('arribo-report-copy-btn', t('report.copyDiagnostics', null, 'Copiar diagnòstic'));
    setText('arribo-report-mailto-btn', t('report.sendEmail', null, 'Enviar per correu'));

    const closeBtn = doc.getElementById('arribo-report-close-btn');
    if (closeBtn) closeBtn.setAttribute('aria-label', t('error.dismiss', null, 'Tancar'));

    const noteEl = doc.getElementById('arribo-report-note');
    if (noteEl) noteEl.setAttribute('placeholder', t('report.notePlaceholder', null, 'Ex: El bus de les 08:15 no ha passat...'));

    const catsEl = doc.getElementById('arribo-report-cats');
    if (catsEl) {
      catsEl.setAttribute('aria-label', t('report.fieldCategory', null, 'Tipus'));
      const cats = ['timetable', 'vehicle', 'stop', 'app'];
      catsEl.innerHTML = cats.map((cat) => {
        const active = cat === selectedCategory;
        return `<button type="button" class="report-drawer-cat-btn${active ? ' active' : ''}" data-report-cat="${cat}" aria-pressed="${active ? 'true' : 'false'}">${esc(categoryLabel(cat))}</button>`;
      }).join('');
    }

    const listEl = doc.getElementById('arribo-report-diag-list');
    if (listEl) {
      const rows = [
        [t('report.fieldScreen', null, 'Pantalla'), diag.screen],
        [t('report.fieldLine', null, 'Línia'), diag.lineCode !== '—' ? `${diag.lineCode} (${diag.lineId})` : diag.lineId],
        [t('report.fieldStop', null, 'Parada'), diag.stopName !== '—' ? `${diag.stopName} (${diag.stopId})` : diag.stopId],
        [t('report.fieldOrigin', null, 'Origen'), diag.originLabel],
        [t('report.fieldDestination', null, 'Destinació'), diag.destinationLabel],
        [t('report.fieldLanguage', null, 'Idioma'), diag.language],
        [t('report.fieldConnectivity', null, 'Connexió'), diag.connectivity === 'offline' ? t('report.connOffline', null, 'Sense connexió') : t('report.connOnline', null, 'En línia')],
        [t('report.fieldErrorCode', null, "Codi d'error"), diag.errorCode]
      ];
      listEl.innerHTML = rows.map(([k, v]) => `
        <div class="report-drawer-diag-row">
          <dt>${esc(k)}</dt>
          <dd>${esc(v)}</dd>
        </div>
      `).join('');
    }

    syncActionLinks();
  }

  function openReportDrawer(overrides = {}, opener = null) {
    const backdrop = ensureDrawerElement();
    if (!backdrop) return null;
    currentContext = overrides && typeof overrides === 'object' ? { ...overrides } : {};
    if (currentContext.errorCode && currentContext.errorCode !== 'none') {
      selectedCategory = 'app';
    }
    renderDrawerContent();
    backdrop.hidden = false;
    backdrop.classList.add('active');
    const firstFocus = global.document?.getElementById?.('arribo-report-close-btn') || backdrop;
    shared.ModalFocusManager?.open?.(backdrop, firstFocus, {
      opener: opener || null,
      onClose: () => closeReportDrawer()
    });
    return collectReportDiagnostics(currentContext);
  }

  function closeReportDrawer() {
    const backdrop = global.document?.getElementById?.(DRAWER_ID);
    if (!backdrop) return;
    backdrop.classList.remove('active');
    backdrop.hidden = true;
    shared.ModalFocusManager?.close?.(backdrop);
  }

  function initReportDrawer() {
    if (drawerBound) return;
    const doc = global.document;
    if (!doc) return;
    drawerBound = true;
    const clickTarget = typeof global.addEventListener === 'function' ? global : doc;
    clickTarget.addEventListener?.('click', (e) => {
      const trigger = e.target?.closest?.('[data-open-report-drawer]');
      if (!trigger) return;
      e.preventDefault();
      const overrides = {};
      const screen = trigger.getAttribute('data-report-screen');
      const errorCode = trigger.getAttribute('data-report-error-code');
      const lineId = trigger.getAttribute('data-report-line-id');
      const stopId = trigger.getAttribute('data-report-stop-id');
      if (screen) overrides.screen = screen;
      if (errorCode) overrides.errorCode = errorCode;
      if (lineId) overrides.lineId = lineId;
      if (stopId) overrides.stopId = stopId;
      openReportDrawer(overrides, trigger);
    });
    doc.addEventListener?.('arribo:lang', () => {
      const backdrop = doc.getElementById?.(DRAWER_ID);
      if (backdrop && backdrop.classList?.contains?.('active')) {
        renderDrawerContent();
      }
    });
  }

  if (global.document) {
    if (global.document.readyState === 'loading') {
      global.document.addEventListener('DOMContentLoaded', initReportDrawer, { once: true });
    } else {
      initReportDrawer();
    }
  }

  Object.assign(shared, {
    collectReportDiagnostics,
    formatReportDiagnostics,
    openReportDrawer,
    closeReportDrawer,
    initReportDrawer
  });
})(typeof window !== 'undefined' ? window : globalThis);
