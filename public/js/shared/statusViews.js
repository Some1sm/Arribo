/**
 * Shared loading and error status card HTML builders for Arribo!.
 * Attaches helpers to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});

  const t = (key, vars, fallback) => {
    if (global.ArriboI18n && typeof global.ArriboI18n.t === 'function') {
      return global.ArriboI18n.t(key, vars);
    }
    return vars
      ? fallback.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m))
      : fallback;
  };

  function escapeHtml(value) {
    if (typeof shared.esc === 'function') return shared.esc(value);
    if (value === null || value === undefined) return '';
    return String(value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function renderLoadingState(message, opts = {}) {
    const text = message || t('common.loading', null, 'Carregant...');
    const extraClass = opts?.className ? ` ${escapeHtml(opts.className)}` : '';
    return `<div class="status-view status-view-loading${extraClass}" role="status" aria-live="polite"><span class="loading-spinner-inline" aria-hidden="true"></span> <span>${escapeHtml(text)}</span></div>`;
  }

  function buildRetryButton(retryAttrs) {
    if (!retryAttrs) return '';
    const defaultLabel = t('common.retry', null, 'Torna-ho a provar');
    if (typeof retryAttrs === 'string') {
      const trimmed = retryAttrs.trim();
      if (!trimmed) return '';
      const attrPart = /^[A-Za-z_][A-Za-z0-9_:-]*$/.test(trimmed)
        ? `id="${escapeHtml(trimmed)}"`
        : trimmed;
      return `<button type="button" class="btn-primary" ${attrPart}><span>${escapeHtml(defaultLabel)}</span></button>`;
    }
    if (typeof retryAttrs !== 'object') return '';

    const label = retryAttrs.label ?? retryAttrs.text ?? defaultLabel;
    const cls = retryAttrs.className ?? retryAttrs.class ?? 'btn-primary';
    const attrs = [`type="${escapeHtml(retryAttrs.type || 'button')}"`, `class="${escapeHtml(cls)}"`];
    if (retryAttrs.id) attrs.push(`id="${escapeHtml(retryAttrs.id)}"`);
    for (const [k, v] of Object.entries(retryAttrs)) {
      if (v === null || v === undefined || v === false) continue;
      if (k === 'label' || k === 'text' || k === 'className' || k === 'class' || k === 'type' || k === 'id') continue;
      if (!/^[A-Za-z_:][A-Za-z0-9_.:-]*$/.test(k)) continue;
      attrs.push(v === true ? k : `${k}="${escapeHtml(v)}"`);
    }
    return `<button ${attrs.join(' ')}><span>${escapeHtml(label)}</span></button>`;
  }

  function renderErrorState(message, retryAttrs = null) {
    const isObj = message && typeof message === 'object';
    const title = isObj ? (message.title || '') : (message || t('common.error', null, 'No s’han pogut carregar les dades.'));
    const detail = isObj && message.detail ? `<p class="status-view-detail">${escapeHtml(message.detail)}</p>` : '';
    const icon = isObj && message.icon ? `<div class="status-view-icon" aria-hidden="true">${escapeHtml(message.icon)}</div>` : '';
    const retryBtn = buildRetryButton(retryAttrs);
    const titleClass = detail || retryBtn ? 'status-view-title--lg' : 'status-view-title';
    const btnWrap = retryBtn ? `<div class="status-view-actions">${retryBtn}</div>` : '';

    return `<div class="status-view status-view-error" role="alert">${icon}<div class="${titleClass}">${escapeHtml(title)}</div>${detail}${btnWrap}</div>`;
  }

  Object.assign(shared, {
    renderLoadingState,
    renderErrorState
  });
})(typeof window !== 'undefined' ? window : globalThis);
