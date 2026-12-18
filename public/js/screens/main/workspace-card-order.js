/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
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
    const leftPanel = grid.querySelector('.line-workspace-panel');
    const rightPanel = grid.querySelector('.line-workspace-map');
    const mobileMq = typeof window.matchMedia === 'function' ? window.matchMedia('(max-width: 1080px)') : null;

    const isSingleCol = () => Boolean(
      typeof window.matchMedia === 'function' ? window.matchMedia('(max-width: 1080px)').matches : mobileMq?.matches
    );

    const isCardVisible = (id) => {
      const el = cardMap.get(id);
      if (!el || el.hidden) return false;
      const st = window.getComputedStyle(el);
      return st.display !== 'none' && st.visibility !== 'hidden';
    };

    const getGroupFor = (id) => {
      const singleCol = isSingleCol();
      const pool = singleCol ? order : order.filter(x => (LEFT_IDS.has(id) ? LEFT_IDS.has(x) : RIGHT_IDS.has(x)));
      return pool.filter(isCardVisible);
    };

    const moveCard = (parent, card, refNode) => {
      if (typeof parent.moveBefore === 'function') {
        try {
          parent.moveBefore(card, refNode);
          return;
        } catch {}
      }
      parent.insertBefore(card, refNode);
    };

    const syncParentOrder = (parent, orderedIds) => {
      if (!parent) return;
      let cursorIdx = 0;
      for (const id of orderedIds) {
        const card = cardMap.get(id);
        if (!card) continue;
        const currentAtCursor = parent.children?.[cursorIdx] || null;
        if (card.parentNode === parent && currentAtCursor === card) {
          cursorIdx += 1;
          continue;
        }
        moveCard(parent, card, currentAtCursor);
        cursorIdx += 1;
      }
    };

    const applyOrder = () => {
      const singleCol = isSingleCol();
      if (singleCol || !leftPanel || !rightPanel) {
        syncParentOrder(grid, order);
      } else {
        syncParentOrder(leftPanel, order.filter(id => LEFT_IDS.has(id)));
        syncParentOrder(rightPanel, order.filter(id => RIGHT_IDS.has(id)));
      }
      cards.forEach(card => {
        const id = card.getAttribute('data-workspace-card');
        if (card.style) card.style.order = '';
        const idx = order.indexOf(id);
        if (idx >= 0) {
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

    const announce = (msg) => {
      window.TransitUtils?.announceStatus?.(msg, 'polite');
    };

    const resetOrder = () => {
      order = [...DEFAULT_ORDER];
      saveOrder();
      applyOrder();
      announce(window.TransitUtils.t('line.reorderResetDone'));
    };

    const labelFor = (id) => {
      const el = cardMap.get(id);
      const heading = el?.querySelector('h2, h3, strong')?.textContent?.replace(/\s+/g, ' ').trim();
      return heading || id;
    };

    const syncReorderI18n = () => {
      const active = grid.classList.contains('is-reordering');
      if (toggleBtn) {
        const label = toggleBtn.querySelector('span');
        if (label) label.textContent = window.TransitUtils.t(active ? 'line.reorderDone' : 'line.reorderBtn');
      }
      cards.forEach(c => {
        const id = c.getAttribute('data-workspace-card');
        const cardLabel = labelFor(id);
        const lbl = c.querySelector('.card-reorder-label');
        if (lbl) lbl.textContent = cardLabel;
        const upLabel = window.TransitUtils.t('line.moveUpCard', { card: cardLabel });
        const downLabel = window.TransitUtils.t('line.moveDownCard', { card: cardLabel });
        const resetLabel = window.TransitUtils.t('line.reorderResetCard', { card: cardLabel });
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

    const focusDoneOrFirstCardBtn = () => {
      if (doneBtn && !doneBtn.hidden && !doneBtn.disabled && typeof doneBtn.focus === 'function') {
        doneBtn.focus();
        return;
      }
      const firstEnabled = Array.from(grid.querySelectorAll('.card-reorder-btn')).find(btn => {
        if (btn.disabled) return false;
        const cardEl = btn.closest?.('[data-workspace-card]');
        const cid = cardEl?.getAttribute?.('data-workspace-card');
        return cid ? isCardVisible(cid) : true;
      });
      firstEnabled?.focus?.();
    };

    const setWorkspaceReordering = (active) => {
      const wasActive = grid.classList.contains('is-reordering');
      const isActive = Boolean(active);
      const settingsMenu = document.getElementById('header-settings-menu');
      const settingsBtn = document.getElementById('btn-header-settings');
      const reorderBars = Array.from(grid.querySelectorAll?.('.card-reorder-bar') || []);
      const activeEl = document.activeElement;
      const focusInReorderUi = Boolean(
        !isActive && activeEl && (
          (banner && banner.contains?.(activeEl)) ||
          (toggleBtn && (activeEl === toggleBtn || toggleBtn.contains?.(activeEl))) ||
          activeEl.closest?.('.card-reorder-bar')
        )
      );
      const focusContainer = isActive
        ? settingsMenu
        : [banner, toggleBtn, ...reorderBars].filter(Boolean);
      const fallbackTarget = isActive
        ? () => doneBtn || document.getElementById('btn-reorder-done')
        : () => settingsBtn || document.getElementById('btn-header-settings');
      const mutate = () => {
        grid.classList.toggle('is-reordering', isActive);
        if (toggleBtn) {
          toggleBtn.classList.toggle('active', isActive);
          toggleBtn.setAttribute('aria-pressed', isActive ? 'true' : 'false');
        }
        if (banner) {
          banner.hidden = !isActive;
        }
        reorderBars.forEach(bar => {
          bar.hidden = !isActive;
        });
        syncReorderI18n();
        if (isActive) {
          if (settingsMenu) settingsMenu.hidden = true;
          settingsBtn?.setAttribute?.('aria-expanded', 'false');
          applyOrder();
        }
      };
      const mfm = window.TransitUtils?.ModalFocusManager;
      if (typeof mfm?.preserveFocus === 'function') {
        mfm.preserveFocus(focusContainer, mutate, fallbackTarget);
      } else {
        mutate();
        if (!isActive && wasActive && focusInReorderUi) {
          (settingsBtn || document.getElementById('btn-header-settings'))?.focus?.();
        }
      }
      if (isActive) {
        focusDoneOrFirstCardBtn();
        if (!wasActive) {
          announce(window.TransitUtils.t('line.reorderEntered'));
        }
      } else if (wasActive) {
        announce(window.TransitUtils.t('line.reorderExited'));
      }
    };

    this._syncWorkspaceReorderI18n = syncReorderI18n;
    this._setWorkspaceReordering = setWorkspaceReordering;

    cards.forEach(card => {
      const id = card.getAttribute('data-workspace-card');
      if (!id || card.querySelector('.card-reorder-bar')) return;
      const cardLabel = labelFor(id);
      const upLabel = window.TransitUtils.t('line.moveUpCard', { card: cardLabel });
      const downLabel = window.TransitUtils.t('line.moveDownCard', { card: cardLabel });
      const resetLabel = window.TransitUtils.t('line.reorderResetCard', { card: cardLabel });
      const bar = document.createElement('div');
      bar.className = 'card-reorder-bar';
      bar.hidden = !grid.classList.contains('is-reordering');
      bar.innerHTML = `
        <span class="card-reorder-label">${this.esc(cardLabel)}</span>
        <div class="card-reorder-btns">
          <button type="button" class="card-reorder-btn" data-reorder-dir="up" title="${this.esc(upLabel)}" aria-label="${this.esc(upLabel)}">↑</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="down" title="${this.esc(downLabel)}" aria-label="${this.esc(downLabel)}">↓</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="reset" title="${this.esc(resetLabel)}" aria-label="${this.esc(resetLabel)}">↺</button>
        </div>
      `;
      bar.addEventListener('click', (e) => {
        const btn = e.target.closest('[data-reorder-dir]');
        if (!btn) return;
        const dir = btn.getAttribute('data-reorder-dir');
        if (dir === 'reset') {
          resetOrder();
          if (!btn.disabled && typeof btn.focus === 'function') {
            btn.focus();
          } else {
            focusDoneOrFirstCardBtn();
          }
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
        if (!btn.disabled && typeof btn.focus === 'function') {
          btn.focus();
        } else {
          const oppositeDir = dir === 'up' ? 'down' : 'up';
          const oppositeBtn = bar.querySelector(`[data-reorder-dir="${oppositeDir}"]`);
          if (oppositeBtn && !oppositeBtn.disabled && typeof oppositeBtn.focus === 'function') {
            oppositeBtn.focus();
          } else {
            focusDoneOrFirstCardBtn();
          }
        }
        const nextGroup = getGroupFor(id);
        const newPos = nextGroup.indexOf(id) + 1;
        if (newPos > 0) {
          announce(window.TransitUtils.t('line.reorderMoved', { card: labelFor(id), pos: newPos, total: nextGroup.length }));
        }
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
      if (window.TransitUtils?.ModalFocusManager?.isOpen?.() || document.querySelector?.('.modal-backdrop.active')) return;
      e.preventDefault();
      setWorkspaceReordering(false);
    });

    if (banner) {
      banner.hidden = !grid.classList.contains('is-reordering');
    }

    const handleViewportChange = () => {
      applyOrder();
    };
    if (mobileMq?.addEventListener) {
      mobileMq.addEventListener('change', handleViewportChange);
    } else if (mobileMq?.addListener) {
      mobileMq.addListener(handleViewportChange);
    }

    window.addEventListener('resize', () => {
      if (grid.classList.contains('is-reordering')) applyOrder();
    });

    applyOrder();
  }
  });
})();
