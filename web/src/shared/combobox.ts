/** WAI-ARIA 1.2 editable combobox with list autocomplete, on top of markup the caller renders. */
import { t } from './i18n/runtime';

export interface ComboboxOptions {
  input: HTMLInputElement;
  listbox: HTMLElement;
  optionSelector?: string;
  activeClass?: string;
  /** Class that shows the list; without it `style.display` is toggled. */
  openClass?: string | null;
  useDisplayToggle?: boolean;
  selectFirstOnEnter?: boolean;
  listboxLabel?: string | null;
  liveRegion?: HTMLElement | null;
  onSelect?: (option: HTMLElement, event: Event) => void;
  /** Enter without a marked option. True when it was dealt with: the list is of an older text. */
  onEnter?: () => boolean;
  onOpen?: () => void;
  onClose?: () => void;
}

export interface AnnounceOptions {
  announce?: boolean;
  emptyMessage?: string | null;
}

export type Combobox = ReturnType<typeof attachCombobox>;

let uid = 0;

export function attachCombobox(config: ComboboxOptions) {
  const {
    input,
    listbox,
    optionSelector = '[role="option"]',
    activeClass = 'is-active',
    openClass = null,
    useDisplayToggle = false,
    selectFirstOnEnter = false,
    onSelect,
    onEnter,
    onOpen,
    onClose,
  } = config;
  const listboxId = (listbox.id ||= `arribo-combobox-listbox-${++uid}`);

  input.setAttribute('role', 'combobox');
  input.setAttribute('aria-autocomplete', 'list');
  input.setAttribute('aria-expanded', 'false');
  input.setAttribute('aria-controls', listboxId);
  input.removeAttribute('aria-activedescendant');
  listbox.setAttribute('role', 'listbox');
  if (!listbox.getAttribute('aria-label') && !listbox.getAttribute('aria-labelledby')) {
    listbox.setAttribute('aria-label', config.listboxLabel || t('util.combobox.suggestionsLabel'));
  }

  let status = config.liveRegion || document.getElementById(`${listboxId}-status`);
  if (!status) {
    status = document.createElement('div');
    status.id = `${listboxId}-status`;
    status.className = 'sr-only';
    listbox.parentNode?.insertBefore(status, listbox.nextSibling);
  }
  status.setAttribute('role', 'status');
  status.setAttribute('aria-live', 'polite');
  status.setAttribute('aria-atomic', 'true');

  let opened = false;
  let activeIndex = -1;
  let options: HTMLElement[] = [];

  const query = () => [...listbox.querySelectorAll<HTMLElement>(optionSelector)];
  const announce = (message: string) => {
    status.textContent = message;
  };
  const unmark = (els: HTMLElement[]) => {
    for (const el of els) {
      el.setAttribute('aria-selected', 'false');
      el.classList.remove(activeClass);
    }
  };
  const showRole = (count: number) => {
    listbox.setAttribute('role', count > 0 ? 'listbox' : 'note');
    input.setAttribute('aria-expanded', count > 0 ? 'true' : 'false');
  };

  const setActiveIndex = (index: number): HTMLElement | null => {
    options = query();
    const active = options[index];
    if (!active) {
      activeIndex = -1;
      unmark(options);
      input.removeAttribute('aria-activedescendant');
      return null;
    }
    activeIndex = index;
    options.forEach((el, i) => {
      el.id ||= `${listboxId}-opt-${i}`;
      el.setAttribute('role', 'option');
      el.setAttribute('aria-selected', i === index ? 'true' : 'false');
      el.classList.toggle(activeClass, i === index);
    });
    input.setAttribute('aria-activedescendant', active.id);
    active.scrollIntoView?.({ block: 'nearest' });
    return active;
  };

  /** Call after rewriting the list: numbers the options and resets the active one. */
  const sync = ({ announce: speak = false, emptyMessage = null }: AnnounceOptions = {}): number => {
    options = query();
    options.forEach((el, i) => {
      el.id = `${listboxId}-opt-${i}`;
      el.setAttribute('role', 'option');
    });
    unmark(options);
    activeIndex = -1;
    input.removeAttribute('aria-activedescendant');
    if (opened) showRole(options.length);
    if (speak) {
      if (options.length === 0) announce(emptyMessage || t('util.combobox.noResults'));
      else if (options.length === 1) announce(t('util.combobox.oneResult'));
      else announce(t('util.combobox.manyResults', { count: options.length }));
    }
    return options.length;
  };

  const open = ({ announce: speak = true, emptyMessage = null }: AnnounceOptions = {}) => {
    const count = sync({ announce: speak, emptyMessage });
    if (openClass) listbox.classList.add(openClass);
    if (useDisplayToggle || !openClass) listbox.style.display = 'block';
    opened = true;
    showRole(count);
    onOpen?.();
  };

  const close = ({ clearStatus = false }: { clearStatus?: boolean } = {}) => {
    const wasOpen = opened;
    opened = false;
    activeIndex = -1;
    unmark(options);
    listbox.setAttribute('role', 'listbox');
    input.setAttribute('aria-expanded', 'false');
    input.removeAttribute('aria-activedescendant');
    if (openClass) listbox.classList.remove(openClass);
    if (useDisplayToggle || !openClass) listbox.style.display = 'none';
    if (clearStatus) announce('');
    if (wasOpen) onClose?.();
  };

  const commit = (option: HTMLElement, event: Event) => {
    close();
    onSelect?.(option, event);
  };

  const onKeydown = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      const count = query().length;
      if (!count) return;
      e.preventDefault();
      const down = e.key === 'ArrowDown';
      if (!opened) {
        open({ announce: false });
        setActiveIndex(down ? 0 : count - 1);
      } else if (down) {
        setActiveIndex(activeIndex < count - 1 ? activeIndex + 1 : 0);
      } else {
        setActiveIndex(activeIndex > 0 ? activeIndex - 1 : count - 1);
      }
      return;
    }
    if (e.key === 'Enter' && !(opened && query()[activeIndex]) && onEnter?.()) {
      e.preventDefault();
      return;
    }
    if (!opened) return;
    if (e.key === 'Home' || e.key === 'End') {
      const count = query().length;
      if (!count) return;
      e.preventDefault();
      setActiveIndex(e.key === 'Home' ? 0 : count - 1);
    } else if (e.key === 'Enter') {
      const els = query();
      const target = els[activeIndex] ?? (selectFirstOnEnter ? els[0] : undefined);
      if (target) {
        e.preventDefault();
        commit(target, e);
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close();
    }
  };

  const listeners = new AbortController();
  const signal = listeners.signal;
  input.addEventListener('keydown', onKeydown, { signal });
  input.addEventListener('blur', () => { if (opened) close(); }, { signal });
  // The focus stays on the input so blur does not race with a click on an option.
  listbox.addEventListener('mousedown', (e) => e.preventDefault(), { signal });
  listbox.addEventListener('click', (e) => {
    const option = (e.target as Element | null)?.closest?.<HTMLElement>(optionSelector);
    if (!option || !listbox.contains(option)) return;
    e.preventDefault();
    commit(option, e);
  }, { signal });
  document.addEventListener('click', (e) => {
    if (opened && !input.contains(e.target as Node) && !listbox.contains(e.target as Node)) close();
  }, { signal });
  document.addEventListener('visibilitychange', () => { if (document.hidden && opened) close(); }, { signal });
  window.addEventListener('blur', () => { if (opened) close(); }, { signal });

  return {
    input,
    listbox,
    liveRegion: status,
    sync,
    open,
    close,
    announce,
    setActiveIndex,
    isOpen: () => opened,
    getActiveIndex: () => activeIndex,
    getActiveOption: () => options[activeIndex] ?? null,
    hasActiveOption: () => opened && Boolean(options[activeIndex]),
    getOptions: query,
    destroy: () => listeners.abort(),
  };
}
