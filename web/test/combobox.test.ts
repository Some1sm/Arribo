import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { attachCombobox, type Combobox } from '../src/shared/combobox';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { initI18n } from '../src/shared/i18n/runtime';

let input: HTMLInputElement;
let list: HTMLElement;
let box: Combobox;
const picked = vi.fn();
const closed = vi.fn();
const press = (key: string) => {
  const event = new KeyboardEvent('keydown', { key, cancelable: true, bubbles: true });
  input.dispatchEvent(event);
  return event;
};
const options = (n: number) => Array.from({ length: n }, (_, i) => `<div role="option">o${i}</div>`).join('');

beforeAll(() => initI18n([commonNs, mainNs]));
beforeEach(() => {
  box?.destroy();
  picked.mockReset();
  closed.mockReset();
  document.body.innerHTML = '<input><div></div>';
  input = document.querySelector('input')!;
  list = document.querySelector('div')!;
  box = attachCombobox({ input, listbox: list, onSelect: (o) => picked(o.textContent), onClose: closed });
  list.innerHTML = options(3);
});

describe('combobox', () => {
  it('sets the ARIA 1.2 wiring', () => {
    expect(input.getAttribute('role')).toBe('combobox');
    expect(input.getAttribute('aria-controls')).toBe(list.id);
    expect(input.getAttribute('aria-expanded')).toBe('false');
    expect(list.getAttribute('aria-label')).toBeTruthy();
    expect(box.liveRegion.getAttribute('aria-live')).toBe('polite');
  });

  it('announces the number of results and marks an empty list as a note', () => {
    box.open();
    expect(box.liveRegion.textContent).toContain('3');
    expect(input.getAttribute('aria-expanded')).toBe('true');
    list.innerHTML = '';
    box.sync({ announce: true, emptyMessage: 'Res' });
    expect(box.liveRegion.textContent).toBe('Res');
    expect(list.getAttribute('role')).toBe('note');
    expect(input.getAttribute('aria-expanded')).toBe('false');
  });

  it('moves with the arrows, wrapping, and with Home and End', () => {
    expect(press('ArrowDown').defaultPrevented).toBe(true);
    expect(box.getActiveIndex()).toBe(0);
    press('ArrowUp');
    expect(box.getActiveIndex()).toBe(2);
    press('ArrowDown');
    expect(box.getActiveIndex()).toBe(0);
    press('End');
    expect(input.getAttribute('aria-activedescendant')).toBe(box.getActiveOption()!.id);
    expect(box.getActiveOption()!.getAttribute('aria-selected')).toBe('true');
    press('Home');
    expect(box.getActiveIndex()).toBe(0);
  });

  it('opens on the last option with ArrowUp', () => {
    press('ArrowUp');
    expect(box.isOpen()).toBe(true);
    expect(box.getActiveIndex()).toBe(2);
  });

  it('commits with Enter or a click, closes with Escape or blur', () => {
    press('ArrowDown');
    press('Enter');
    expect(picked).toHaveBeenLastCalledWith('o0');
    expect(box.isOpen()).toBe(false);
    box.open();
    expect(press('Enter').defaultPrevented).toBe(false);
    (list.children[1] as HTMLElement).click();
    expect(picked).toHaveBeenLastCalledWith('o1');
    box.open();
    press('Escape');
    expect(box.isOpen()).toBe(false);
    expect(input.hasAttribute('aria-activedescendant')).toBe(false);
    box.open();
    input.dispatchEvent(new FocusEvent('blur'));
    expect(box.isOpen()).toBe(false);
    box.open();
    document.body.click();
    expect(box.isOpen()).toBe(false);
    closed.mockReset();
    box.close();
    expect(closed).not.toHaveBeenCalled();
  });

  it('destroy() removes the listeners', () => {
    box.destroy();
    press('ArrowDown');
    expect(box.isOpen()).toBe(false);
  });
});
