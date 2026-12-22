/** The map behind the home page: folding, unfolding, the wheel, full screen and popups under the cards. */
import type L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { leaveMapWindow, scrollToLandingTop, toggleExplore, watchMapWindow } from '../src/pages/home/landing/network/landingScroll';
import { OverlayCoordinator } from '../src/shared/a11y/overlays';
import { panPopupIntoView } from '../src/map/networkView';

const has = (name: string) => document.body.classList.contains(name);
const byId = (id: string) => document.getElementById(id)!;
let changed: ReturnType<typeof vi.fn<() => void>>;
let zoom: ReturnType<typeof vi.fn<(event: WheelEvent, direction: 1 | -1) => void>>;
let stop: () => void;
let scrolled: ScrollToOptions[];
let widen: (() => void)[];
let reduced: boolean;

const setY = (y: number) => Object.defineProperty(window, 'scrollY', { value: y, configurable: true });
const scroll = (y: number) => {
  setY(y);
  window.dispatchEvent(new Event('scroll'));
};
const wheel = (target: EventTarget, deltaY: number, init: WheelEventInit = {}) => {
  const event = new WheelEvent('wheel', { bubbles: true, cancelable: true, deltaY, ...init });
  target.dispatchEvent(event);
  return event;
};
const touch = (type: string, y: number, target: EventTarget = document.body) => {
  const event = new Event(type, { bubbles: true });
  Object.defineProperty(event, 'touches', { value: [{ clientY: y }] });
  target.dispatchEvent(event);
};
const escape = (init: KeyboardEventInit = {}) => {
  const event = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true, ...init });
  document.dispatchEvent(event);
  return event;
};

beforeEach(() => {
  vi.useFakeTimers({ now: 10_000 });
  document.body.className = 'is-landing-view';
  document.body.innerHTML = `
    <div id="view-landing">
      <div class="landing-hero-card"><input id="landing-hero-search-input"><div class="landing-search-results-dropdown"><b id="suggestion"></b></div>
        <div class="landing-op-row is-expanded"><b id="opchip"></b></div></div>
      <div id="landing-network-map-section"><div class="network-map-frame">
        <div id="network-map-container"><div class="leaflet-popup"><b id="inpopup"></b></div><button id="zoom-in"></button></div>
        <div class="network-map-filter-menu"><b id="infilter"></b></div>
        <button id="network-map-fullscreen"></button></div></div>
      <div id="landing-discovery-sheet"><button id="btn-landing-expand-map"></button><button id="sheet-other"></button></div>
    </div>
    <footer class="app-footer"><a href="#x" id="footer-link">x</a></footer>`;
  widen = [];
  reduced = false;
  vi.stubGlobal('matchMedia', (query: string) => ({
    get matches() { return query.includes('reduced-motion') && reduced; },
    addEventListener: (_: string, fn: () => void, options?: { signal?: AbortSignal }) => {
      widen.push(fn);
      options?.signal?.addEventListener('abort', () => widen.splice(widen.indexOf(fn), 1));
    },
    removeEventListener() {},
  }));
  scrolled = [];
  vi.stubGlobal('scrollTo', (options: ScrollToOptions) => scrolled.push(options));
  setY(0);
  changed = vi.fn();
  zoom = vi.fn();
  stop = watchMapWindow(byId('network-map-container'), { changed, zoom });
});
afterEach(() => {
  stop();
  setY(0);
  vi.useRealTimers();
});

describe('folding the map away', () => {
  it('folds only past 40px of downward scroll, and never in full screen', () => {
    scroll(40);
    expect(has('is-map-collapsed')).toBe(false);
    scroll(41);
    expect(has('is-map-collapsed')).toBe(true);
    expect(byId('network-map-container').inert).toBe(true);
    expect(byId('network-map-container').getAttribute('aria-hidden')).toBe('true');
    leaveMapWindow();
    expect(byId('network-map-container').hasAttribute('aria-hidden')).toBe(false);
    toggleExplore();
    scroll(200);
    expect(has('is-map-collapsed')).toBe(false);
  });

  it('hands focus from the folded map to the button that brings it back, else to the search', () => {
    byId('zoom-in').focus();
    scroll(100);
    expect(document.activeElement).toBe(byId('btn-landing-expand-map'));
    scrollToLandingTop();
    scroll(0);
    byId('btn-landing-expand-map').remove();
    byId('zoom-in').focus();
    scroll(100);
    expect(document.activeElement).toBe(byId('landing-hero-search-input'));
  });

  it('leaves focus in the sheet alone', () => {
    byId('sheet-other').focus();
    scroll(100);
    expect(document.activeElement).toBe(byId('sheet-other'));
  });

  it('is not folded again by its own smooth scroll home', () => {
    scroll(300);
    scrollToLandingTop();
    expect(scrolled).toEqual([{ top: 0, behavior: 'smooth' }]);
    for (const y of [250, 120, 60]) scroll(y);
    expect(has('is-map-collapsed')).toBe(false);
    scroll(0);
    scroll(80);
    expect(has('is-map-collapsed')).toBe(true);
  });

  it('gives up the guard when the visitor scrolls down, the scroll ends or the view changes', () => {
    for (const interrupt of [() => scroll(330), () => { window.dispatchEvent(new Event('scrollend')); scroll(320); }, () => { leaveMapWindow(); scroll(320); }]) {
      scroll(300);
      scrollToLandingTop();
      interrupt();
      expect(has('is-map-collapsed')).toBe(true);
      leaveMapWindow();
    }
  });

  it('arms no guard when already at the top or with motion reduced', () => {
    scrollToLandingTop();
    scroll(100);
    expect(has('is-map-collapsed')).toBe(true);
    reduced = true;
    scrolled = [];
    setY(300);
    window.scrollTo = ((options: ScrollToOptions) => { scrolled.push(options); setY(0); }) as typeof window.scrollTo;
    scrollToLandingTop();
    expect(scrolled).toEqual([{ top: 0, behavior: 'auto' }]);
    scroll(100);
    expect(has('is-map-collapsed')).toBe(true);
  });
});

describe('unfolding by pulling or wheeling up at the top', () => {
  const fold = () => {
    scroll(100);
    scroll(0);
    expect(has('is-map-collapsed')).toBe(true);
  };

  it('needs a pull of 36px', () => {
    fold();
    touch('touchstart', 100);
    touch('touchmove', 135);
    expect(has('is-map-collapsed')).toBe(true);
    touch('touchmove', 136);
    expect(has('is-map-collapsed')).toBe(false);
  });

  it('measures the pull from where the page reached the top', () => {
    fold();
    setY(20);
    touch('touchstart', 100);
    touch('touchmove', 150);
    setY(0);
    touch('touchmove', 160);
    touch('touchmove', 190);
    expect(has('is-map-collapsed')).toBe(true);
    touch('touchmove', 196);
    expect(has('is-map-collapsed')).toBe(false);
  });

  it('adds up upward wheel ticks, starting over on a downward one or after a pause', () => {
    fold();
    wheel(window, -30);
    wheel(window, 10);
    wheel(window, -30);
    vi.advanceTimersByTime(300);
    wheel(window, -30);
    expect(has('is-map-collapsed')).toBe(true);
    wheel(window, -10);
    expect(has('is-map-collapsed')).toBe(false);
  });

  it.each(['#suggestion', '#opchip', '#infilter'])('ignores a pull inside %s', (selector) => {
    fold();
    const target = document.querySelector(selector)!;
    wheel(target, -100);
    touch('touchstart', 0, target);
    touch('touchmove', 100, target);
    expect(has('is-map-collapsed')).toBe(true);
  });

  it('ignores a wheel further down the page', () => {
    scroll(100);
    wheel(window, -100);
    expect(has('is-map-collapsed')).toBe(true);
  });
});

describe('the wheel over the map', () => {
  const map = () => byId('network-map-container');
  const later = () => vi.advanceTimersByTime(300);

  it('zooms in rolled up and out with Shift held, and leaves a plain scroll to the page', () => {
    expect(wheel(map(), -50).defaultPrevented).toBe(true);
    expect(zoom).toHaveBeenLastCalledWith(expect.any(WheelEvent), 1);
    later();
    wheel(map(), 50, { shiftKey: true });
    expect(zoom).toHaveBeenLastCalledWith(expect.any(WheelEvent), -1);
    later();
    wheel(map(), 0, { shiftKey: true, deltaX: 50 });
    expect(zoom).toHaveBeenCalledTimes(3);
    later();
    expect(wheel(map(), 120).defaultPrevented).toBe(false);
    expect(zoom).toHaveBeenCalledTimes(3);
  });

  it('takes one step per 40px of small ticks, not more often than every 180ms', () => {
    wheel(map(), -20);
    expect(zoom).not.toHaveBeenCalled();
    wheel(map(), -20);
    expect(zoom).toHaveBeenCalledTimes(1);
    wheel(map(), -100);
    expect(zoom).toHaveBeenCalledTimes(1);
    later();
    wheel(map(), -20);
    later();
    wheel(map(), -20);
    expect(zoom).toHaveBeenCalledTimes(1);
    later();
    wheel(map(), -3, { deltaMode: 1 });
    expect(zoom).toHaveBeenCalledTimes(2);
  });

  it('stays out of pinch gestures, popups, the filter menu and a page not at the top', () => {
    wheel(map(), -100, { ctrlKey: true });
    wheel(map(), -100, { metaKey: true });
    wheel(byId('inpopup'), -100);
    setY(10);
    wheel(map(), -100);
    setY(0);
    toggleExplore();
    wheel(map(), -100);
    toggleExplore();
    document.body.classList.add('is-map-collapsed');
    wheel(map(), -100);
    expect(zoom).not.toHaveBeenCalled();
  });
});

describe('full screen', () => {
  const foreground = () => [document.querySelector<HTMLElement>('.landing-hero-card')!, byId('landing-discovery-sheet'),
    document.querySelector<HTMLElement>('.app-footer')!];

  it('makes the cards inert, moves trapped focus to its button and restores all on Escape', () => {
    byId('footer-link').focus();
    toggleExplore();
    expect(foreground().map((element) => element.inert)).toEqual([true, true, true]);
    expect(document.activeElement).toBe(byId('network-map-fullscreen'));
    widen.forEach((fn) => fn());
    expect(has('is-map-explore')).toBe(true);
    escape();
    expect(has('is-map-explore')).toBe(false);
    expect(foreground().map((element) => element.inert)).toEqual([false, false, false]);
  });

  it('leaves an Escape that something else took', () => {
    toggleExplore();
    const taken = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    taken.preventDefault();
    document.dispatchEvent(taken);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    expect(has('is-map-explore')).toBe(true);
  });

  it('leaves Escape to an open menu first', () => {
    toggleExplore();
    let menu = true;
    const unregister = OverlayCoordinator.register('test-menu', { isOpen: () => menu, close: () => { menu = false; } });
    escape();
    expect(has('is-map-explore')).toBe(true);
    menu = false;
    escape();
    expect(has('is-map-explore')).toBe(false);
    unregister();
  });

  it('gives the page back when the map is taken down', () => {
    toggleExplore();
    stop();
    expect(has('is-map-explore')).toBe(false);
    expect(foreground().map((element) => element.inert)).toEqual([false, false, false]);
    expect(widen).toHaveLength(0);
    scroll(100);
    expect(has('is-map-collapsed')).toBe(false);
  });
});

describe('the button that brings the map back', () => {
  const press = () => byId('btn-landing-expand-map').click();

  it('moves its own focus to the full screen button without scrolling', () => {
    scroll(100);
    byId('btn-landing-expand-map').focus();
    const focus = vi.spyOn(byId('network-map-fullscreen'), 'focus');
    press();
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
    expect(document.activeElement).toBe(byId('network-map-fullscreen'));
  });

  it('falls back to the search when there is no usable full screen button', () => {
    for (const spoil of [() => { byId('network-map-fullscreen').hidden = true; }, () => byId('network-map-fullscreen').remove()]) {
      spoil();
      byId('btn-landing-expand-map').focus();
      press();
      expect(document.activeElement).toBe(byId('landing-hero-search-input'));
    }
  });

  it('takes no focus when it did not have it', () => {
    byId('sheet-other').focus();
    press();
    expect(document.activeElement).toBe(byId('sheet-other'));
  });
});

describe('a popup under the cards', () => {
  const box = (left: number, top: number, width: number, height: number) =>
    ({ left, top, width, height, right: left + width, bottom: top + height }) as DOMRect;
  function pan(popupBox: DOMRect, cards: { hero?: DOMRect; sheet?: DOMRect } = {}) {
    const element = document.createElement('div');
    element.getBoundingClientRect = () => popupBox;
    const container = document.createElement('div');
    container.getBoundingClientRect = () => box(0, 0, 1000, 800);
    document.querySelector('.landing-hero-card')!.getBoundingClientRect = () => cards.hero ?? box(0, 0, 0, 0);
    byId('landing-discovery-sheet').getBoundingClientRect = () => cards.sheet ?? box(0, 800, 0, 0);
    const panBy = vi.fn();
    vi.stubGlobal('requestAnimationFrame', (fn: FrameRequestCallback) => { fn(0); return 1; });
    panPopupIntoView({ getContainer: () => container, panBy } as unknown as L.Map, { getElement: () => element, isOpen: () => true } as unknown as L.Popup);
    return panBy;
  }

  it('brings it in from the sides, keeping 16px', () => {
    expect(pan(box(0, 300, 200, 100))).toHaveBeenCalledWith([-16, 0], { animate: true, duration: 0.25 });
    expect(pan(box(900, 300, 200, 100))).toHaveBeenCalledWith([116, 0], expect.anything());
  });

  it('clears the sheet without pushing the top under the hero', () => {
    const sheet = box(0, 500, 1000, 300);
    expect(pan(box(400, 300, 200, 200), { sheet })).toHaveBeenCalledWith([0, 14], expect.anything());
    const hero = box(0, 0, 1000, 290);
    // Only 2px of room above: the upward move stops there.
    expect(pan(box(400, 306, 200, 200), { sheet, hero })).toHaveBeenCalledWith([0, 2], expect.anything());
    expect(pan(box(400, 300, 200, 200), { hero })).toHaveBeenCalledWith([0, -4], expect.anything());
  });

  it('does not move for a card beside it, a pixel, or with no size, and rounds', () => {
    expect(pan(box(600, 100, 200, 100), { hero: box(0, 0, 500, 300) })).not.toHaveBeenCalled();
    expect(pan(box(15, 300, 200, 100))).not.toHaveBeenCalled();
    expect(pan(box(0, 0, 0, 0))).not.toHaveBeenCalled();
    expect(pan(box(3.4, 300, 200, 100))).toHaveBeenCalledWith([-13, 0], expect.anything());
  });

  it('jumps with motion reduced', () => {
    reduced = true;
    expect(pan(box(0, 300, 200, 100))).toHaveBeenCalledWith([-16, 0], { animate: false, duration: 0.25 });
  });
});
