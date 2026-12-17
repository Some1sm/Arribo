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
    return `<div class="status-view status-view-loading${extraClass}" role="status" aria-live="polite" style="text-align:center; padding:2rem 1.5rem; color:var(--text-muted);"><span class="loading-spinner-inline" aria-hidden="true"></span> <span>${escapeHtml(text)}</span></div>`;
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
    const detail = isObj && message.detail ? `<p style="font-size:0.82rem; margin:0 0 1.25rem 0; line-height:1.45;">${escapeHtml(message.detail)}</p>` : '';
    const icon = isObj && message.icon ? `<div style="font-size:2rem; margin-bottom:0.6rem;" aria-hidden="true">${escapeHtml(message.icon)}</div>` : '';
    const retryBtn = buildRetryButton(retryAttrs);
    const titleStyle = detail || retryBtn
      ? 'font-weight:700; font-size:1.05rem; color:var(--text-primary); margin-bottom:0.4rem;'
      : 'font-weight:600; color:var(--text-primary);';
    const btnWrap = retryBtn ? `<div style="margin-top:0.85rem;">${retryBtn}</div>` : '';

    return `<div class="status-view status-view-error" role="alert" style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:12px; padding:2rem 1.5rem; text-align:center; color:var(--text-muted); max-width:540px; margin:1.5rem auto;">${icon}<div style="${titleStyle}">${escapeHtml(title)}</div>${detail}${btnWrap}</div>`;
  }

  Object.assign(shared, {
    renderLoadingState,
    renderErrorState
  });
})(typeof window !== 'undefined' ? window : globalThis);
