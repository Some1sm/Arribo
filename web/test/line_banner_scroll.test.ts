/** The room kept for a banner on a desktop goes away as the banner scrolls off. */
import { afterEach, expect, it, vi } from 'vitest';
import { watchMetrics } from '../src/pages/home/line/layout/metrics';

afterEach(() => {
  document.body.className = '';
  document.body.removeAttribute('style');
  document.body.innerHTML = '';
});

it('follows the banner while the page scrolls', () => {
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query.includes('min-width'), addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal('requestAnimationFrame', (run: () => void) => { run(); return 0; });
  document.body.className = 'is-active-line-view';
  document.body.innerHTML = '<header class="app-header"></header><div id="route-disruption-banner"></div>';
  const box = (selector: string, top: () => number, height: number) => {
    document.querySelector(selector)!.getBoundingClientRect = () => ({ top: top(), bottom: top() + height, height }) as DOMRect;
  };
  let scrolled = 0;
  box('.app-header', () => 0, 56);
  box('#route-disruption-banner', () => 68 - scrolled, 60);
  const stop = watchMetrics(() => {});
  const offsetAt = (y: number) => {
    scrolled = y;
    window.dispatchEvent(new Event('scroll'));
    return document.body.style.getPropertyValue('--line-banner-offset');
  };
  expect(offsetAt(0)).toBe('72px');
  expect(offsetAt(30)).toBe('42px');
  expect(offsetAt(400)).toBe('0px');
  expect(offsetAt(0)).toBe('72px');
  stop();
});
