import { afterEach, describe, expect, it } from 'vitest';
import { boot, BOOT_LINE_CLASS, namesLine, type BootFiles } from '../src/boot/boot';
import { parseAddress } from '../src/pages/home/state/route';

const files: BootFiles = {
  locales: { en: { common: '/assets/en-c.js', main: '/assets/en-m.js', plan: '/assets/en-p.js' }, es: { common: '/assets/es-c.js' } },
  views: { index: ['/assets/network.js'], line: ['/assets/line.js', '/assets/line.css'], plan: ['/assets/itinerary.js'] },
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
    expect(links()).toEqual(['modulepreload /assets/line.js', 'preload:style /assets/line.css', 'preload:fetch /api/lines']);
    expect(root.classList.contains(BOOT_LINE_CLASS)).toBe(true);
  });

  it.each([
    ['', ''], ['#', ''], ['#home', ''], ['#Inici', ''], ['#l3', ''], ['#lfgc:L6', ''], ['#3?dir=1', ''], ['#l3&bus=7', ''],
    ['', '?line=3'], ['', '?linia=L3&dir=0'], ['', '?line='], ['', '?q=hospital'], ['#home', '?line=3'],
  ])('agrees with the router: %s %s', (hash, search) => {
    expect(namesLine(hash, search)).toBe(parseAddress(hash, search).line !== null);
  });
});
