/**
 * Shared WAI-ARIA 1.2 editable combobox with list autocomplete controller
 * for Arribo!. Attaches attachCombobox to window.__ArriboShared.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});
  let comboboxUid = 0;

  function attachCombobox(config = {}) {
    const {
      input,
      listbox,
      optionSelector = '[role="option"]',
      activeClass = 'is-active',
      openClass = null,
      useDisplayToggle = false,
      selectFirstOnEnter = false,
      listboxLabel = null,
      liveRegion = null,
      onSelect = null,
      onOpen = null,
      onClose = null
    } = config;

    if (!input || !listbox) return null;

    const doc = input.ownerDocument || global.document;
    if (!listbox.id) {
      listbox.id = `arribo-combobox-listbox-${++comboboxUid}`;
    }
    const listboxId = listbox.id;

    input.setAttribute('role', 'combobox');
    input.setAttribute('aria-autocomplete', 'list');
    input.setAttribute('aria-expanded', 'false');
    input.setAttribute('aria-controls', listboxId);
    input.removeAttribute('aria-activedescendant');

    listbox.setAttribute('role', 'listbox');
    if (!listbox.getAttribute('aria-label') && !listbox.getAttribute('aria-labelledby')) {
      listbox.setAttribute('aria-label', listboxLabel || shared.t('util.combobox.suggestionsLabel', null, 'Suggeriments'));
    }

    let statusEl = liveRegion || (doc && typeof doc.getElementById === 'function' ? doc.getElementById(`${listboxId}-status`) : null);
    if (!statusEl && doc && typeof doc.createElement === 'function') {
      statusEl = doc.createElement('div');
      statusEl.id = `${listboxId}-status`;
      statusEl.className = 'sr-only';
      if (listbox.parentNode && typeof listbox.parentNode.insertBefore === 'function') {
        listbox.parentNode.insertBefore(statusEl, listbox.nextSibling || null);
      }
    }
    if (statusEl) {
      statusEl.setAttribute('role', 'status');
      statusEl.setAttribute('aria-live', 'polite');
      statusEl.setAttribute('aria-atomic', 'true');
    }

    let openState = false;
    let activeIndex = -1;
    let optionEls = [];

    const queryOptions = () => Array.from(listbox.querySelectorAll(optionSelector));
    const announce = (message) => {
      if (!statusEl) return;
      statusEl.textContent = message ? String(message) : '';
    };

    const setActiveIndex = (idx) => {
      optionEls = queryOptions();
      if (optionEls.length === 0 || idx < 0 || idx >= optionEls.length) {
        activeIndex = -1;
        for (const el of optionEls) {
          el.setAttribute('aria-selected', 'false');
          el.classList.remove(activeClass);
        }
        input.removeAttribute('aria-activedescendant');
        return null;
      }

      activeIndex = idx;
      for (let i = 0; i < optionEls.length; i++) {
        const el = optionEls[i];
        if (!el.id) el.id = `${listboxId}-opt-${i}`;
        el.setAttribute('role', 'option');
        const isActive = i === activeIndex;
        el.setAttribute('aria-selected', isActive ? 'true' : 'false');
        el.classList.toggle(activeClass, isActive);
      }
      const activeEl = optionEls[activeIndex];
      input.setAttribute('aria-activedescendant', activeEl.id);
      if (typeof activeEl.scrollIntoView === 'function') {
        activeEl.scrollIntoView({ block: 'nearest' });
      }
      return activeEl;
    };

    const sync = ({ announce: shouldAnnounce = false, emptyMessage = null } = {}) => {
      optionEls = queryOptions();
      for (let i = 0; i < optionEls.length; i++) {
        const el = optionEls[i];
        el.id = `${listboxId}-opt-${i}`;
        el.setAttribute('role', 'option');
        el.setAttribute('aria-selected', 'false');
        el.classList.remove(activeClass);
      }
      activeIndex = -1;
      input.removeAttribute('aria-activedescendant');

      if (openState) {
        if (optionEls.length > 0) {
          listbox.setAttribute('role', 'listbox');
          input.setAttribute('aria-expanded', 'true');
        } else {
          listbox.setAttribute('role', 'note');
          input.setAttribute('aria-expanded', 'false');
        }
      }

      if (shouldAnnounce) {
        if (optionEls.length === 0) {
          announce(emptyMessage || shared.t('util.combobox.noResults', null, 'Cap resultat trobat'));
        } else if (optionEls.length === 1) {
          announce(shared.t('util.combobox.oneResult', null, '1 resultat disponible'));
        } else {
          announce(shared.t('util.combobox.manyResults', { count: optionEls.length }, '{count} resultats disponibles'));
        }
      }
      return optionEls.length;
    };

    const open = ({ announce: shouldAnnounce = true, emptyMessage = null } = {}) => {
      const count = sync({ announce: shouldAnnounce, emptyMessage });
      if (openClass) listbox.classList.add(openClass);
      if (useDisplayToggle || !openClass) listbox.style.display = 'block';
      openState = true;
      if (count > 0) {
        listbox.setAttribute('role', 'listbox');
        input.setAttribute('aria-expanded', 'true');
      } else {
        listbox.setAttribute('role', 'note');
        input.setAttribute('aria-expanded', 'false');
      }
      if (typeof onOpen === 'function') onOpen();
    };

    const close = ({ clearStatus = false } = {}) => {
      const wasOpen = openState;
      openState = false;
      activeIndex = -1;
      for (const el of optionEls) {
        el.setAttribute('aria-selected', 'false');
        el.classList.remove(activeClass);
      }
      listbox.setAttribute('role', 'listbox');
      input.setAttribute('aria-expanded', 'false');
      input.removeAttribute('aria-activedescendant');
      if (openClass) listbox.classList.remove(openClass);
      if (useDisplayToggle || !openClass) listbox.style.display = 'none';
      if (clearStatus) announce('');
      if (wasOpen && typeof onClose === 'function') onClose();
    };

    const commitOption = (optionEl, event) => {
      if (!optionEl) return false;
      close();
      if (typeof onSelect === 'function') onSelect(optionEl, event);
      return true;
    };

    const onKeydown = (e) => {
      if (e.key === 'ArrowDown') {
        const opts = queryOptions();
        if (opts.length === 0) return;
        e.preventDefault();
        if (!openState) { open({ announce: false }); setActiveIndex(0); }
        else setActiveIndex(activeIndex < opts.length - 1 ? activeIndex + 1 : 0);
        return;
      }
      if (e.key === 'ArrowUp') {
        const opts = queryOptions();
        if (opts.length === 0) return;
        e.preventDefault();
        if (!openState) { open({ announce: false }); setActiveIndex(opts.length - 1); }
        else setActiveIndex(activeIndex > 0 ? activeIndex - 1 : opts.length - 1);
        return;
      }
      if (e.key === 'Home') {
        if (!openState) return;
        const opts = queryOptions();
        if (opts.length === 0) return;
        e.preventDefault();
        setActiveIndex(0);
        return;
      }
      if (e.key === 'End') {
        if (!openState) return;
        const opts = queryOptions();
        if (opts.length === 0) return;
        e.preventDefault();
        setActiveIndex(opts.length - 1);
        return;
      }
      if (e.key === 'Enter') {
        if (!openState) return;
        const opts = queryOptions();
        const target = (activeIndex >= 0 && opts[activeIndex])
          ? opts[activeIndex]
          : (selectFirstOnEnter && opts.length > 0 ? opts[0] : null);
        if (target) {
          e.preventDefault();
          commitOption(target, e);
        }
        return;
      }
      if (e.key === 'Escape') {
        if (!openState) return;
        e.preventDefault();
        if (typeof e.stopPropagation === 'function') e.stopPropagation();
        close();
      }
    };

    // Keep focus on the combobox input so blur does not race with click selection.
    const onListboxMousedown = (e) => { e.preventDefault(); };
    const onListboxClick = (e) => {
      const target = e.target;
      const option = target && typeof target.closest === 'function' ? target.closest(optionSelector) : null;
      if (!option) return;
      if (typeof listbox.contains === 'function' && !listbox.contains(option)) return;
      e.preventDefault();
      commitOption(option, e);
    };
    const onInputBlur = (e) => {
      if (e?.relatedTarget && typeof listbox.contains === 'function' && listbox.contains(e.relatedTarget)) return;
      if (openState) close();
    };
    const onDocumentClick = (e) => {
      if (!openState) return;
      const insideInput = typeof input.contains === 'function' && input.contains(e.target);
      const insideListbox = typeof listbox.contains === 'function' && listbox.contains(e.target);
      if (!insideInput && !insideListbox) close();
    };
    const onWindowBlur = () => { if (openState) close(); };
    const onVisibilityChange = () => { if (doc && doc.hidden && openState) close(); };

    input.addEventListener('keydown', onKeydown);
    input.addEventListener('blur', onInputBlur);
    listbox.addEventListener('mousedown', onListboxMousedown);
    listbox.addEventListener('click', onListboxClick);
    if (doc && typeof doc.addEventListener === 'function') {
      doc.addEventListener('click', onDocumentClick);
      doc.addEventListener('visibilitychange', onVisibilityChange);
    }
    if (typeof global.addEventListener === 'function') {
      global.addEventListener('blur', onWindowBlur);
    }

    return {
      input,
      listbox,
      liveRegion: statusEl,
      sync,
      open,
      close,
      announce,
      setActiveIndex,
      isOpen: () => openState,
      getActiveIndex: () => activeIndex,
      getActiveOption: () => (activeIndex >= 0 ? optionEls[activeIndex] || null : null),
      hasActiveOption: () => openState && activeIndex >= 0 && Boolean(optionEls[activeIndex]),
      getOptions: () => queryOptions(),
      destroy() {
        input.removeEventListener('keydown', onKeydown);
        input.removeEventListener('blur', onInputBlur);
        listbox.removeEventListener('mousedown', onListboxMousedown);
        listbox.removeEventListener('click', onListboxClick);
        if (doc && typeof doc.removeEventListener === 'function') {
          doc.removeEventListener('click', onDocumentClick);
          doc.removeEventListener('visibilitychange', onVisibilityChange);
        }
        if (typeof global.removeEventListener === 'function') {
          global.removeEventListener('blur', onWindowBlur);
        }
      }
    };
  }

  Object.assign(shared, {
    attachCombobox
  });
})(typeof window !== 'undefined' ? window : globalThis);
