/**
 * Shared error recovery UI component and last-error tracker for Arribo!.
 * Renders consistent recoverable error cards, banners, and inline states with
 * one-tap Retry, optional contextual Report-a-problem triggers, and aria-live
 * status announcements. Attaches helpers to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});
  let lastErrorState = { code: 'none', screen: '', updatedAt: 0 };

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

  function setLastError(code, context = null) {
    const cleanCode = String(code || '').trim().slice(0, 80) || 'unknown_error';
    const cleanScreen = context && typeof context.screen === 'string'
      ? context.screen.trim().slice(0, 40)
      : '';
    lastErrorState = {
      code: cleanCode,
      screen: cleanScreen,
      updatedAt: Date.now()
    };
    return lastErrorState;
  }

  function getLastError() {
    return { ...lastErrorState };
  }

  function clearLastError() {
    lastErrorState = { code: 'none', screen: '', updatedAt: 0 };
  }

  function buildErrorStateHtml(opts = {}) {
    const variantClassMap = {
      banner: 'arribo-error-state--banner',
      inline: 'arribo-error-state--inline',
      card: 'arribo-error-state--card'
    };
    const variant = opts.variant === 'banner'
      ? 'banner'
      : opts.variant === 'inline'
        ? 'inline'
        : 'card';
    const variantClass = variantClassMap[variant];
    const title = opts.title ? String(opts.title) : '';
    const message = String(opts.message || t('error.genericMessage', null, "No s'han pogut carregar les dades."));
    const hint = opts.hint ? String(opts.hint) : '';
    const retryLabel = String(opts.retryLabel || t('error.retry', null, 'Reintentar'));
    const reportLabel = String(opts.reportLabel || t('report.openAction', null, 'Reportar un problema'));
    const dismissLabel = String(opts.dismissLabel || t('error.dismiss', null, 'Tancar'));
    const showRetry = opts.showRetry !== false && (typeof opts.onRetry === 'function' || opts.retryAttr);
    const showReport = opts.showReport !== false;
    const showDismiss = Boolean(opts.dismissible && variant === 'banner');
    const errorCode = opts.errorCode ? String(opts.errorCode) : '';
    const extraClass = opts.className ? ` ${esc(opts.className)}` : '';
    const roleAttr = variant === 'banner' ? ' role="alert"' : ' role="status"';
    const liveAttr = opts.priority === 'assertive' ? ' aria-live="assertive"' : ' aria-live="polite"';

    const extraActions = Array.isArray(opts.actions) ? opts.actions : [];
    const extraActionsHtml = extraActions.map((act, idx) => {
      const cls = act.className ? `arribo-error-action-btn ${esc(act.className)}` : 'arribo-error-action-btn';
      const dataAttr = act.dataAttr ? ` ${act.dataAttr}` : ` data-error-action="${idx}"`;
      return `<button type="button" class="${cls}"${dataAttr}>${esc(act.label || '')}</button>`;
    }).join('');

    const retryHtml = showRetry
      ? `<button type="button" class="arribo-error-retry-btn" data-error-retry="1">${esc(retryLabel)}</button>`
      : '';
    const reportHtml = showReport
      ? `<button type="button" class="arribo-error-report-btn" data-open-report-drawer="1"${errorCode ? ` data-report-error-code="${esc(errorCode)}"` : ''}>${esc(reportLabel)}</button>`
      : '';
    const dismissHtml = showDismiss
      ? `<button type="button" class="arribo-error-dismiss-btn" data-error-dismiss="1" aria-label="${esc(dismissLabel)}" title="${esc(dismissLabel)}">&times;</button>`
      : '';

    const actionsHtml = (retryHtml || extraActionsHtml || reportHtml)
      ? `<div class="arribo-error-actions">${retryHtml}${extraActionsHtml}${reportHtml}</div>`
      : '';

    return `
      <div class="arribo-error-state ${variantClass}${extraClass}"${roleAttr}${liveAttr}${errorCode ? ` data-error-code="${esc(errorCode)}"` : ''}>
        <div class="arribo-error-body">
          <div class="arribo-error-copy">
            ${title ? `<strong class="arribo-error-title">${esc(title)}</strong>` : ''}
            <p class="arribo-error-message">${esc(message)}</p>
            ${hint ? `<p class="arribo-error-hint">${esc(hint)}</p>` : ''}
          </div>
          ${dismissHtml}
        </div>
        ${actionsHtml}
      </div>
    `;
  }

  function resolveEl(target) {
    if (!target) return null;
    if (typeof target === 'object') return target;
    if (typeof target === 'string') {
      const doc = global.document;
      if (!doc) return null;
      return doc.getElementById?.(target.replace(/^#/, '')) || doc.querySelector?.(target) || null;
    }
    return null;
  }

  function bindErrorInteractions(rootEl, opts = {}) {
    if (!rootEl || typeof rootEl.querySelector !== 'function') return;
    const retryBtn = rootEl.querySelector('[data-error-retry]');
    if (retryBtn && typeof opts.onRetry === 'function') {
      retryBtn.addEventListener('click', (e) => {
        e?.preventDefault?.();
        opts.onRetry();
      });
    }
    const reportBtn = rootEl.querySelector('[data-open-report-drawer]');
    if (reportBtn && opts.context && typeof shared.openReportDrawer === 'function') {
      reportBtn.addEventListener('click', (e) => {
        e?.preventDefault?.();
        e?.stopPropagation?.();
        shared.openReportDrawer({
          ...(opts.context || {}),
          errorCode: opts.errorCode || opts.context.errorCode || getLastError().code
        }, reportBtn);
      });
    }
    const dismissBtn = rootEl.querySelector('[data-error-dismiss]');
    if (dismissBtn) {
      dismissBtn.addEventListener('click', (e) => {
        e?.preventDefault?.();
        if (typeof opts.onDismiss === 'function') {
          opts.onDismiss();
        } else {
          rootEl.innerHTML = '';
          rootEl.hidden = true;
        }
      });
    }
    if (Array.isArray(opts.actions)) {
      opts.actions.forEach((act, idx) => {
        if (typeof act?.onClick !== 'function') return;
        const btn = rootEl.querySelector(`[data-error-action="${idx}"]`);
        if (btn) {
          btn.addEventListener('click', (e) => {
            e?.preventDefault?.();
            act.onClick(e);
          });
        }
      });
    }
  }

  function renderErrorState(target, opts = {}) {
    const el = resolveEl(target);
    const errorCode = opts.errorCode || 'fetch_error';
    setLastError(errorCode, opts.context || null);
    const html = buildErrorStateHtml({ ...opts, errorCode });
    if (el) {
      el.hidden = false;
      el.innerHTML = html;
      bindErrorInteractions(el, { ...opts, errorCode });
    }
    if (opts.announce !== false) {
      const spoken = [opts.title, opts.message, opts.hint].filter(Boolean).join('. ');
      const priority = opts.priority === 'assertive' ? 'assertive' : 'polite';
      const announceFn = global.TransitUtils?.announceStatus || shared.announceStatus;
      announceFn?.(spoken, priority);
    }
    return html;
  }

  function showErrorBanner(targetOrId, opts = {}) {
    let el = resolveEl(targetOrId);
    const doc = global.document;
    if (!el && typeof targetOrId === 'string' && doc && doc.createElement) {
      const main = doc.querySelector?.('main') || doc.body;
      if (main) {
        el = doc.createElement('div');
        el.id = targetOrId.replace(/^#/, '');
        el.className = 'arribo-error-banner-host';
        if (typeof main.prepend === 'function') main.prepend(el);
        else if (typeof main.appendChild === 'function') main.appendChild(el);
      }
    }
    if (!el) return null;
    el.hidden = false;
    renderErrorState(el, {
      ...opts,
      variant: 'banner',
      dismissible: opts.dismissible !== false,
      priority: opts.priority || 'assertive',
      onDismiss: () => {
        clearErrorBanner(el);
        if (typeof opts.onDismiss === 'function') opts.onDismiss();
      }
    });
    return el;
  }

  function clearErrorBanner(targetOrId) {
    const el = resolveEl(targetOrId);
    if (!el) return;
    el.innerHTML = '';
    el.hidden = true;
  }

  Object.assign(shared, {
    setLastError,
    getLastError,
    clearLastError,
    buildErrorStateHtml,
    renderErrorState,
    showErrorBanner,
    clearErrorBanner
  });
})(typeof window !== 'undefined' ? window : globalThis);
