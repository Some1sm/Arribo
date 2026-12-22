import { beforeEach, describe, expect, it, vi } from 'vitest';
import { announceStatus, MODAL_INERT_EXEMPT_ATTR, mountLiveRegions } from '../src/shared/a11y/announce';
import { ModalFocusManager } from '../src/shared/a11y/modal';
import { OverlayCoordinator } from '../src/shared/a11y/overlays';

const $ = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;
const frame = () => new Promise((r) => requestAnimationFrame(() => r(undefined)));
const key = (name: string, shiftKey = false) => {
  const e = new KeyboardEvent('keydown', { key: name, shiftKey, bubbles: true, cancelable: true });
  (document.activeElement ?? document.body).dispatchEvent(e);
  return e;
};

beforeEach(() => {
  for (const id of ['m1', 'm2']) ModalFocusManager.close($(id), { restoreFocus: false });
  // jsdom has no layout: give every element a box.
  vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
  document.body.innerHTML = `
    <main id="page"><button id="trigger">open</button><button id="fallback">f</button></main>
    <div id="m1"><button id="a">a</button><input id="b"><button id="c">c</button></div>
    <div id="m2"><button id="d">d</button></div>`;
  $('trigger').focus();
});

describe('ModalFocusManager', () => {
  it('moves focus in, makes the rest inert, and returns focus on close', async () => {
    ModalFocusManager.open($('m1'), { initialFocus: '#b' });
    expect($('m1').classList.contains('active')).toBe(true);
    expect($('page').inert).toBe(true);
    await frame();
    expect(document.activeElement).toBe($('b'));
    ModalFocusManager.close($('m1'));
    expect($('page').inert).toBeFalsy();
    expect($('m1').classList.contains('active')).toBe(false);
    expect(document.activeElement).toBe($('trigger'));
  });

  it('keeps Tab inside and closes on Escape', async () => {
    const onClose = vi.fn(() => ModalFocusManager.close($('m1')));
    ModalFocusManager.open($('m1'), { onClose });
    await frame();
    expect(document.activeElement).toBe($('a'));
    key('Tab', true);
    expect(document.activeElement).toBe($('c'));
    key('Tab');
    expect(document.activeElement).toBe($('a'));
    key('Escape');
    expect(onClose).toHaveBeenCalledOnce();
    expect(ModalFocusManager.isOpen()).toBe(false);
  });

  it('leaves Escape to an expanded combobox', async () => {
    const onClose = vi.fn();
    ModalFocusManager.open($('m1'), { onClose });
    await frame();
    $('b').setAttribute('role', 'combobox');
    $('b').setAttribute('aria-expanded', 'true');
    $('b').focus();
    key('Escape');
    expect(onClose).not.toHaveBeenCalled();
    ModalFocusManager.close($('m1'));
  });

  it('stacks: only the top one is live, closing it returns to the one below', async () => {
    ModalFocusManager.open($('m1'));
    await frame();
    $('c').focus();
    ModalFocusManager.open($('m2'));
    await frame();
    expect(ModalFocusManager.getTop()).toBe($('m2'));
    expect($('m1').inert).toBe(true);
    ModalFocusManager.close($('m2'));
    expect($('m1').inert).toBeFalsy();
    expect(document.activeElement).toBe($('c'));
    ModalFocusManager.close($('m1'));
  });

  it('uses the fallback when the trigger is gone', async () => {
    ModalFocusManager.open($('m1'), { fallbackFocus: '#fallback' });
    await frame();
    $('trigger').remove();
    ModalFocusManager.close($('m1'));
    expect(document.activeElement).toBe($('fallback'));
  });

  it('keeps exempt elements reachable', () => {
    mountLiveRegions();
    ModalFocusManager.open($('m1'));
    expect($('arribo-live-polite').getAttribute(MODAL_INERT_EXEMPT_ATTR)).toBe('true');
    expect($('arribo-live-polite').inert).toBeFalsy();
    ModalFocusManager.close($('m1'));
  });

  it('preserveFocus puts focus back after its element is replaced', () => {
    const page = $('page');
    $('trigger').focus();
    ModalFocusManager.preserveFocus(page, () => { page.innerHTML = '<button id="n">n</button>'; }, '#n');
    expect(document.activeElement).toBe($('n'));
  });
});

describe('live regions', () => {
  it('creates a polite and an assertive region and repeats a message', async () => {
    document.body.innerHTML = '';
    mountLiveRegions();
    mountLiveRegions();
    expect(document.body.children).toHaveLength(2);
    expect($('arribo-live-polite').getAttribute('role')).toBe('status');
    expect($('arribo-live-assertive').getAttribute('role')).toBe('alert');
    announceStatus('Hola');
    expect($('arribo-live-polite').textContent).toBe('');
    await frame();
    expect($('arribo-live-polite').textContent).toBe('Hola');
    announceStatus('Hola');
    expect($('arribo-live-polite').textContent).toBe('');
    await frame();
    expect($('arribo-live-polite').textContent).toBe('Hola');
    announceStatus('Alerta', 'assertive');
    announceStatus('   ');
    await frame();
    expect($('arribo-live-assertive').textContent).toBe('Alerta');
    expect($('arribo-live-polite').textContent).toBe('Hola');
  });
});

describe('OverlayCoordinator', () => {
  it('dismisses the others and survives a broken one', () => {
    const close = vi.fn();
    const offs = [
      OverlayCoordinator.register('bad', { isOpen: () => { throw new Error('x'); }, close }),
      OverlayCoordinator.register('menu', { isOpen: () => true, close }),
    ];
    expect(OverlayCoordinator.hasOpen('menu')).toBe(false);
    OverlayCoordinator.dismissAll('menu');
    expect(close).not.toHaveBeenCalled();
    OverlayCoordinator.dismissAll();
    expect(close).toHaveBeenCalledOnce();
    offs.forEach((off) => off());
    expect(OverlayCoordinator.hasOpen()).toBe(false);
  });
});
