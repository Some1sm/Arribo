import { afterEach, describe, expect, it, vi } from 'vitest';
import { boot, BOOT_LINE_CLASS, namesLine, toOwnLanguage, type BootFiles } from '../src/boot/boot';
import { TARGETS_KEY } from '../src/shared/address';
import { LANG_STORAGE_KEY } from '../src/shared/preferences';
import { parseAddress } from '../src/pages/home/state/route';

const files: BootFiles = {
  locales: { en: { common: '/assets/en-c.js', main: '/assets/en-m.js', plan: '/assets/en-p.js' }, es: { common: '/assets/es-c.js' } },
  views: { index: ['/assets/network.js'], line: ['/assets/line.js', '/assets/line.css'], plan: ['/assets/itinerary.js'] },
  maps: { line: ['/assets/linemap.js'] },
};
const root = document.documentElement;
// jsdom does not mirror `as` into its attribute.
const links = () => [...document.head.querySelectorAll('link')].map((l) => `${l.rel}${l.as ? `:${l.as}` : ''} ${l.getAttribute('href')}`);

afterEach(() => {
  document.head.replaceChildren();
  root.classList.remove(BOOT_LINE_CLASS);
  history.replaceState(null, '', '/');
});

describe('the script before the first paint', () => {
  it('sets the theme and fetches the strings of this page only', () => {
    boot(files, 'plan', ['common', 'plan'], 'light', 'en');
    expect(root.getAttribute('data-theme')).toBe('light');
    expect(links()).toEqual(['modulepreload /assets/en-c.js', 'modulepreload /assets/en-p.js', 'modulepreload /assets/itinerary.js']);
  });

  it('needs no strings in Catalan and survives a page it does not know', () => {
    boot(files, 'sobre', ['common', 'static'], 'dark', 'ca');
    expect(links()).toEqual([]);
  });

  it('the landing page: its map and the catalogue', () => {
    boot(files, 'index', ['common', 'main'], 'dark', 'ca');
    expect(links()).toEqual(['modulepreload /assets/network.js', 'preload:fetch /api/lines']);
    expect(root.classList.contains(BOOT_LINE_CLASS)).toBe(false);
  });

  it("a line's address: the line view instead, with the landing page hidden", () => {
    history.replaceState(null, '', '/#l3');
    boot(files, 'index', ['common'], 'dark', 'ca');
    expect(links()).toEqual([
      'preload:fetch /api/line/3/target-eta?direction=1', 'preload:fetch /api/line/3?direction=1',
      'modulepreload /assets/line.js', 'preload:style /assets/line.css', 'modulepreload /assets/linemap.js',
    ]);
    expect(root.classList.contains(BOOT_LINE_CLASS)).toBe(true);
  });

  it("another operator's line needs the catalogue too, and a vague address only that", () => {
    history.replaceState(null, '', '/#lfgc:L6?dir=0');
    boot(files, 'index', [], 'dark', 'ca');
    expect(links().filter((l) => l.includes('/api/'))).toEqual(['preload:fetch /api/line/fgc%3AL6?direction=0', 'preload:fetch /api/lines']);
    document.head.replaceChildren();
    history.replaceState(null, '', '/#lc10');
    boot(files, 'index', [], 'dark', 'ca');
    expect(links().filter((l) => l.includes('/api/'))).toEqual(['preload:fetch /api/lines']);
  });

  it.each([
    ['#l3', '{}'], ['#l5?dir=0', '{}'], ['#l3', '{"3_1":"1023"}'], ['#l3?direction=0&stop=12', '{"3_1":"1023"}'], ['#l3', 'broken'], ['#l3', 'null'],
  ])('fetches ahead just what the line asks: %s with %s', async (hash, saved) => {
    vi.resetModules(); // a first visit: no direction kept from the line before
    const { leaveLine, showLine, startLine } = await import('../src/pages/home/state/line');
    const { followAddress } = await import('../src/pages/home/state/route');
    localStorage.setItem(TARGETS_KEY, saved);
    history.replaceState(null, '', `/${hash}`);
    boot(files, 'index', [], 'dark', 'ca');
    const ahead = links().filter((l) => l.includes('/api/')).map((l) => l.replace('preload:fetch ', ''));
    const fetch = vi.fn((_url: string) => new Promise<Response>(() => {}));
    vi.stubGlobal('fetch', fetch);
    const stop = startLine();
    expect(followAddress(false)).toBe(true);
    showLine();
    expect(fetch.mock.calls.map(([url]) => url)).toEqual(ahead);
    leaveLine();
    stop();
    localStorage.removeItem(TARGETS_KEY);
  });

  it.each([
    ['', ''], ['#', ''], ['#home', ''], ['#Inici', ''], ['#l3', ''], ['#lfgc:L6', ''], ['#3?dir=1', ''], ['#l3&bus=7', ''],
    ['', '?line=3'], ['', '?linia=L3&dir=0'], ['', '?line='], ['', '?q=hospital'], ['#home', '?line=3'],
  ])('agrees with the router: %s %s', (hash, search) => {
    expect(namesLine(hash, search)).toBe(parseAddress(hash, search).line !== null);
  });
});

describe('a page of the server in another language', () => {
  const place = (pathname: string) => ({ pathname, search: '?dir=2', hash: '', replace: vi.fn() });

  it('goes to the one the visitor chose, and stays where there is no choice', () => {
    localStorage.removeItem(LANG_STORAGE_KEY);
    const shared = place('/en/stop/mataro/estacio');
    expect(toOwnLanguage(shared)).toBe(false);
    localStorage.setItem(LANG_STORAGE_KEY, 'es');
    expect(toOwnLanguage(shared)).toBe(true);
    expect(shared.replace).toHaveBeenCalledWith('/es/parada/mataro/estacio?dir=2');
    expect(toOwnLanguage(place('/es/linea/moventis/c-10'))).toBe(false);
    expect(toOwnLanguage(place('/plan'))).toBe(false);
  });
});
