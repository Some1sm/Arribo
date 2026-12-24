/** The pages as a whole: landmarks, headings, tab titles, the header's settings and the HTML they start from. */
import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { render, type JSX } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as fonts from '../src/pages/fonts/Page';
import * as home from '../src/pages/home/Page';
import * as sobre from '../src/pages/sobre/Page';
import { goHome, openLine } from '../src/pages/home/state/route';
import { clearSharedCache } from '../src/shared/api/client';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { initSettings } from '../src/shared/settings';
import { reply } from './helpers';
import { stubCanvas } from './mapStubs';
import { $, $$, fakeTimers, pass, prepare, useCatalog, LINES } from './home_landing_helpers';

const homeMaps = vi.hoisted(() => ({ made: 0 }));
vi.mock('../src/map/networkMap', () => ({
  createNetworkMap: () => {
    homeMaps.made++;
    return new Proxy({}, { get: (_, key) => (key === 'then' ? undefined : () => {}) });
  },
}));

let dispose: (() => void) | undefined;

async function open(page: { namespaces: typeof home.namespaces; default: () => JSX.Element }) {
  initSettings();
  await initI18n(page.namespaces);
  dispose = render(() => <page.default />, document.body);
  await pass(10);
}

beforeEach(async () => {
  await prepare();
  clearSharedCache();
  useCatalog();
  // Opening a line draws its map.
  stubCanvas();
  window.scrollTo = vi.fn() as typeof window.scrollTo;
  vi.stubGlobal('fetch', vi.fn(async () => reply({}, 404)));
  vi.stubGlobal('matchMedia', (media: string) => ({ matches: false, media, addEventListener() {}, removeEventListener() {} }));
  fakeTimers();
});
afterEach(() => {
  goHome();
  flush();
  dispose?.();
  dispose = undefined;
  vi.useRealTimers();
});

/** Headings of the page itself: a dialog starts its own outline. */
const levels = () => $$('h1, h2, h3, h4, h5, h6')
  .filter((h) => !h.closest('.modal-backdrop, [role="dialog"], .u-hidden, [hidden]'))
  .map((h) => Number(h.tagName[1]));

describe.each([['home', home], ['sources', fonts], ['about', sobre]] as const)('%s page', (_, page) => {
  it('has one named navigation, without the settings buttons, and headings in order', async () => {
    await open(page);
    const navs = $$('nav.header-nav');
    expect(navs).toHaveLength(1);
    expect(navs[0]!.getAttribute('aria-label')).toBeTruthy();
    expect(navs[0]!.querySelectorAll('a').length).toBeGreaterThanOrEqual(2);
    expect(navs[0]!.querySelector('[data-motion-toggle], .btn-theme-toggle, [data-nerd-toggle]')).toBeNull();
    for (const link of $$('a.btn-header-nav')) expect(link.classList.contains('u-link-plain')).toBe(true);
    const found = levels();
    expect(found[0]).toBe(1);
    expect(found.filter((level) => level === 1)).toHaveLength(1);
    found.slice(1).forEach((level, i) => expect(level - found[i]!, `headings ${found.join(' ')}`).toBeLessThanOrEqual(1));
  });

  it('keeps every setting in a closed dialog behind the gear', async () => {
    await open(page);
    const gear = $('#header-settings-wrap > #btn-header-settings');
    expect(['aria-haspopup', 'aria-expanded', 'aria-controls'].map((name) => gear.getAttribute(name))).toEqual(['dialog', 'false', 'header-settings-menu']);
    const menu = $('#header-settings-menu');
    expect(menu.getAttribute('role')).toBe('dialog');
    expect(menu.hidden).toBe(true);
    expect(gear.compareDocumentPosition(menu) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    for (const control of ['.btn-theme-toggle', '[data-motion-toggle]', '[data-nerd-toggle]', 'select[data-lang-picker]']) {
      expect(menu.querySelector(control), control).not.toBeNull();
    }
    expect(menu.querySelector('[data-nerd-toggle]')!.getAttribute('aria-pressed')).toBe('false');
  });
});

describe('the map of the home page', () => {
  it.each([['', 1], ['#l3', 0]])('is made at once on the home page only (%s)', async (hash, made) => {
    window.history.replaceState(null, '', `/${hash}`);
    homeMaps.made = 0;
    await open(home);
    await pass(200);
    expect(homeMaps.made).toBe(made);
    goHome();
    await pass(200);
    expect(homeMaps.made).toBe(1);
  });
});

describe('the tab title', () => {
  it('says trains once another kind of transport is there, names the open line and follows the language', async () => {
    useCatalog(LINES.slice(0, 8), [{ id: 'mataro', name: 'Mataró Bus', mode: 'bus' }]);
    await open(home);
    const buses = document.title;
    expect(buses).toBeTruthy();
    useCatalog();
    await pass();
    const all = document.title;
    expect(all).not.toBe(buses);
    openLine('3');
    await pass(10);
    expect(document.title).toContain('Línia 3');
    goHome();
    await pass(10);
    expect(document.title).toBe(all);
    await setLang('en');
    flush();
    expect(document.title).not.toBe(all);
  });

  it('does not repeat a code the name already starts with', () => {
    expect(home.lineTitle({ code: 'L1', name: 'L1 - Centre' }, '1')).toBe('L1 - Centre');
    expect(home.lineTitle({ code: 'L1', name: 'l1' }, '1')).toBe('L1');
    expect(home.lineTitle({ code: 'R5', name: 'Manresa' }, 'fgc:R5')).toBe('R5 — Manresa');
    expect(home.lineTitle(null, 'fgc:R9')).toBe('fgc:R9');
  });
});

describe('saved settings', () => {
  it('come back when a page starts', async () => {
    localStorage.setItem('arribo_nerd_mode', 'on');
    localStorage.setItem('arribo_motion', 'reduced');
    await open(sobre);
    expect(document.documentElement.getAttribute('data-nerd-mode')).toBe('on');
    expect(document.documentElement.getAttribute('data-motion')).toBe('reduced');
    expect($('[data-nerd-toggle]').getAttribute('aria-pressed')).toBe('true');
    expect($('[data-motion-toggle]').getAttribute('aria-pressed')).toBe('true');
  });

  it('start from the defaults where storage is refused', async () => {
    const refuse = () => { throw new DOMException('denied', 'SecurityError'); };
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(refuse);
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(refuse);
    await open(sobre);
    expect(document.documentElement.hasAttribute('data-nerd-mode')).toBe(false);
    $('[data-nerd-toggle]').click();
    flush();
    expect(document.documentElement.getAttribute('data-nerd-mode')).toBe('on');
  });
});

describe('the HTML each page starts from', () => {
  const root = resolve(import.meta.dirname, '..');
  it.each(readdirSync(root).filter((name) => name.endsWith('.html')))('%s has one title, no inline code and the side-view bus', (name) => {
    const source = readFileSync(resolve(root, name), 'utf8');
    const page = new DOMParser().parseFromString(source, 'text/html');
    expect(page.querySelectorAll('title')).toHaveLength(1);
    expect(page.querySelector('title')!.textContent).toContain('Arribo!');
    for (const script of page.querySelectorAll('script')) expect(script.getAttribute('src')).toBeTruthy();
    expect([...page.querySelectorAll('*')].flatMap((el) => el.getAttributeNames()).filter((a) => a.startsWith('on'))).toEqual([]);
    // For browsers and search engines that do not take the SVG one.
    expect(page.querySelector('link[rel="icon"]:not([href^="data:"])')!.getAttribute('href')).toBe('/favicon.ico');
    // Two wheels on one axle line: the bus seen from the side.
    const icon = decodeURIComponent(page.querySelector('link[rel="icon"][href^="data:image/svg"]')!.getAttribute('href')!).replaceAll("'", '"');
    expect([...icon.matchAll(/<circle cx="(\d+)" cy="([\d.]+)"/g)].map((m) => m[2])).toEqual(['17.5', '17.5']);
  });
});
