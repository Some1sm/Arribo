import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { NetworkMap, NetworkMapHandlers } from '../src/map/types';
import { NetworkMapSection, scrollToLandingTop } from '../src/pages/home/landing/NetworkMapSection';
import { badgeTexts } from '../src/pages/home/landing/network/badge';
import { filterOptions, matchingLines } from '../src/pages/home/landing/network/filterCatalog';
import { readFilter, saveFilter } from '../src/pages/home/landing/network/filterStore';
import { shareBus } from '../src/pages/home/landing/network/share';
import { buildCatalog } from '../src/pages/home/state/catalog';
import { setLandingFilter } from '../src/pages/home/state/landing';
import { goHome, openLine, route } from '../src/pages/home/state/route';
import { ModalFocusManager } from '../src/shared/a11y/modal';
import { mainNs } from '../src/shared/i18n/ns/main';
import { commonNs } from '../src/shared/i18n/ns/common';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { initSettings, setTheme } from '../src/shared/settings';
import { cookies } from '../src/shared/storage';
import { until } from './helpers';

const fake = vi.hoisted(() => ({ map: null as unknown as NetworkMap, handlers: null as unknown as NetworkMapHandlers, created: 0 }));

vi.mock('../src/map/networkMap', () => ({
  createNetworkMap: (_element: HTMLElement, options: { handlers: NetworkMapHandlers }) => {
    fake.handlers = options.handlers;
    fake.created++;
    return fake.map;
  },
}));

const methods = ['setCatalog', 'setLineFilter', 'setUserFilter', 'setAllBusRoutes', 'applySnapshot', 'fit', 'zoomAt', 'resetView', 'releaseVehicle', 'setTheme', 'setWheelZoom', 'refreshSize', 'pause', 'resume', 'destroy'] as const;
const spies = () => fake.map as unknown as Record<(typeof methods)[number], ReturnType<typeof vi.fn>>;

let dispose: (() => void) | undefined;
let scrollY = 0;
const $ = <T extends HTMLElement = HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
const body = () => document.body.classList;
const tick = async (ms = 0) => {
  await new Promise((r) => setTimeout(r, ms));
  flush();
};
const scroll = (y: number) => {
  scrollY = y;
  window.dispatchEvent(new Event('scroll'));
  flush();
};

async function open() {
  dispose = render(() => (
    <>
      <div id="view-landing">
        <div class="landing-hero-card"><input id="landing-hero-search-input" /></div>
        <NetworkMapSection active />
        <div id="landing-discovery-sheet"><button id="btn-landing-expand-map">map</button></div>
      </div>
    </>
  ), document.getElementById('root')!);
  await until(() => fake.created > 0 && spies().resume.mock.calls.length > 0);
  flush();
}

beforeEach(async () => {
  localStorage.clear();
  cookies.remove('arribo_netmap_filter');
  document.body.innerHTML = '<div id="root"></div>';
  document.body.className = 'is-landing-view';
  scrollY = 0;
  Object.defineProperty(window, 'scrollY', { configurable: true, get: () => scrollY });
  vi.stubGlobal('scrollTo', vi.fn(({ top, behavior }: ScrollToOptions) => { if (behavior !== 'smooth') scrollY = top!; }));
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: false, media: query, addEventListener() {}, removeEventListener() {} }));
  // jsdom lays nothing out: without a box nothing counts as focusable.
  vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
  fake.created = 0;
  fake.map = Object.fromEntries(methods.map((name) => [name, vi.fn()])) as unknown as NetworkMap;
  initSettings();
  await initI18n([commonNs, mainNs]);
  await setLang('ca');
  goHome();
  flush();
});
afterEach(() => {
  setLandingFilter('all');
  dispose?.();
  dispose = undefined;
});

describe('landing map section', () => {
  it('loads the map once, hands it the saved filter and cleans up', async () => {
    cookies.set('arribo_netmap_filter', JSON.stringify({ hm: ['tram'], ho: [], ol: [] }));
    await open();
    expect(fake.created).toBe(1);
    expect(spies().setUserFilter).toHaveBeenCalledWith({ modes: ['tram'], operators: [], lines: [] });
    expect(spies().setCatalog).toHaveBeenCalled();
    expect(spies().setWheelZoom).toHaveBeenLastCalledWith(false);
    dispose!();
    dispose = undefined;
    expect(spies().destroy).toHaveBeenCalledTimes(1);
  });

  it('pauses while the tab is hidden and follows theme and tabs', async () => {
    await open();
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    document.dispatchEvent(new Event('visibilitychange'));
    await tick();
    expect(spies().pause).toHaveBeenCalled();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    document.dispatchEvent(new Event('visibilitychange'));
    await tick();
    expect(spies().resume.mock.calls.length).toBeGreaterThan(1);
    expect(spies().fit).not.toHaveBeenCalled();
    setTheme('light');
    setLandingFilter('L3');
    await tick();
    expect(spies().setTheme).toHaveBeenLastCalledWith('light');
    expect(spies().setLineFilter).toHaveBeenLastCalledWith('L3');
    expect(spies().fit).toHaveBeenCalledTimes(1);
  });

  it('shows the counts and the legend the map reports, the legend out of reach in the background', async () => {
    await open();
    expect($('#network-map-fleet-badge').textContent).toBe('—');
    fake.handlers.onCounts({ live: 1200, estimated: 3, trains: 80, staleTrains: 2, trainsInView: true, scope: '' });
    fake.handlers.onLegend([{ color: 'red', text: '<b>L1</b>' }]);
    flush();
    expect($('#network-map-fleet-full').textContent).toBe('1.203 autobusos · 1.200 GPS · 3 estimats · 80 trens a la vista (2 sense actualitzar)');
    expect($('#network-map-fleet-compact').textContent).toBe('1.203 autobusos');
    expect($('#network-map-fleet-pill').hasAttribute('aria-label')).toBe(false);
    expect($('.network-map-legend-item').textContent).toBe('<b>L1</b>');
    expect($('#network-map-legend').getAttribute('aria-hidden')).toBe('true');
    expect($('#network-map-legend').inert).toBe(true);
    await setLang('en');
    flush();
    expect($('#network-map-fleet-full').textContent).toContain('1,203');
  });

  it('shows a pressed vehicle in a dialog that follows it, and opens its line', async () => {
    await open();
    const card = (text: string) => ({ html: () => `<div class="map-popup-card">${text}<button data-open-rail-line="sagales:710">x</button></div>` });
    fake.handlers.onVehicle(card('4 min'));
    await tick();
    const dialog = $('#network-vehicle-backdrop');
    expect(dialog.classList.contains('active')).toBe(true);
    fake.handlers.onVehicle(card('5 min'));
    await tick();
    expect($('#network-vehicle-body').textContent).toContain('5 min');
    $('#network-vehicle-close-btn').click();
    await tick();
    expect(dialog.classList.contains('active')).toBe(false);
    expect(spies().releaseVehicle).toHaveBeenCalled();
    fake.handlers.onVehicle(card('6 min'));
    await tick();
    $('#network-vehicle-body [data-open-rail-line]').click();
    await tick();
    expect(dialog.classList.contains('active')).toBe(false);
    expect(route().line).toBe('sagales:710');
  });

  it('expands the counter pill on a phone', async () => {
    await open();
    $('#network-map-fleet-pill').click();
    flush();
    expect($('#network-map-fleet-pill').getAttribute('aria-expanded')).toBe('true');
    expect($('#network-map-fleet-pill').classList.contains('is-expanded')).toBe(true);
  });

  it('toggles the bus routes and explains them', async () => {
    await open();
    $('#network-map-bus-routes-toggle').click();
    flush();
    expect(spies().setAllBusRoutes).toHaveBeenLastCalledWith(true);
    expect($('#network-map-bus-routes-toggle').getAttribute('aria-pressed')).toBe('true');
    expect($('#network-map-bus-routes-toggle').textContent).toBe('Amaga rutes de bus');
    $('#network-map-bus-routes-help').click();
    expect($('#network-map-bus-routes-tooltip').hidden).toBe(false);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    expect($('#network-map-bus-routes-tooltip').hidden).toBe(true);
  });

  it('opens a line the map asks for, and offers the first view after a wheel zoom', async () => {
    await open();
    expect($('#network-map-reset-view').hidden).toBe(true);
    $('#network-map-container').dispatchEvent(new WheelEvent('wheel', { deltaY: -100, bubbles: true, cancelable: true }));
    expect(spies().zoomAt).toHaveBeenCalledWith(expect.any(WheelEvent), 1);
    fake.handlers.onZoomedIn(true);
    flush();
    $('#network-map-reset-view').click();
    flush();
    expect(spies().resetView).toHaveBeenCalled();
    expect($('#network-map-reset-view').hidden).toBe(true);
    fake.handlers.openRailLine('fgc:R5');
    await tick();
    expect(window.location.hash).toBe('#lfgc:R5');
  });
});

describe('landing map window', () => {
  it('leaves the page scroll alone when the wheel goes down, or the page is scrolled', async () => {
    await open();
    const down = new WheelEvent('wheel', { deltaY: 100, bubbles: true, cancelable: true });
    $('#network-map-container').dispatchEvent(down);
    scrollY = 10;
    const scrolled = new WheelEvent('wheel', { deltaY: -100, bubbles: true, cancelable: true });
    $('#network-map-container').dispatchEvent(scrolled);
    expect(down.defaultPrevented).toBe(false);
    expect(scrolled.defaultPrevented).toBe(false);
    expect(spies().zoomAt).not.toHaveBeenCalled();
  });

  it('folds the map past 40 px and unfolds it on a pull or a wheel up at the top', async () => {
    await open();
    scroll(40);
    expect(body().contains('is-map-collapsed')).toBe(false);
    scroll(41);
    expect(body().contains('is-map-collapsed')).toBe(true);
    expect($('#network-map-container').inert).toBe(true);
    expect($('#network-map-container').getAttribute('aria-hidden')).toBe('true');
    scroll(0);
    window.dispatchEvent(new WheelEvent('wheel', { deltaY: -50 }));
    expect(body().contains('is-map-collapsed')).toBe(false);
    expect($('#network-map-container').hasAttribute('aria-hidden')).toBe(false);

    scroll(100);
    scroll(0);
    const touch = (type: string, clientY: number) => window.dispatchEvent(Object.assign(new Event(type), { touches: [{ clientY }] }));
    touch('touchstart', 100);
    touch('touchmove', 120);
    expect(body().contains('is-map-collapsed')).toBe(true);
    touch('touchmove', 140);
    expect(body().contains('is-map-collapsed')).toBe(false);
  });

  it('does not unfold while a dialog is open', async () => {
    await open();
    scroll(100);
    scroll(0);
    vi.spyOn(ModalFocusManager, 'isOpen').mockReturnValue(true);
    window.dispatchEvent(new WheelEvent('wheel', { deltaY: -50 }));
    expect(body().contains('is-map-collapsed')).toBe(true);
  });

  it('stays unfolded during the smooth scroll to the top, unless the visitor scrolls down again', async () => {
    await open();
    scroll(1800);
    scrollToLandingTop();
    expect(window.scrollTo).toHaveBeenLastCalledWith({ top: 0, behavior: 'smooth' });
    scroll(900);
    expect(body().contains('is-map-collapsed')).toBe(false);
    scroll(950);
    expect(body().contains('is-map-collapsed')).toBe(true);
  });

  it('the sheet button shows the map and takes the focus to it', async () => {
    await open();
    scroll(300);
    $('#btn-landing-expand-map').focus();
    $('#btn-landing-expand-map').click();
    expect(body().contains('is-map-collapsed')).toBe(false);
    expect(window.scrollTo).toHaveBeenCalled();
    expect(document.activeElement).toBe($('#network-map-fullscreen'));
  });

  it('goes full screen with the page behind inert, and Escape leaves', async () => {
    await open();
    $('#landing-hero-search-input').focus();
    $('#network-map-fullscreen').click();
    flush();
    expect(body().contains('is-map-explore')).toBe(true);
    expect($('#network-map-fullscreen').getAttribute('aria-pressed')).toBe('true');
    expect($('#network-map-fullscreen').title).toBe('Surt de la pantalla completa');
    expect($('#landing-discovery-sheet').inert).toBe(true);
    expect(document.activeElement).toBe($('#network-map-fullscreen'));
    expect($('#network-map-legend').getAttribute('aria-hidden')).toBe('false');
    expect(spies().setWheelZoom).toHaveBeenLastCalledWith(true);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    flush();
    expect(body().contains('is-map-explore')).toBe(false);
    expect($('#landing-discovery-sheet').inert).toBe(false);
    expect($('#network-map-fullscreen').getAttribute('aria-pressed')).toBe('false');
  });

  it('leaves nothing behind when a line opens, and scrolls up on the way home', async () => {
    await open();
    $('#network-map-fullscreen').click();
    $('#network-map-filter-btn').click();
    await tick();
    vi.mocked(window.scrollTo).mockClear();
    openLine('1');
    await tick();
    expect(body().contains('is-map-explore')).toBe(false);
    expect($('#landing-discovery-sheet').inert).toBe(false);
    expect($('#network-map-filter-menu').hidden).toBe(true);
    goHome();
    await tick();
    expect(window.scrollTo).toHaveBeenCalledTimes(1);
  });
});

describe('map filters', () => {
  const dialog = async () => {
    await open();
    $('#network-map-filter-btn').click();
    await tick(50);
  };

  it('is a modal dialog that keeps its choices in a cookie', async () => {
    await dialog();
    expect($('#network-map-filter-menu').hidden).toBe(false);
    expect($('#network-map-filter-btn').getAttribute('aria-expanded')).toBe('true');
    expect(body().contains('network-map-filter-open')).toBe(true);
    expect(document.activeElement).toBe($('#network-map-filter-search'));
    const tram = $<HTMLInputElement>('input[data-filter-val="tram"]');
    tram.click();
    flush();
    expect(spies().setUserFilter).toHaveBeenLastCalledWith({ modes: ['tram'], operators: [], lines: [] });
    expect(cookies.get('arribo_netmap_filter')).toBe('{"hm":["tram"],"ho":[],"ol":[]}');
    expect($('#network-map-filter-count').textContent).toBe('1');
    expect($('#network-map-filter-btn').classList.contains('active')).toBe(true);
    $('#network-map-filter-reset').click();
    flush();
    expect(cookies.get('arribo_netmap_filter')).toBeNull();
    expect($<HTMLInputElement>('input[data-filter-val="tram"]').checked).toBe(true);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    await tick();
    expect($('#network-map-filter-menu').hidden).toBe(true);
    expect(body().contains('network-map-filter-open')).toBe(false);
    expect(document.activeElement).toBe($('#network-map-filter-btn'));
  });

  it('searches after a pause and hides what does not match', async () => {
    await dialog();
    const search = $<HTMLInputElement>('#network-map-filter-search');
    search.value = 'L3';
    search.dispatchEvent(new Event('input', { bubbles: true }));
    expect($('#network-map-filter-lines-section').hidden).toBe(true);
    await tick(160);
    expect($('#network-map-filter-lines-section').hidden).toBe(false);
    expect($('#network-map-filter-modes-section').hidden).toBe(true);
    expect($('.network-map-filter-line-code').textContent).toBe('L3');
    search.value = 'zzzz';
    search.dispatchEvent(new Event('input', { bubbles: true }));
    await tick(160);
    expect($('#network-map-filter-empty').hidden).toBe(false);
  });

  it('selects and clears every listed operator', async () => {
    await dialog();
    const all = $('#network-map-filter-ops-toggle-all');
    expect(all.textContent!.trim()).toBe('Desmarca-ho tot');
    all.click();
    flush();
    expect(readFilter().operators).toEqual(['mataro']);
    expect(all.textContent!.trim()).toBe('Seleccionar-ho tot');
    all.click();
    flush();
    expect(readFilter().operators).toEqual([]);
  });

  it('takes over the old "trains off" switch, keeps 30 lines at most and forgets an empty filter', () => {
    localStorage.setItem('arribo_network_trains', 'off');
    expect(readFilter().modes).toEqual(['rail']);
    saveFilter({ modes: [], operators: [], lines: Array.from({ length: 40 }, (_, i) => `x:${i}`) });
    expect(readFilter()).toMatchObject({ modes: [], lines: expect.any(Array) });
    expect(readFilter().lines).toHaveLength(30);
    saveFilter({ modes: [], operators: [], lines: [] });
    expect(cookies.get('arribo_netmap_filter')).toBeNull();
    expect(localStorage.getItem('arribo_network_trains')).toBeNull();
  });

  it('sorts lines by number and lists the chosen ones first', () => {
    const lines = Array.from({ length: 40 }, (_, i) => ({ id: `fgc:${i}`, code: `R${i}`, name: 'n', agencyId: 'fgc', lineRef: `fgc:R${i}` }));
    const options = filterOptions(buildCatalog(lines, []));
    expect(options.lines.slice(0, 3).map((l) => l.code)).toEqual(['R0', 'R1', 'R2']);
    expect(matchingLines(options, '', [])).toEqual([]);
    const found = matchingLines(options, 'r', ['fgc:R39']);
    expect(found).toHaveLength(30);
    expect(found[0]!.key).toBe('fgc:R39');
  });
});

describe('Escape with two things open', () => {
  it('closes the filter dialog first and leaves full screen after', async () => {
    await open();
    $('#network-map-fullscreen').click();
    $('#network-map-filter-btn').click();
    await tick(50);
    const escape = () => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    escape();
    await tick();
    expect($('#network-map-filter-menu').hidden).toBe(true);
    expect(body().contains('is-map-explore')).toBe(true);
    escape();
    expect(body().contains('is-map-explore')).toBe(false);
  });

  it('frees the page when a line opens over the filter dialog', async () => {
    await open();
    $('#network-map-filter-btn').click();
    await tick(50);
    expect(ModalFocusManager.isOpen()).toBe(true);
    openLine('1');
    await tick();
    expect(ModalFocusManager.isOpen()).toBe(false);
    expect(body().contains('network-map-filter-open')).toBe(false);
  });
});

describe('counter and share', () => {
  it('says when there is no bus', () => {
    const none = { live: 0, estimated: 0, trains: 1, staleTrains: 0, trainsInView: false, scope: 'L3' };
    expect(badgeTexts(none)).toEqual({ full: 'L3 · Ara no veiem cap bus · 1 tren', compact: 'L3 · Ara no veiem cap bus' });
    expect(badgeTexts({ ...none, busesUnknown: true }).compact).toBe('L3 · No s\'han pogut carregar els busos');
  });

  it('copies a link to the line and the bus', async () => {
    const writeText = vi.fn(async () => {});
    vi.stubGlobal('navigator', { clipboard: { writeText }, userAgent: 'x', language: 'ca' });
    shareBus('12 3', 'L4');
    await tick();
    expect(writeText).toHaveBeenCalledWith(`${location.origin}${location.pathname}#l4?bus=12%203`);
  });
});
