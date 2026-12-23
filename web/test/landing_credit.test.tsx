/** A phone's preview of the map credits CARTO and OpenStreetMap with links that can be reached. */
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { Landing } from '../src/pages/home/landing/Landing';
import { t } from '../src/shared/i18n/runtime';
import { hangingFetch } from './helpers';
import { $, $$, fakeTimers, mount, prepare, unmountAll, useCatalog } from './home_landing_helpers';

beforeEach(async () => {
  await prepare();
  useCatalog();
  vi.stubGlobal('fetch', hangingFetch().fetch);
  fakeTimers();
});
afterEach(() => {
  unmountAll();
  vi.useRealTimers();
});

it('writes the credit in the gap over the map, not hidden from screen readers', () => {
  mount(() => <Landing active={false} />);
  expect($$<HTMLAnchorElement>('.landing-map-credit a').map((a) => a.href))
    .toEqual(['https://carto.com/', 'https://www.openstreetmap.org/copyright']);
  expect($('.landing-map-credit')!.closest('[aria-hidden="true"]')).toBeNull();
});

it('names the map for whoever reaches it with the keyboard', () => {
  mount(() => <Landing active={false} />);
  expect($('#network-map-container')!.getAttribute('aria-label')).toBe(t('map.canvasAria'));
  expect($('#network-map-container')!.getAttribute('role')).toBe('group');
});
