import { ArriboI18n } from '../../i18n/i18n.js';

export const linePickerMethods = {
  cancelLinePickerDebounce() {
    if (this.linePickerDebounceTimer) {
      clearTimeout(this.linePickerDebounceTimer);
      this.linePickerDebounceTimer = null;
    }
  },

  openLinePicker() {
    const backdrop = document.getElementById('line-picker-modal-backdrop');
    const input = document.getElementById('line-picker-search-input');
    if (!backdrop) return;
    this.cancelLinePickerDebounce();
    this.linePickerSearch = '';
    if (!this.linePickerExpandedGroups) this.linePickerExpandedGroups = new Set();
    else this.linePickerExpandedGroups.clear();
    if (input) input.value = '';
    const lines = this.pickerLines();
    const ops = this.catalogOperators();
    const groups = this.linesByOperator(lines, ops);
    this.renderLinePickerHeader({ lines, groups });
    this.renderLinePicker({ lines, ops, groups: (this.linePickerFilter || 'all') === 'all' ? groups : null });
    this._openModalBackdrop(backdrop, input, { onClose: () => this.closeLinePicker() });
  },

  renderPickerFilterTabs() {
    const dock = document.getElementById('line-picker-filter-tabs');
    if (!dock) return;
    const lines = this.pickerLines();
    const ops = this.catalogOperators().filter(o => lines.some(l => (l.agencyId || 'mataro') === o.id));
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const items = [{ value: 'all', label: t('picker.allLines') }];
    if (ops.length > 1) ops.forEach(o => items.push({ value: `op:${o.id}`, label: o.name }));
    else lines.forEach(l => items.push({ value: String(l.id), label: l.code || String(l.id) }));
    if (!items.some(i => i.value === (this.linePickerFilter || 'all'))) this.linePickerFilter = 'all';
    const current = this.linePickerFilter || 'all';
    dock.innerHTML = items.map(i => {
      const on = i.value === current;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-city="${this.esc(i.value)}">${this.esc(i.label)}</button>`;
    }).join('');
  },

  renderLinePickerHeader(precomputed = null) {
    const lines = precomputed?.lines || this.pickerLines();
    const groups = precomputed?.groups || this.linesByOperator(lines);
    const ops = groups.map(g => g.op);
    if (ops.length <= 1) return;
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    set('line-picker-badge', t('picker.allNetworks'));
    set('line-picker-title', t('picker.headerTitle'));
    set('line-picker-subtitle', t('picker.headerSubtitle', { n: lines.length, m: ops.length, ops: ops.map(o => o.name).join(', ') }));
    const input = document.getElementById('line-picker-search-input');
    if (input) input.placeholder = t('picker.headerSearch');
  },

  closeLinePicker() {
    this.cancelLinePickerDebounce();
    this._closeModalBackdrop(document.getElementById('line-picker-modal-backdrop'));
  },

  renderLinePicker(precomputed = null) {
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const container = document.getElementById('line-picker-container');
    if (!container) return;

    const { q, matches: matchesQuery } = this._buildLineSearchMatcher(this.linePickerSearch);
    const cityFilter = this.linePickerFilter || 'all';
    const GROUP_PREVIEW = 8;
    const expandedGroups = this.linePickerExpandedGroups || (this.linePickerExpandedGroups = new Set());

    let groups;
    if (precomputed?.groups && !q && cityFilter === 'all') {
      groups = precomputed.groups;
    } else {
      const filterFn = (l) => {
        if (cityFilter.startsWith('op:')) {
          if ((l.agencyId || 'mataro') !== cityFilter.slice(3)) return false;
        } else if (cityFilter !== 'all') {
          const matchId = String(l.id).toLowerCase() === cityFilter.toLowerCase() ||
                          String(l.code).toLowerCase() === `l${cityFilter}`.toLowerCase();
          if (!matchId) return false;
        }
        return matchesQuery(l);
      };

      const sourceLines = precomputed?.lines || this.pickerLines();
      const linesToRender = sourceLines.filter(filterFn);

      if (linesToRender.length === 0) {
        container.innerHTML = `
          <div class="empty-state">
            <div class="empty-state-title">${this.esc(t('picker.noLines'))}</div>
            <div class="empty-state-text">${this.esc(t('picker.noLinesHint'))}</div>
          </div>
        `;
        return;
      }

      groups = this.linesByOperator(linesToRender, precomputed?.ops || null);
    }

    if (groups.length === 0) {
      container.innerHTML = `
        <div class="empty-state">
          <div class="empty-state-title">${this.esc(t('picker.noLines'))}</div>
          <div class="empty-state-text">${this.esc(t('picker.noLinesHint'))}</div>
        </div>
      `;
      return;
    }

    container.innerHTML = groups.map(({ op, lines }) => {
      const groupId = `op:${op.id}`;
      const collapsed = cityFilter === 'all' && q.length < 2 && lines.length > GROUP_PREVIEW && !expandedGroups.has(groupId);
      const shown = collapsed ? lines.slice(0, GROUP_PREVIEW) : lines;
      return `
      <div class="line-category-group">
        <div class="line-category-title">
          <span>${this.esc(op.name)} (${lines.length})</span>
        </div>
        <div class="line-grid">
          ${shown.map(l => {
            const openId = l.lineRef || l.id;
            const isActive = String(openId).toLowerCase() === String(this.activeLineId).toLowerCase();
            return `
              <button type="button" class="line-grid-card ${isActive ? 'active' : ''}" data-line-id="${this.esc(openId)}"${isActive ? ' aria-current="true"' : ''}>
                <span class="line-card-left">
                  <span class="line-card-badge"${this.lineAttr(l)}>${this.esc(l.code)}</span>
                  <span class="line-card-details">
                    <span class="line-card-name">${this.esc(l.code)}: ${this.esc(l.name)}</span>
                    <span class="line-card-sub">
                      <span>${this.esc(l.agency || op.name)}</span>
                      <span>•</span>
                      <span>${this.esc(String(l.mode || '').toLowerCase() === 'rail' ? t('common.train') : (l.directions ? t('common.directions', { n: l.directions.length }) : (l.mode || t('common.inService'))))}</span>
                    </span>
                  </span>
                </span>
                <span class="line-card-arrow" aria-hidden="true">➔</span>
              </button>
            `;
          }).join('')}
        </div>
        ${collapsed ? `<button type="button" class="btn btn-secondary btn-sm btn-expand-picker-group" data-group-id="${this.esc(groupId)}">${this.esc(t('landing.showAllLines', { n: lines.length }))}</button>` : ''}
      </div>
    `;
    }).join('');
  },

  setupLinePicker() {
    const pickerContainer = document.getElementById('line-picker-container');
    pickerContainer?.addEventListener('click', (e) => {
      const expandBtn = e.target.closest('.btn-expand-picker-group');
      if (expandBtn) {
        e.preventDefault();
        const gId = expandBtn.getAttribute('data-group-id');
        if (gId) {
          if (!this.linePickerExpandedGroups) this.linePickerExpandedGroups = new Set();
          this.linePickerExpandedGroups.add(gId);
          this.renderLinePicker();
        }
        return;
      }
      const card = e.target.closest('.line-grid-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        if (lineId) {
          this.closeLinePicker();
          this.switchLine(lineId);
        }
      }
    });

    document.getElementById('open-line-picker-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openLinePicker();
    });

    document.getElementById('line-selector-current-info')?.addEventListener('click', (e) => {
      if (e.target.closest('a')) {
        return;
      }
      e.preventDefault();
      this.openLinePicker();
    });

    document.getElementById('line-picker-close-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.closeLinePicker();
    });

    document.getElementById('line-picker-modal-backdrop')?.addEventListener('click', (e) => {
      if (e.target.id === 'line-picker-modal-backdrop') {
        this.closeLinePicker();
      }
    });

    const input = document.getElementById('line-picker-search-input');
    if (input) {
      input.addEventListener('input', () => {
        this.linePickerSearch = input.value;
        this.cancelLinePickerDebounce();
        if (!input.value.trim()) {
          this.renderLinePicker();
          return;
        }
        this.linePickerDebounceTimer = setTimeout(() => {
          this.linePickerDebounceTimer = null;
          this.renderLinePicker();
        }, 120);
      });
    }

    const filterTabsContainer = document.getElementById('line-picker-filter-tabs');
    if (filterTabsContainer) {
      filterTabsContainer.addEventListener('wheel', (e) => {
        if (e.deltaY !== 0) {
          e.preventDefault();
          filterTabsContainer.scrollLeft += e.deltaY;
        }
      }, { passive: false });
    }

    filterTabsContainer?.addEventListener('click', (e) => {
      const tab = e.target.closest('[data-city]');
      if (!tab) return;
      e.preventDefault();
      this.cancelLinePickerDebounce();
      this.linePickerFilter = tab.getAttribute('data-city') || 'all';
      filterTabsContainer.querySelectorAll('[data-city]').forEach(t => {
        const on = t === tab;
        t.classList.toggle('is-active', on);
        t.setAttribute('aria-pressed', String(on));
      });
      this.renderLinePicker();
    });

    document.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        this.openLinePicker();
      }
    });
  }
};
