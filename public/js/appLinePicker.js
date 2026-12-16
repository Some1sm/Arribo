// Arribo! — Line explorer / picker modal (lazy-loaded)
(function () {
  'use strict';
  if (typeof TransitApp === 'undefined') return;

  Object.assign(TransitApp.prototype, {
  _linePickerModuleLoaded: true,

  renderPickerFilterTabs() {
    const dock = document.getElementById('line-picker-filter-tabs');
    if (!dock) return;
    const lines = this.pickerLines();
    const ops = this.catalogOperators().filter(o => lines.some(l => (l.agencyId || 'mataro') === o.id));
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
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


  openLinePicker() {
    const backdrop = document.getElementById('line-picker-modal-backdrop');
    const input = document.getElementById('line-picker-search-input');
    if (!backdrop) return;
    this.linePickerSearch = '';
    if (input) input.value = '';
    this.renderPickerFilterTabs();
    this.renderLinePickerHeader();
    this.renderLinePicker();
    this._openModalBackdrop(backdrop, input, { onClose: () => this.closeLinePicker() });
  },

  /**
   * The picker's heading from the lines it lists. With Mataró's lines only,
   * the Mataró wording stays as it was; once other operators' lines are
   * listed it names them and counts every line, rather than claiming "the
   * 8 lines of Mataró".
   */
  renderLinePickerHeader() {
    const lines = this.pickerLines();
    const ops = this.linesByOperator(lines).map(g => g.op);
    if (ops.length <= 1) return;
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    set('line-picker-badge', t('picker.allNetworks'));
    set('line-picker-title', t('picker.headerTitle'));
    set('line-picker-subtitle', t('picker.headerSubtitle', { n: lines.length, m: ops.length, ops: ops.map(o => o.name).join(', ') }));
    const input = document.getElementById('line-picker-search-input');
    if (input) input.placeholder = t('picker.headerSearch');
  },

  closeLinePicker() {
    this._closeModalBackdrop(document.getElementById('line-picker-modal-backdrop'));
  },

  renderLinePicker() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('line-picker-container');
    if (!container) return;

    const fold = (s) => String(s || '').normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
    const q = fold((this.linePickerSearch || '').trim());
    const qCompact = q.replace(/[^a-z0-9]/g, '');
    const cityFilter = this.linePickerFilter || 'all';

    const filterFn = (l) => {
      if (cityFilter.startsWith('op:')) {
        if ((l.agencyId || 'mataro') !== cityFilter.slice(3)) return false;
      } else if (cityFilter !== 'all') {
        const matchId = String(l.id).toLowerCase() === cityFilter.toLowerCase() ||
                        String(l.code).toLowerCase() === `l${cityFilter}`.toLowerCase();
        if (!matchId) return false;
      }
      if (!q) return true;
      const code = fold(l.code || String(l.id));
      const codeCompact = code.replace(/[^a-z0-9]/g, '');
      const name = fold(l.name);
      const agency = fold(l.agency);
      return code.includes(q) || (qCompact && codeCompact.includes(qCompact)) || name.includes(q) || agency.includes(q) || ('linia ' + code).includes(q);
    };

    const linesToRender = this.pickerLines().filter(filterFn);

    if (linesToRender.length === 0) {
      container.innerHTML = `
        <div class="empty-state">
          <div class="empty-state-title">${this.esc(t('picker.noLines'))}</div>
          <div class="empty-state-text">${this.esc(t('picker.noLinesHint'))}</div>
        </div>
      `;
      return;
    }

    // One group per operator, in catalog order; scales to any number of lines.
    container.innerHTML = this.linesByOperator(linesToRender).map(({ op, lines }) => `
      <div class="line-category-group">
        <div class="line-category-title">
          <span>${this.esc(op.name)} (${lines.length})</span>
        </div>
        <div class="line-grid">
          ${lines.map(l => {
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
      </div>
    `).join('');
  },

  setupLinePicker() {
    const pickerContainer = document.getElementById('line-picker-container');
    pickerContainer?.addEventListener('click', (e) => {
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
        this.renderLinePicker();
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

    // The dock is rebuilt from the catalog (renderPickerFilterTabs): one delegated listener.
    filterTabsContainer?.addEventListener('click', (e) => {
      const tab = e.target.closest('[data-city]');
      if (!tab) return;
      e.preventDefault();
      this.linePickerFilter = tab.getAttribute('data-city') || 'all';
      filterTabsContainer.querySelectorAll('[data-city]').forEach(t => {
        const on = t === tab;
        t.classList.toggle('is-active', on);
        t.setAttribute('aria-pressed', String(on));
      });
      this.renderLinePicker();
    });
  }

  });
})();
