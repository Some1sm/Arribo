import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export const workspaceReorderMethods = {
  setupWorkspaceCardOrder() {
    const grid = document.getElementById('view-explorer-grid');
    const toggleBtn = document.getElementById('btn-reorder-cards');
    const banner = document.getElementById('reorder-mode-banner');
    const doneBtn = document.getElementById('btn-reorder-done');
    const resetBtn = document.getElementById('btn-reorder-reset');
    if (!grid) return;

    const STORAGE_KEY = 'arribo_line_card_order_v2';
    const DEFAULT_ORDER = ['target', 'departures', 'map', 'schedule', 'telemetry', 'stops'];
    const LEFT_IDS = new Set(['target', 'departures', 'stops']);
    const RIGHT_IDS = new Set(['map', 'schedule', 'telemetry']);
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);

    const loadOrder = () => {
      try {
        const raw = JSON.parse(localStorage.getItem(STORAGE_KEY) || 'null');
        if (Array.isArray(raw) && raw.length === DEFAULT_ORDER.length && DEFAULT_ORDER.every(id => raw.includes(id))) {
          return raw;
        }
      } catch {}
      return [...DEFAULT_ORDER];
    };

    let order = loadOrder();
    const cards = Array.from(grid.querySelectorAll('[data-workspace-card]'));
    const cardMap = new Map(cards.map(c => [c.getAttribute('data-workspace-card'), c]));

    const isCardVisible = (id) => {
      const el = cardMap.get(id);
      if (!el || el.hidden) return false;
      const st = window.getComputedStyle(el);
      return st.display !== 'none' && st.visibility !== 'hidden';
    };

    const getGroupFor = (id) => {
      const singleCol = window.matchMedia('(max-width: 1080px)').matches;
      const pool = singleCol ? order : order.filter(x => (LEFT_IDS.has(id) ? LEFT_IDS.has(x) : RIGHT_IDS.has(x)));
      return pool.filter(isCardVisible);
    };

    const applyOrder = () => {
      cards.forEach(card => {
        const id = card.getAttribute('data-workspace-card');
        const idx = order.indexOf(id);
        if (idx >= 0) {
          card.style.order = String(idx + 1);
          const group = getGroupFor(id);
          const gIdx = group.indexOf(id);
          const upBtn = card.querySelector('[data-reorder-dir="up"]');
          const downBtn = card.querySelector('[data-reorder-dir="down"]');
          if (upBtn) upBtn.disabled = gIdx <= 0;
          if (downBtn) downBtn.disabled = gIdx < 0 || gIdx >= group.length - 1;
        }
      });
      this.mapController?.invalidateSize();
    };

    const saveOrder = () => {
      try { localStorage.setItem(STORAGE_KEY, JSON.stringify(order)); } catch {}
    };

    const resetOrder = () => {
      order = [...DEFAULT_ORDER];
      saveOrder();
      applyOrder();
    };

    const labelFor = (id) => {
      const el = cardMap.get(id);
      const heading = el?.querySelector('h2, h3, strong')?.textContent?.trim();
      return heading || id;
    };

    const syncReorderI18n = () => {
      const active = grid.classList.contains('is-reordering');
      if (toggleBtn) {
        const label = toggleBtn.querySelector('span');
        if (label) label.textContent = t(active ? 'line.reorderDone' : 'line.reorderBtn');
      }
      const upLabel = t('line.moveUp');
      const downLabel = t('line.moveDown');
      const resetLabel = t('line.reorderReset');
      cards.forEach(c => {
        const lbl = c.querySelector('.card-reorder-label');
        if (lbl) lbl.textContent = labelFor(c.getAttribute('data-workspace-card'));
        const upBtn = c.querySelector('[data-reorder-dir="up"]');
        if (upBtn) {
          upBtn.setAttribute('title', upLabel);
          upBtn.setAttribute('aria-label', upLabel);
        }
        const downBtn = c.querySelector('[data-reorder-dir="down"]');
        if (downBtn) {
          downBtn.setAttribute('title', downLabel);
          downBtn.setAttribute('aria-label', downLabel);
        }
        const cardResetBtn = c.querySelector('[data-reorder-dir="reset"]');
        if (cardResetBtn) {
          cardResetBtn.setAttribute('title', resetLabel);
          cardResetBtn.setAttribute('aria-label', resetLabel);
        }
      });
    };

    const setWorkspaceReordering = (active) => {
      const isActive = Boolean(active);
      grid.classList.toggle('is-reordering', isActive);
      if (toggleBtn) {
        toggleBtn.classList.toggle('active', isActive);
        toggleBtn.setAttribute('aria-pressed', isActive ? 'true' : 'false');
      }
      if (banner) {
        banner.hidden = !isActive;
      }
      syncReorderI18n();
      if (isActive) {
        const settingsMenu = document.getElementById('header-settings-menu');
        const settingsBtn = document.getElementById('btn-header-settings');
        if (settingsMenu) settingsMenu.hidden = true;
        settingsBtn?.setAttribute?.('aria-expanded', 'false');
        applyOrder();
      }
    };

    this._syncWorkspaceReorderI18n = syncReorderI18n;
    this._setWorkspaceReordering = setWorkspaceReordering;

    cards.forEach(card => {
      const id = card.getAttribute('data-workspace-card');
      if (!id || card.querySelector('.card-reorder-bar')) return;
      const bar = document.createElement('div');
      bar.className = 'card-reorder-bar';
      bar.innerHTML = `
        <span class="card-reorder-label">${this.esc(labelFor(id))}</span>
        <div class="card-reorder-btns">
          <button type="button" class="card-reorder-btn" data-reorder-dir="up" title="${this.esc(t('line.moveUp'))}" aria-label="${this.esc(t('line.moveUp'))}">↑</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="down" title="${this.esc(t('line.moveDown'))}" aria-label="${this.esc(t('line.moveDown'))}">↓</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="reset" title="${this.esc(t('line.reorderReset'))}" aria-label="${this.esc(t('line.reorderReset'))}">↺</button>
        </div>
      `;
      bar.addEventListener('click', (e) => {
        const btn = e.target.closest('[data-reorder-dir]');
        if (!btn) return;
        const dir = btn.getAttribute('data-reorder-dir');
        if (dir === 'reset') {
          resetOrder();
          return;
        }
        const group = getGroupFor(id);
        const gIdx = group.indexOf(id);
        const neighborId = dir === 'up' ? group[gIdx - 1] : (dir === 'down' ? group[gIdx + 1] : null);
        if (!neighborId) return;
        const a = order.indexOf(id);
        const b = order.indexOf(neighborId);
        if (a < 0 || b < 0) return;
        [order[a], order[b]] = [order[b], order[a]];
        saveOrder();
        applyOrder();
      });
      card.prepend(bar);
    });

    if (toggleBtn) {
      toggleBtn.addEventListener('click', () => {
        setWorkspaceReordering(!grid.classList.contains('is-reordering'));
      });
    }

    if (doneBtn) {
      doneBtn.addEventListener('click', () => {
        setWorkspaceReordering(false);
      });
    }

    if (resetBtn) {
      resetBtn.addEventListener('click', () => {
        resetOrder();
      });
    }

    document.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      if (!grid.classList.contains('is-reordering')) return;
      const settingsMenu = document.getElementById('header-settings-menu');
      if (settingsMenu && !settingsMenu.hidden) return;
      if (TransitUtils?.ModalFocusManager?.isOpen?.() || document.querySelector?.('.modal-backdrop.active')) return;
      e.preventDefault();
      setWorkspaceReordering(false);
    });

    if (banner) {
      banner.hidden = !grid.classList.contains('is-reordering');
    }

    window.addEventListener('resize', () => {
      if (grid.classList.contains('is-reordering')) applyOrder();
    });

    applyOrder();
  }
};
