import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export function renderSearchResults(results, dropdown, input, combobox = null) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  let itemsToRender = results;
  if (!this.showTrainsInUI) {
    itemsToRender = results.filter(r => !(r.isTrain || r.mode === 'rail'));
  }

  if (itemsToRender.length === 0) {
    const emptyMsg = t('app.searchNoResults');
    dropdown.innerHTML = `<div class="search-results-empty">${this.esc(emptyMsg)}</div>`;
    if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
    else {
      dropdown.classList.add('active');
      TransitUtils?.announceStatus?.(emptyMsg, 'polite');
    }
    return;
  }

  const safeColor = (c) => TransitUtils?.safeCssColor?.(c) || '#009485';
  const lines = itemsToRender.filter(r => r.isLine);
  const stops = itemsToRender.filter(r => !r.isLine);

  const renderLineItem = (r) => {
    const color = safeColor(r.lineColor);
    const ink = TransitUtils?.contrastInk?.(color) || '#ffffff';
    return `
      <div class="search-result-item line-item" data-type="line" data-line-id="${this.esc(r.lineId)}" style="border-left:3px solid ${this.esc(color)};">
        <div class="search-result-left">
          <span class="search-result-badge" style="background:${this.esc(color)};color:${this.esc(ink)};">${this.esc(r.lineCode)}</span>
          <div class="search-result-info">
            <div class="search-result-name">${this.esc(r.lineName)}</div>
            <div class="search-result-zone">${this.esc(r.zone || r.agency || t('app.searchLineFallback'))}</div>
          </div>
        </div>
        <span class="search-result-action">${this.esc(t('app.searchSwitch'))}</span>
      </div>
    `;
  };

  const stopPinSvg = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 22s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12Z"/><circle cx="12" cy="10" r="2.5"/></svg>';

  const renderStopItem = (r) => {
    const color = safeColor(r.lineColor);
    const ink = TransitUtils?.contrastInk?.(color) || '#ffffff';
    const zoneText = String(r.zone || '');
    const lineCode = String(r.lineCode || '').trim();
    const zoneHasCode = lineCode && new RegExp(`(^|[^a-zA-Z0-9])${lineCode.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}([^a-zA-Z0-9]|$)`, 'i').test(zoneText);
    const miniBadge = (lineCode && !zoneHasCode)
      ? `<span class="search-result-mini-badge" style="background:${this.esc(color)};color:${this.esc(ink)};">${this.esc(lineCode)}</span> `
      : '';
    return `
      <div class="search-result-item stop-item" data-type="stop" data-line-id="${this.esc(r.lineId)}" data-stop-id="${this.esc(r.stopId)}" data-name="${this.esc(r.stopName || '')}" data-lat="${this.esc(TransitUtils.formatCoordAttr(r.lat))}" data-lon="${this.esc(TransitUtils.formatCoordAttr(r.lon))}">
        <div class="search-result-left">
          <span class="search-result-stop-icon" aria-hidden="true">${stopPinSvg}</span>
          <div class="search-result-info">
            <div class="search-result-name">${this.esc(r.stopName)}</div>
            <div class="search-result-zone">${miniBadge}${this.esc(zoneText)}${r.code && !r.isTrain ? ` • ${this.esc(t('app.searchCode', { code: r.code }))}` : ''}</div>
          </div>
        </div>
        <span class="search-result-action">${this.esc(t('app.searchView'))}</span>
      </div>
    `;
  };

  const parts = [];
  if (lines.length > 0) {
    parts.push(`<div class="search-results-section" role="presentation">${this.esc(t('app.searchSectionLines'))} (${lines.length})</div>`);
    parts.push(...lines.map(renderLineItem));
  }
  if (stops.length > 0) {
    parts.push(`<div class="search-results-section" role="presentation">${this.esc(t('app.searchSectionStops'))} (${stops.length})</div>`);
    parts.push(...stops.map(renderStopItem));
  }
  dropdown.innerHTML = parts.join('');

  if (combobox) {
    combobox.open({ announce: true });
  } else {
    dropdown.classList.add('active');
    if (!dropdown._hasItemDelegation) {
      dropdown._hasItemDelegation = true;
      dropdown.addEventListener('click', (e) => {
        const item = e.target.closest('.search-result-item');
        if (item) this.selectSearchResultItem(item, input);
      });
    }
  }
}
