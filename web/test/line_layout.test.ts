/** Ported from app_schematic_favs_card_order (card order), a11y_structure (sheet handle) and mobile_layout. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createCardOrder, DEFAULT_ORDER, loadOrder, ORDER_KEY } from '../src/pages/home/line/layout/cardOrder';
import { bindSheetDrag } from '../src/pages/home/line/layout/sheetDrag';
import { MAP_WINDOW } from '../src/pages/home/line/layout/metrics';
import { namespaces } from '../src/pages/home/Page';
import { initI18n, setLang } from '../src/shared/i18n/runtime';

const media = (narrow: boolean) => vi.stubGlobal('matchMedia', (q: string) => ({
  matches: q.includes('max-width') ? narrow : !narrow, addEventListener() {}, removeEventListener() {},
}));

const card = (id: string) => `<div data-workspace-card="${id}" tabindex="-1"><h3>${id}</h3></div>`;
const PAGE = `<button id="btn-header-settings"></button><button id="btn-reorder-done">done</button>
<section id="grid"><div class="line-workspace-panel">${['target', 'departures', 'stops'].map(card).join('')}</div>
<div class="line-workspace-map">${['map', 'schedule', 'telemetry'].map(card).join('')}</div></section>`;

const grid = () => document.getElementById('grid')!;
const ids = (selector: string) => [...document.querySelectorAll<HTMLElement>(`${selector} [data-workspace-card]`)].map((c) => c.dataset.workspaceCard);
const button = (id: string, dir: string) => document.querySelector<HTMLButtonElement>(`[data-workspace-card="${id}"] [data-reorder-dir="${dir}"]`)!;

beforeEach(async () => {
  localStorage.clear();
  await initI18n(namespaces);
  await setLang('en');
  document.body.innerHTML = PAGE;
  media(false);
});
afterEach(() => vi.unstubAllGlobals());

describe('card order', () => {
  it('an unreadable or incomplete stored order gives the default', () => {
    for (const stored of ['{', '["map"]', '"x"', JSON.stringify(['map', 'map', 'map', 'map', 'map', 'map'])]) {
      localStorage.setItem(ORDER_KEY, stored);
      expect(loadOrder()).toEqual([...DEFAULT_ORDER]);
    }
  });

  it('two columns trade within a column, one column across all, and hidden cards are skipped', () => {
    const moved = vi.fn();
    let order = createCardOrder(grid(), moved);
    order.setReordering(true);
    expect(grid().classList.contains('is-reordering')).toBe(true);
    button('target', 'down').click();
    expect(ids('.line-workspace-panel')).toEqual(['departures', 'target', 'stops']);
    expect(ids('.line-workspace-map')).toEqual(['map', 'schedule', 'telemetry']);
    expect(JSON.parse(localStorage.getItem(ORDER_KEY)!)[0]).toBe('departures');
    order.destroy();
    expect(document.querySelector('.card-reorder-bar')).toBeNull();

    document.body.innerHTML = PAGE;
    localStorage.clear();
    media(true);
    document.querySelector<HTMLElement>('[data-workspace-card="departures"]')!.hidden = true;
    order = createCardOrder(grid(), moved);
    order.setReordering(true);
    expect([...grid().children].filter((c) => c.hasAttribute('data-workspace-card')).map((c) => (c as HTMLElement).dataset.workspaceCard))
      .toEqual([...DEFAULT_ORDER]);
    expect(button('target', 'up').disabled).toBe(true);
    button('target', 'down').click();
    expect(JSON.parse(localStorage.getItem(ORDER_KEY)!).filter((x: string) => x !== 'departures')[0]).toBe('map');
    order.destroy();
  });

  it('reset restores the default; Escape asks to leave unless a menu or dialog is open', () => {
    localStorage.setItem(ORDER_KEY, JSON.stringify([...DEFAULT_ORDER].reverse()));
    const order = createCardOrder(grid(), () => {});
    const done = vi.fn();
    grid().addEventListener('arribo:reorder-done', done);
    const escape = () => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    escape();
    expect(done).not.toHaveBeenCalled();
    order.setReordering(true);
    const modal = document.createElement('div');
    modal.className = 'modal-backdrop active';
    document.body.append(modal);
    escape();
    expect(done).not.toHaveBeenCalled();
    modal.remove();
    escape();
    expect(done).toHaveBeenCalledTimes(1);
    order.reset();
    expect(ids('.line-workspace-panel')).toEqual(['target', 'departures', 'stops']);
    expect(JSON.parse(localStorage.getItem(ORDER_KEY)!)).toEqual([...DEFAULT_ORDER]);
    order.destroy();
  });

  it('focus goes to "done" on entering and back to the settings button on leaving; labels follow the language', async () => {
    vi.stubGlobal('requestAnimationFrame', (cb: () => void) => { cb(); return 1; });
    const order = createCardOrder(grid(), () => {});
    order.setReordering(true);
    expect(document.activeElement?.id).toBe('btn-reorder-done');
    button('schedule', 'up').focus();
    order.setReordering(false);
    expect(document.activeElement?.id).toBe('btn-header-settings');
    const english = button('schedule', 'up').getAttribute('aria-label');
    await setLang('ca');
    order.relabel();
    expect(button('schedule', 'up').getAttribute('aria-label')).not.toBe(english);
    order.destroy();
  });
});

describe('phone sheet handle', () => {
  const setup = () => {
    document.body.innerHTML = `<div id="view-active-line"><div class="direction-bar"></div><div id="card"><div id="handle"></div></div></div>`;
    document.body.className = 'is-active-line-view';
    document.body.removeAttribute('style');
    media(true);
    vi.stubGlobal('innerHeight', 800);
    const handle = document.getElementById('handle')!;
    const cardEl = document.getElementById('card')!;
    cardEl.style.marginTop = '289px';
    document.querySelector('.direction-bar')!.getBoundingClientRect = () => ({ bottom: 168, height: 40 }) as DOMRect;
    const resized = vi.fn();
    const unbind = bindSheetDrag(handle, cardEl, resized);
    return { handle, cardEl, unbind, resized };
  };
  const value = () => parseFloat(document.body.style.getPropertyValue(MAP_WINDOW));
  const pointer = (el: HTMLElement, type: string, y: number) =>
    el.dispatchEvent(Object.assign(new MouseEvent(type, { bubbles: true, clientY: y }), { pointerId: 1, pointerType: 'touch' }));

  it('announces its range at once', () => {
    const { handle, unbind } = setup();
    expect(handle.getAttribute('aria-valuemin')).toBe('56');
    expect(handle.getAttribute('aria-valuemax')).toBe('522');
    expect(handle.getAttribute('aria-valuenow')).toBe('289');
    expect(handle.getAttribute('aria-valuetext')).toBe('289 px');
    unbind();
  });

  it('the range does not shrink when the page is scrolled', () => {
    const { handle, unbind } = setup();
    vi.stubGlobal('scrollY', 600);
    document.querySelector('.direction-bar')!.getBoundingClientRect = () => ({ bottom: -432, height: 40 }) as DOMRect;
    window.dispatchEvent(new Event('resize'));
    expect(handle.getAttribute('aria-valuemax')).toBe('522');
    unbind();
  });

  it('a click cycles presets, double click resets', () => {
    const { handle, unbind } = setup();
    const seen = [1, 2, 3].map(() => { handle.click(); return value(); });
    expect(seen).toEqual([522, 56, 289]);
    handle.dispatchEvent(new MouseEvent('dblclick'));
    expect(document.body.style.getPropertyValue(MAP_WINDOW)).toBe('');
    expect(handle.getAttribute('aria-valuenow')).toBe('289');
    unbind();
  });

  it('jitter under 4px is a click; a drag resizes and swallows the click that follows', () => {
    vi.useFakeTimers();
    const { handle, cardEl, unbind } = setup();
    pointer(handle, 'pointerdown', 300);
    pointer(handle, 'pointermove', 302);
    pointer(handle, 'pointerup', 302);
    expect(document.body.style.getPropertyValue(MAP_WINDOW)).toBe('');
    handle.click();
    expect(value()).toBe(522);
    handle.dispatchEvent(new MouseEvent('dblclick'));
    pointer(handle, 'pointerdown', 300);
    pointer(handle, 'pointermove', 340);
    expect(cardEl.classList.contains('is-sheet-dragging')).toBe(true);
    pointer(handle, 'pointerup', 340);
    handle.click();
    expect(value()).toBe(329);
    expect(cardEl.classList.contains('is-sheet-dragging')).toBe(false);
    unbind();
    vi.useRealTimers();
  });

  it('arrows, Home, End and Enter; nothing on a desktop', () => {
    const { handle, unbind } = setup();
    const press = (key: string) => handle.dispatchEvent(new KeyboardEvent('keydown', { key, cancelable: true }));
    press('ArrowDown');
    expect(value()).toBe(321);
    press('Home');
    expect(value()).toBe(56);
    press('End');
    expect(value()).toBe(522);
    press('Enter');
    expect(value()).toBe(56);
    media(false);
    press('End');
    expect(value()).toBe(56);
    unbind();
  });
});
