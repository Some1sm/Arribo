/** The hover-and-tap tooltip, and the offsets that keep content clear of the sticky header. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { OverlayCoordinator } from '../src/shared/a11y/overlays';
import { syncStickyHeaderOffset } from '../src/shared/a11y/sticky';
import { bindAccessibleTooltip } from '../src/shared/a11y/tooltip';

const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;

describe('tooltip', () => {
  let unbind: () => void;
  const tip = () => byId('tip');
  const fire = (id: string, type: string, related: EventTarget | null = null) =>
    byId(id).dispatchEvent(new MouseEvent(type, { bubbles: type === 'click', relatedTarget: related }));
  const escape = () => {
    const event = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    document.dispatchEvent(event);
    return event;
  };

  beforeEach(() => {
    document.body.innerHTML = '<button id="help" data-tooltip="old">?</button><div id="tip" hidden><b id="inner">x</b></div><button id="away">a</button>';
    unbind = bindAccessibleTooltip(byId('help'), tip(), 'test-tooltip');
  });
  afterEach(() => unbind());

  it('opens on hover and stays while the pointer is on it', () => {
    expect(byId('help').hasAttribute('data-tooltip')).toBe(false);
    fire('help', 'mouseenter');
    expect(tip().hidden).toBe(false);
    fire('help', 'mouseleave', tip());
    fire('tip', 'mouseenter');
    expect(tip().hidden).toBe(false);
    fire('tip', 'mouseleave', document.body);
    expect(tip().hidden).toBe(true);
  });

  it('opens on focus and tap, and closes on leaving it or clicking elsewhere', () => {
    byId('help').focus();
    expect(tip().hidden).toBe(false);
    fire('help', 'mouseleave', document.body);
    expect(tip().hidden).toBe(false);
    byId('away').focus();
    expect(tip().hidden).toBe(true);
    byId('help').click();
    byId('inner').click();
    expect(tip().hidden).toBe(false);
    byId('away').click();
    expect(tip().hidden).toBe(true);
  });

  it('takes its Escape and does not reopen until the pointer has left', () => {
    expect(escape().defaultPrevented).toBe(false);
    fire('help', 'mouseenter');
    expect(escape().defaultPrevented).toBe(true);
    expect(tip().hidden).toBe(true);
    fire('help', 'mouseenter');
    expect(tip().hidden).toBe(true);
    fire('help', 'mouseleave', document.body);
    fire('help', 'mouseenter');
    expect(tip().hidden).toBe(false);
  });

  it('closes with the other overlays and lets go when unbound', () => {
    byId('help').click();
    OverlayCoordinator.dismissAll(null);
    expect(tip().hidden).toBe(true);
    unbind();
    byId('help').click();
    expect(tip().hidden).toBe(true);
  });
});

describe('sticky header offset', () => {
  let heights: Record<string, number>;
  let resized: () => void;
  let phone: () => void;
  const root = () => document.documentElement.style;
  const value = (name: string) => root().getPropertyValue(name);

  beforeEach(() => {
    heights = { 'app-header': 56.2, 'observatori-toolbar': 40 };
    document.body.innerHTML = '<header class="app-header"></header><div class="observatori-toolbar" style="position: sticky"></div>';
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      return { height: heights[this.className] ?? 0 } as DOMRect;
    });
    vi.stubGlobal('ResizeObserver', class {
      constructor(callback: () => void) { resized = callback; }
      observe() {}
      disconnect() {}
    });
    vi.stubGlobal('matchMedia', () => ({ addEventListener: (_: string, fn: () => void) => { phone = fn; }, removeEventListener() {} }));
    root().cssText = '';
  });

  it('adds the header, a toolbar that is stuck and a margin, and follows their size', () => {
    const sync = syncStickyHeaderOffset();
    expect(value('--header-height')).toBe('57px');
    expect(value('--sticky-offset-top')).toBe('113px');
    heights['app-header'] = 136;
    resized();
    expect(value('--sticky-offset-top')).toBe('192px');
    document.querySelector<HTMLElement>('.observatori-toolbar')!.style.position = 'static';
    phone();
    expect(value('--sticky-offset-top')).toBe('152px');
    sync.disconnect();
    heights['app-header'] = 10;
    resized();
    expect(value('--header-height')).toBe('136px');
  });

  it('keeps the last value while the header has no height', () => {
    const sync = syncStickyHeaderOffset({ buffer: 0 });
    heights['app-header'] = 0;
    expect(sync.update()).toBeNull();
    expect(value('--header-height')).toBe('57px');
    sync.disconnect();
  });

  it('listens to window resizes where elements cannot be observed', () => {
    vi.stubGlobal('ResizeObserver', undefined);
    const sync = syncStickyHeaderOffset();
    heights['app-header'] = 80;
    window.dispatchEvent(new Event('resize'));
    expect(value('--header-height')).toBe('80px');
    sync.disconnect();
  });
});
