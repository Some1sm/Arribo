/** The offsets that keep content clear of the sticky header. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { syncStickyHeaderOffset } from '../src/shared/a11y/sticky';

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
