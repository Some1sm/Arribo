import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { ModalFocusManager } from '../src/shared/a11y/modal';
import { attachCombobox } from '../src/shared/combobox';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { defineNamespace, initI18n, lang, setLang, t } from '../src/shared/i18n/runtime';
import { getStoredTheme } from '../src/shared/settings';
import { showToast } from '../src/shared/ui/toast';

const frames = () => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done())));

beforeAll(() => initI18n([commonNs, mainNs]));
afterEach(() => vi.useRealTimers());
beforeEach(() => {
  localStorage.clear();
  document.body.innerHTML = '';
});

describe('toast', () => {
  it('shows plain text, reads it out and goes away by itself, in one container', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'] });
    showToast('<img src=x>');
    showToast('second');
    expect(document.querySelectorAll('#app-toast-container')).toHaveLength(1);
    const [first] = document.querySelectorAll<HTMLElement>('.app-toast-item');
    expect(document.querySelector('.app-toast-container img')).toBeNull();
    expect(first!.querySelector('.app-toast-msg')!.textContent).toBe('<img src=x>');
    await vi.advanceTimersByTimeAsync(20);
    expect(first!.classList.contains('show')).toBe(true);
    expect(document.getElementById('arribo-live-polite')!.textContent).toBe('second');
    await vi.advanceTimersByTimeAsync(3500);
    expect(first!.classList.contains('hide')).toBe(true);
    await vi.advanceTimersByTimeAsync(300);
    expect(document.querySelectorAll('.app-toast-item')).toHaveLength(0);
  });

  it('closes from its button', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout'] });
    showToast('hello');
    const close = document.querySelector<HTMLButtonElement>('.app-toast-close')!;
    expect(close.getAttribute('aria-label')).toBe(t('common.close'));
    close.click();
    await vi.advanceTimersByTimeAsync(250);
    expect(document.querySelector('.app-toast-item')).toBeNull();
  });
});

describe('combobox options', () => {
  function make(extra: Partial<Parameters<typeof attachCombobox>[0]> = {}) {
    document.body.innerHTML = '<div id="outer"><input><ul></ul></div>';
    const input = document.querySelector('input')!;
    const listbox = document.querySelector('ul')!;
    const picked = vi.fn();
    const box = attachCombobox({ input, listbox, onSelect: (o) => picked(o.textContent), ...extra });
    listbox.innerHTML = '<li class="header">Stops</li><li role="option">a</li><li role="option">b</li>';
    const press = (key: string) => {
      const event = new KeyboardEvent('keydown', { key, cancelable: true, bubbles: true });
      input.dispatchEvent(event);
      return event;
    };
    return { input, listbox, box, picked, press };
  }

  it('shows the list by class alone when told so', () => {
    const { listbox, box } = make({ openClass: 'open' });
    box.open();
    expect(listbox.classList.contains('open')).toBe(true);
    expect(listbox.style.display).toBe('');
    box.close();
    expect(listbox.classList.contains('open')).toBe(false);
  });

  it('keeps headers out of the options and can stay quiet', () => {
    const { listbox, box, input } = make();
    box.open({ announce: false });
    expect(box.liveRegion.textContent).toBe('');
    expect(box.getOptions().map((o) => o.textContent)).toEqual(['a', 'b']);
    expect(listbox.querySelector('.header')!.hasAttribute('role')).toBe(false);
    box.setActiveIndex(1);
    expect(input.getAttribute('aria-activedescendant')).toBe(`${listbox.id}-opt-1`);
    const down = new MouseEvent('mousedown', { bubbles: true, cancelable: true });
    listbox.querySelector('li[role="option"]')!.dispatchEvent(down);
    expect(down.defaultPrevented).toBe(true);
  });

  it('takes the first option on Enter when asked to', () => {
    const { box, picked, press } = make({ selectFirstOnEnter: true });
    box.open();
    press('Enter');
    expect(picked).toHaveBeenCalledWith('a');
  });

  it('keeps the first Escape to itself and lets the second through', () => {
    const { box, press } = make();
    const outer = vi.fn();
    document.getElementById('outer')!.addEventListener('keydown', outer);
    box.open();
    press('Escape');
    expect(outer).not.toHaveBeenCalled();
    press('Escape');
    expect(outer).toHaveBeenCalledTimes(1);
  });
});

describe('modal', () => {
  it('keeps the first trigger when the same dialog is opened again', async () => {
    document.body.innerHTML = '<button id="trigger">t</button><div id="dialog"><button id="in">in</button></div>';
    const trigger = document.getElementById('trigger')!;
    const dialog = document.getElementById('dialog')!;
    trigger.focus();
    ModalFocusManager.open(dialog);
    await frames();
    document.getElementById('in')!.focus();
    ModalFocusManager.open(dialog);
    ModalFocusManager.close(dialog);
    expect(document.activeElement).toBe(trigger);
  });
});

describe('stored settings', () => {
  it('ignores a theme that does not exist', () => {
    vi.stubGlobal('matchMedia', () => ({ matches: false }));
    localStorage.setItem('arribo_theme', 'purple');
    expect(getStoredTheme()).toBe('dark');
  });
});

describe('a language that fails to load', () => {
  it('keeps the current one and can be tried again', async () => {
    let fail = true;
    const strings = async () => {
      if (fail) throw new TypeError('offline');
      return { default: { 'common.close': 'Cerrar' } };
    };
    await initI18n([defineNamespace('static', {}, { es: strings, en: strings })]);
    const before = lang();
    expect(await setLang('es')).toBe(false);
    expect(lang()).toBe(before);
    fail = false;
    expect(await setLang('es')).toBe(true);
    expect(lang()).toBe('es');
  });
});
