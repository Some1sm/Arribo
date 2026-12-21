/**
 * Shared accessible error-state renderer for Arribo! views.
 * Classic-script IIFE exposing window.TransitErrorState.
 */
(function (global) {
  'use strict';

  const VARIANT_CLASSES = { card: 'error-state--card', compact: 'error-state--compact', notice: 'error-state--notice' };
  const HINT_KEYS = { offline: 'error.offlineHint', timeout: 'error.timeoutHint', server: 'error.serverHint' };
  const STATUS_KEYS = { offline: 'error.statusOffline', timeout: 'error.statusTimeout' };

  const esc = (s) => (global.TransitUtils?.escapeHtml
    ? global.TransitUtils.escapeHtml(s)
    : String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c])));

  function classify(err, opts) {
    if (global.TransitRequest?.classifyError) return global.TransitRequest.classifyError(err, opts);
    if (err?.name === 'AbortError') return { kind: 'abort', status: null, retryable: false, isAbort: true };
    const status = Number(err?.status);
    if (Number.isFinite(status) && status >= 400) return { kind: 'server', status, retryable: true, isAbort: false };
    return { kind: err?.name === 'TimeoutError' ? 'timeout' : 'network', status: null, retryable: true, isAbort: false };
  }

  const isAbort = (err) => classify(err).kind === 'abort';

  function describe(err, opts = {}) {
    const info = classify(err, opts);
    const kind = info.kind;
    const tr = (key) => String(global.TransitUtils?.t?.(key) ?? key);
    return {
      kind,
      status: info.status,
      title: opts.title || tr(opts.titleKey || 'error.loadFailed'),
      hint: opts.hint || tr(HINT_KEYS[kind] || 'error.networkHint'),
      statusLabel: tr(STATUS_KEYS[kind] || 'error.statusFailed'),
      retryLabel: opts.retryLabel || tr('error.retry')
    };
  }

  function buildHtml(err, opts = {}) {
    const desc = describe(err, opts);
    const variantKey = VARIANT_CLASSES[opts.variant] ? opts.variant : 'card';
    const liveAttrs = (opts.polite !== undefined ? opts.polite : variantKey === 'notice')
      ? 'role="status" aria-live="polite"'
      : 'role="alert"';
    const retryHtml = opts.showRetry !== false && (typeof opts.onRetry === 'function' || opts.showRetry === true)
      ? `<button type="button" class="btn btn-secondary btn-sm error-state-retry" data-error-retry>${esc(desc.retryLabel)}</button>`
      : '';
    return `<div class="error-state ${VARIANT_CLASSES[variantKey]}" data-error-kind="${esc(desc.kind)}" ${liveAttrs}>`
      + '<div class="error-state-body"><span class="error-state-icon" aria-hidden="true">⚠</span><div class="error-state-copy">'
      + `<div class="error-state-title">${esc(desc.title)}</div><div class="error-state-hint">${esc(desc.hint)}</div>`
      + `</div></div>${retryHtml}</div>`;
  }

  function bindRetry(root, onRetry) {
    const btn = typeof onRetry === 'function' ? root?.querySelector?.('[data-error-retry]') : null;
    btn?.addEventListener?.('click', (e) => {
      e?.preventDefault?.();
      e?.stopPropagation?.();
      onRetry(e);
    });
  }

  function render(container, err, opts = {}) {
    if (!container || isAbort(err)) return false;
    container.innerHTML = buildHtml(err, opts);
    bindRetry(container, opts.onRetry);
    return true;
  }

  function clearNotice(container) {
    container?.querySelector?.('[data-error-notice]')?.remove?.();
  }

  function renderNotice(container, err, opts = {}) {
    if (!container || isAbort(err)) return false;
    const html = buildHtml(err, { ...opts, variant: 'notice', polite: true });
    let slot = container.querySelector?.('[data-error-notice]') || null;
    if (!slot) {
      const doc = container.ownerDocument || global.document;
      if (doc?.createElement) {
        slot = doc.createElement('div');
        slot.className = 'error-state-slot';
        slot.setAttribute?.('data-error-notice', '1');
        if (container.prepend) container.prepend(slot);
        else if (container.insertBefore) container.insertBefore(slot, container.firstChild || null);
        else container.appendChild?.(slot);
      }
    }
    if (slot) {
      slot.innerHTML = html;
      bindRetry(slot, opts.onRetry);
      return true;
    }
    if (container.insertAdjacentHTML) {
      container.insertAdjacentHTML('afterbegin', `<div class="error-state-slot" data-error-notice="1">${html}</div>`);
      bindRetry(container, opts.onRetry);
      return true;
    }
    return false;
  }

  function renderTargetCard(elements, depContainer, depBadge, err, opts = {}) {
    if (isAbort(err)) return false;
    const desc = describe(err, opts);
    const { etaBigEl, etaClockEl, etaPillEl, etaStatusText } = elements || {};
    if (etaBigEl) {
      etaBigEl.classList.add('is-empty-state');
      etaBigEl.textContent = '—';
    }
    if (etaClockEl) etaClockEl.textContent = desc.title;
    if (etaPillEl && etaStatusText) {
      etaPillEl.className = 'eta-status-pill is-error';
      if (etaPillEl.style) {
        etaPillEl.style.background = '';
        etaPillEl.style.color = '';
      }
      etaStatusText.textContent = desc.statusLabel;
    }
    if (depBadge) depBadge.textContent = '—';
    if (depContainer) render(depContainer, err, { ...opts, variant: 'card' });
    return true;
  }

  global.TransitErrorState = {
    classify,
    isAbort,
    describe,
    buildHtml,
    render,
    renderNotice,
    clearNotice,
    renderTargetCard
  };
})(typeof window !== 'undefined' ? window : globalThis);
