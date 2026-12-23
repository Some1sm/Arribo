/**
 * The order of the cards, chosen by the visitor and kept on the device. It moves the DOM nodes
 * (focus and reading order follow) and gives each card its move buttons.
 */
import { announceStatus } from '../../../../shared/a11y/announce';
import { ModalFocusManager } from '../../../../shared/a11y/modal';
import { t } from '../../../../shared/i18n/runtime';

export const ORDER_KEY = 'arribo_line_card_order_v2';
export const DEFAULT_ORDER = ['target', 'departures', 'map', 'schedule', 'telemetry', 'stops'] as const;
const LEFT = new Set(['target', 'departures', 'stops']);
const SINGLE_COLUMN = '(max-width: 1080px)';

export function loadOrder(): string[] {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(ORDER_KEY) || 'null');
    if (Array.isArray(raw) && raw.length === DEFAULT_ORDER.length && DEFAULT_ORDER.every((id) => raw.includes(id))) return raw as string[];
  } catch { /* unreadable: the default */ }
  return [...DEFAULT_ORDER];
}

type Movable = Element & { moveBefore?: (node: Node, child: Node | null) => void };

function move(parent: Movable, card: Element, before: Element | null): void {
  if (parent.moveBefore) {
    try {
      parent.moveBefore(card, before);
      return;
    } catch { /* not connected: the plain way */ }
  }
  parent.insertBefore(card, before);
}

export interface CardOrder {
  /** Shows or hides the move buttons. */
  setReordering: (on: boolean) => void;
  reset: () => void;
  /** Card headings and button labels, after a language change. */
  relabel: () => void;
  destroy: () => void;
}

export function createCardOrder(grid: HTMLElement, onMoved: () => void): CardOrder {
  let order = loadOrder();
  const cards = new Map<string, HTMLElement>();
  for (const card of grid.querySelectorAll<HTMLElement>('[data-workspace-card]')) cards.set(card.dataset.workspaceCard!, card);
  const left = grid.querySelector('.line-workspace-panel');
  const right = grid.querySelector('.line-workspace-map');
  const single = () => Boolean(window.matchMedia?.(SINGLE_COLUMN).matches);
  const reordering = () => grid.classList.contains('is-reordering');

  const visible = (id: string) => {
    const el = cards.get(id);
    if (!el || el.hidden) return false;
    const style = getComputedStyle(el);
    return style.display !== 'none' && style.visibility !== 'hidden';
  };
  /** The cards this one can trade places with: its column, or all in one column. */
  const group = (id: string) => (single() ? order : order.filter((x) => LEFT.has(x) === LEFT.has(id))).filter(visible);

  const place = (parent: Element | null, ids: string[]) => {
    if (!parent) return;
    let index = 0;
    for (const id of ids) {
      const card = cards.get(id);
      if (!card) continue;
      const there = parent.children[index] ?? null;
      if (there !== card) move(parent, card, there);
      index++;
    }
  };

  const button = (id: string, dir: string) => cards.get(id)?.querySelector<HTMLButtonElement>(`[data-reorder-dir="${dir}"]`) ?? null;

  const apply = () => {
    if (single() || !left || !right) place(grid, order);
    else {
      place(left, order.filter((id) => LEFT.has(id)));
      place(right, order.filter((id) => !LEFT.has(id)));
    }
    // Asking which cards are visible makes the browser lay the page out: only with the buttons on the screen.
    if (reordering()) for (const id of cards.keys()) {
      const peers = group(id);
      const at = peers.indexOf(id);
      const up = button(id, 'up');
      const down = button(id, 'down');
      if (up) up.disabled = at <= 0;
      if (down) down.disabled = at < 0 || at >= peers.length - 1;
    }
    onMoved();
  };

  const save = () => {
    try { localStorage.setItem(ORDER_KEY, JSON.stringify(order)); } catch { /* this visit only */ }
  };
  const labelOf = (id: string) =>
    cards.get(id)?.querySelector('h2, h3, strong')?.textContent?.replace(/\s+/g, ' ').trim() || id;

  const relabel = () => {
    for (const [id, card] of cards) {
      const name = labelOf(id);
      const title = card.querySelector('.card-reorder-label');
      if (title) title.textContent = name;
      const labels = { up: t('line.moveUpCard', { card: name }), down: t('line.moveDownCard', { card: name }), reset: t('line.reorderResetCard', { card: name }) };
      for (const [dir, label] of Object.entries(labels)) {
        const el = button(id, dir);
        el?.setAttribute('title', label);
        el?.setAttribute('aria-label', label);
      }
    }
  };

  const focusFirst = () => {
    const done = document.getElementById('btn-reorder-done') as HTMLButtonElement | null;
    if (done && !done.hidden && !done.disabled && !done.closest('[hidden]')) {
      done.focus();
      return;
    }
    [...grid.querySelectorAll<HTMLButtonElement>('.card-reorder-btn')]
      .find((b) => !b.disabled && visible(b.closest<HTMLElement>('[data-workspace-card]')?.dataset.workspaceCard ?? ''))?.focus();
  };

  const reset = () => {
    order = [...DEFAULT_ORDER];
    save();
    apply();
    announceStatus(t('line.reorderResetDone'), 'polite');
  };

  const press = (id: string, dir: string, pressed: HTMLButtonElement) => {
    if (dir === 'reset') {
      reset();
      if (!pressed.disabled) pressed.focus();
      else focusFirst();
      return;
    }
    const peers = group(id);
    const other = peers[peers.indexOf(id) + (dir === 'up' ? -1 : 1)];
    if (!other) return;
    const a = order.indexOf(id);
    const b = order.indexOf(other);
    [order[a], order[b]] = [order[b]!, order[a]!];
    save();
    apply();
    if (!pressed.disabled) pressed.focus();
    else {
      const opposite = button(id, dir === 'up' ? 'down' : 'up');
      if (opposite && !opposite.disabled) opposite.focus();
      else focusFirst();
    }
    const after = group(id);
    announceStatus(t('line.reorderMoved', { card: labelOf(id), pos: after.indexOf(id) + 1, total: after.length }), 'polite');
  };

  const bars: HTMLElement[] = [];
  for (const [id, card] of cards) {
    const bar = document.createElement('div');
    bar.className = 'card-reorder-bar';
    bar.hidden = true;
    const label = document.createElement('span');
    label.className = 'card-reorder-label';
    const buttons = document.createElement('div');
    buttons.className = 'card-reorder-btns';
    for (const [dir, sign] of [['up', '↑'], ['down', '↓'], ['reset', '↺']] as const) {
      const el = document.createElement('button');
      el.type = 'button';
      el.className = 'card-reorder-btn';
      el.dataset.reorderDir = dir;
      el.textContent = sign;
      el.addEventListener('click', () => press(id, dir, el));
      buttons.appendChild(el);
    }
    bar.append(label, buttons);
    card.prepend(bar);
    bars.push(bar);
  }
  relabel();

  const onEscape = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || e.defaultPrevented || !reordering()) return;
    const menu = document.getElementById('header-settings-menu');
    if ((menu && !menu.hidden) || ModalFocusManager.isOpen() || document.querySelector('.modal-backdrop.active')) return;
    e.preventDefault();
    grid.dispatchEvent(new CustomEvent('arribo:reorder-done'));
  };
  const onResize = () => { if (reordering()) apply(); };
  const media = window.matchMedia?.(SINGLE_COLUMN);
  media?.addEventListener?.('change', apply);
  window.addEventListener('resize', onResize);
  document.addEventListener('keydown', onEscape);
  apply();

  return {
    setReordering(on) {
      const was = reordering();
      if (on === was) return;
      const active = document.activeElement;
      const inside = Boolean(active?.closest('.card-reorder-bar, #reorder-mode-banner, #btn-reorder-cards'));
      grid.classList.toggle('is-reordering', on);
      for (const bar of bars) bar.hidden = !on;
      relabel();
      if (on) {
        apply();
        // The banner that holds "done" is shown in the same turn.
        requestAnimationFrame(focusFirst);
        announceStatus(t('line.reorderEntered'), 'polite');
      } else {
        if (inside) document.getElementById('btn-header-settings')?.focus();
        announceStatus(t('line.reorderExited'), 'polite');
      }
    },
    reset,
    relabel,
    destroy() {
      media?.removeEventListener?.('change', apply);
      window.removeEventListener('resize', onResize);
      document.removeEventListener('keydown', onEscape);
      for (const bar of bars) bar.remove();
      grid.classList.remove('is-reordering');
    },
  };
}
