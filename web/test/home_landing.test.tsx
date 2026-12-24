/**
 * The landing page. Ported from the old suites landing_filter_controls, landing_search_perf,
 * line_picker_perf and the landing parts of native_button_cards and a11y_structure.
 */
import { createSignal, flush } from 'solid-js';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { FilterChips } from '../src/pages/home/landing/FilterChips';
import { createFavArrivals } from '../src/pages/home/landing/favArrivals';
import { Favorites } from '../src/pages/home/landing/Favorites';
import { Hero } from '../src/pages/home/landing/Hero';
import { LineList } from '../src/pages/home/landing/LineList';
import { LinePicker, loadPicker } from '../src/pages/home/landing/LinePicker';
import { foldSearchText, lineMatcher } from '../src/pages/home/landing/lineSearch';
import { clearLandingSearch } from '../src/pages/home/landing/searchState';
import { catalogLine } from '../src/pages/home/state/catalog';
import { closeLinePicker, openLinePicker } from '../src/pages/home/state/dialogs';
import { startFleet } from '../src/pages/home/state/fleet';
import { favorites, toggleFavoriteLine, toggleFavoriteStop } from '../src/pages/home/state/favorites';
import { landingFilter, landingFilterNow, setLandingFilter } from '../src/pages/home/state/landing';
import { goHome, activeLine as routeNowSignal, routeNow } from '../src/pages/home/state/route';
import { pagePath } from '../src/shared/address';
import { lang, setLang, t } from '../src/shared/i18n/runtime';
import { hangingFetch, reply } from './helpers';
import { $, $$, click, fakeTimers, LINES, mount, pass, prepare, type, unmountAll, useCatalog } from './home_landing_helpers';

// Its code is there: what is tested is the list, not the wait for it.
beforeAll(async () => { await loadPicker(); });
beforeEach(async () => {
  await prepare();
  useCatalog();
  window.scrollTo = vi.fn() as typeof window.scrollTo;
  fakeTimers();
});
afterEach(() => {
  setLandingFilter('all');
  clearLandingSearch();
  closeLinePicker();
  for (const s of [...favorites.stops()]) toggleFavoriteStop(s.id);
  for (const l of [...favorites.lines()]) toggleFavoriteLine(l.id);
  goHome();
  flush();
  unmountAll();
  vi.useRealTimers();
});

function chips() {
  const [open, setOpen] = createSignal(false);
  mount(() => (
    <section class={['landing-hero-card', { 'is-op-expanded': open() }]}>
      <FilterChips open={open()} onOpen={setOpen} />
    </section>
  ));
}
const toggle = () => $('[data-op-row-toggle]');
const linePills = () => $$('.landing-op-subdock-pills .pill[data-filter]');
const more = () => $('[data-op-lines-toggle]');
const filterInput = () => $<HTMLInputElement>('[data-op-line-filter]');

describe('filter chips', () => {
  it('offers the row toggle only above six chips and follows it on the dock and the hero', () => {
    useCatalog(LINES.slice(0, 8), [{ id: 'mataro', name: 'Mataró Bus' }]);
    chips();
    expect(toggle()).toBeNull();
    useCatalog();
    expect($$('.landing-op-row [data-filter]').length).toBeGreaterThan(6);
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
    click(toggle());
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    expect($('#landing-filter-tabs').classList.contains('is-op-expanded')).toBe(true);
    expect($('.landing-hero-card').classList.contains('is-op-expanded')).toBe(true);
    click(toggle());
    expect($('#landing-filter-tabs').classList.contains('is-op-expanded')).toBe(false);
  });

  it('closes the expanded row on an outside press, Escape and a choice', () => {
    chips();
    click(toggle());
    click(document.body);
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
    click(toggle());
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    flush();
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(toggle());
    click(toggle());
    click($('.landing-op-row [data-filter="op:fgc"]'));
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
    expect(landingFilter()).toBe('op:fgc');
    expect($('[data-filter="op:fgc"]').getAttribute('aria-pressed')).toBe('true');
  });

  it('caps an operator at 24 lines, expands, searches and keeps that for the same operator', () => {
    chips();
    click($('[data-filter="op:fgc"]'));
    expect(linePills()).toHaveLength(24);
    expect(more().textContent).toBe(t('filter.showAllLines', { n: 6 }));
    click(more());
    expect(linePills()).toHaveLength(30);
    expect(more().textContent).toBe(t('filter.showFewerLines'));

    type(filterInput(), 's3');
    expect(linePills().map((p) => p.textContent)).toEqual(['S3', 'S30']);
    expect(more()).toBeNull();
    type(filterInput(), 'terrassa');
    expect(linePills().map((p) => p.textContent)).toEqual(['S30']);
    // A line of the same operator: the search and the expansion stay.
    click(linePills()[0]!);
    expect(filterInput().value).toBe('terrassa');
    expect(landingFilter()).toBe('fgc:S30');
    type(filterInput(), '');
    expect(linePills()).toHaveLength(30);

    type(filterInput(), 'zzzz');
    expect($('.landing-op-empty').textContent).toBe(t('filter.noMatchingLines'));
    // Another operator: both are forgotten.
    click($('[data-filter="all"]'));
    click($('[data-filter="op:fgc"]'));
    expect(filterInput().value).toBe('');
    expect(linePills()).toHaveLength(24);
  });

  it('puts the chosen line first when it is past the cap', () => {
    chips();
    click($('[data-filter="op:fgc"]'));
    setLandingFilter('fgc:S29');
    flush();
    expect(linePills()).toHaveLength(24);
    expect(linePills()[0]!.getAttribute('data-filter')).toBe('fgc:S29');
    expect(linePills()[0]!.classList.contains('is-active')).toBe(true);
  });

  it('separates the parts of a card with spaces, as before', async () => {
    mount(() => <LineList />);
    await pass();
    expect($('.landing-line-operator').textContent).toBe(`Mataró Bus • ${t('common.directionsOne', { n: 1 })}`);
  });

  it('takes the chips that do not fit out of reach, measured after layout', () => {
    let measure = () => {};
    vi.stubGlobal('ResizeObserver', class {
      constructor(callback: () => void) { measure = callback; }
      observe() {}
      disconnect() {}
    });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const index = this.parentElement ? [...this.parentElement.children].indexOf(this) : 0;
      return (this.classList.contains('landing-op-row')
        ? { width: 300, right: 300 }
        : { width: 100, right: (index + 1) * 100 }) as DOMRect;
    });
    chips();
    measure();
    const pills = $$('.landing-op-row .pill');
    expect(pills.map((p) => p.classList.contains('is-clipped')).slice(0, 5)).toEqual([false, false, false, true, true]);
    expect([pills[3]!.inert, pills[3]!.getAttribute('tabindex'), pills[3]!.getAttribute('aria-hidden')]).toEqual([true, '-1', 'true']);
    click(toggle());
    measure();
    expect(pills.some((p) => p.classList.contains('is-clipped') || p.hasAttribute('aria-hidden'))).toBe(false);
  });
});

const hero = () => $<HTMLInputElement>('#landing-hero-search-input');
const codes = () => $$('.landing-lines-grid .landing-line-badge').map((b) => b.textContent);

describe('search and the list of lines', () => {
  it('asks once for a burst of typing, narrows the list after a pause and aborts what is stale', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    mount(() => <><Hero /><LineList /></>);
    for (const value of ['r', 'ra', 'ram', 'rama', 'ramal']) {
      type(hero(), value);
      await pass(60);
    }
    expect(fetch).not.toHaveBeenCalled();
    expect(codes().length).toBeGreaterThan(8);
    await pass(180);
    expect(calls.map((c) => c.url)).toEqual(['/api/search/stops?q=ramal&streets=0']);
    expect(codes()).toHaveLength(29);

    type(hero(), 'ramal 2');
    expect(calls[0]!.signal.aborted).toBe(true);
    await pass(180);
    click($('#btn-landing-search-clear'));
    await pass();
    expect(calls[1]!.signal.aborted).toBe(true);
    expect(hero().value).toBe('');
    expect(codes().length).toBeGreaterThan(8);
  });

  it('offers towns after the stops, or first when the name is written whole, and opens their page', async () => {
    const mataro = { name: 'Mataró', comarca: 'Maresme', lines: 41, stops: 300, page: 'mataro' };
    const stop = { type: 'stop', stopId: 'm1', stopName: 'Mataró', lineId: 'renfe_rodalies:R1', lineCode: 'R1', zone: 'Rodalies' };
    vi.stubGlobal('fetch', vi.fn(async () => reply({ success: true, results: [stop], towns: [mataro] })));
    const assign = vi.fn();
    vi.stubGlobal('location', { ...window.location, assign });
    mount(() => <Hero />);
    const kinds = () => $$('.search-result-item').map((el) => el.dataset.type);
    type(hero(), 'matar');
    await pass(200);
    expect(kinds()).toEqual(['stop', 'town']);
    expect($('.town-item .search-result-zone').textContent).toBe(t('app.searchTownLines', { comarca: 'Maresme', n: 41 }));
    type(hero(), 'mataro');
    await pass(200);
    expect(kinds()).toEqual(['town', 'stop']);
    click($('.town-item'));
    expect(assign).toHaveBeenCalledWith(pagePath('town', 'mataro', lang()));
  });

  it('keeps groups at eight for one character, opens them from two and takes 40 at a time', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => reply({ success: true, results: [] })));
    const many = Array.from({ length: 105 }, (_, i) => ({ id: `x:${i}`, lineRef: `x:${i}`, code: `X${i}`, name: `Extra ${i}`, agencyId: 'x', agency: 'X', openable: true, trackable: false }));
    useCatalog(many, [{ id: 'x', name: 'X' }]);
    mount(() => <><Hero /><LineList /></>);
    await pass();
    expect(codes()).toHaveLength(8);
    const button = () => $('.btn-expand-landing-group');
    expect(button().textContent).toBe(t('landing.showMoreLines', { n: 97 }));
    type(hero(), 'x');
    await pass(120);
    expect(codes()).toHaveLength(8);
    type(hero(), 'xt');
    await pass(120);
    expect(codes()).toHaveLength(40);
    expect(button().textContent).toBe(t('landing.showMoreLines', { n: 65 }));
    click(button());
    expect(codes()).toHaveLength(80);
    type(hero(), 'nothing here');
    await pass(120);
    expect($('.empty-state-title').textContent).toBe(t('landing.noResults'));
  });

  it('follows the chip, lists found stops and opens both kinds of card', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => reply({
      success: true,
      results: [{ type: 'stop', stopId: '501', stopName: '<img src=x> Plaça', lineId: '3', lineCode: 'L3', code: '501' }],
    })));
    mount(() => <><Hero /><LineList /></>);
    await pass();
    setLandingFilter('op:mataro');
    flush();
    expect(codes()).toEqual(['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8']);
    setLandingFilter('all');
    type(hero(), 'plaça');
    await pass(200);
    const stop = $('.landing-stop-card');
    expect(stop.tagName).toBe('BUTTON');
    expect(stop.querySelector('img')).toBeNull();
    expect(stop.textContent).toContain('<img src=x> Plaça');
    type(hero(), '');
    await pass();
    // The card's own button and the star are separate controls.
    const card = $('.landing-line-card[data-line-id="3"]');
    expect(card.querySelector('.landing-line-card-main')!.tagName).toBe('BUTTON');
    click(card.querySelector('.btn-line-card-fav')!);
    expect(favorites.lines().map((l) => l.id)).toEqual(['3']);
    expect(routeNow().line).toBeNull();
    expect(card.querySelector('.btn-line-card-fav')!.getAttribute('aria-pressed')).toBe('true');
    click(card.querySelector('.landing-line-card-main')!);
    expect(routeNow().line).toBe('3');
  });

  it('suggests in the order of the answer: a name leads with its stops, a code with its lines', async () => {
    const line = { type: 'line', isLine: true, lineId: '1', lineCode: 'L1', lineName: 'Circular' };
    const found = { type: 'stop', stopId: '501', stopName: 'Plaça', lineId: '1', lineCode: 'L1' };
    let results = [found, line];
    vi.stubGlobal('fetch', vi.fn(async () => reply({ success: true, results })));
    mount(() => <Hero />);
    const order = () => $$('.search-result-item').map((n) => n.dataset.type);
    type(hero(), 'plaça');
    await pass(200);
    expect(order()).toEqual(['stop', 'line']);
    expect($('.search-results-section').textContent).toContain(t('app.searchSectionStops'));
    results = [line, found];
    type(hero(), 'L1');
    await pass(200);
    expect(order()).toEqual(['line', 'stop']);
    expect($('.search-results-section').textContent).toContain(t('app.searchSectionLines'));
  });

  it('finds lines without accents, spaces or the word "linia", folding each name once', () => {
    const line = catalogLine('fgc:S30')!;
    for (const q of ['estacio', 'ESTACIÓ', 'del nord', 'linia s30']) expect(lineMatcher(q).matches(line), q).toBe(true);
    expect(lineMatcher('s31').matches(line)).toBe(false);
    expect(foldSearchText('Plaça d’Espanya')).toBe(foldSearchText('placa d’espanya'));
    lineMatcher('a').matches(line);
    const normalize = vi.spyOn(String.prototype, 'normalize');
    for (let i = 0; i < 50; i++) lineMatcher('ramal').matches(line);
    expect(normalize.mock.calls.length).toBeLessThanOrEqual(50);
  });

  it('finds a catalogue line by reference before id or code', () => {
    useCatalog([...LINES, { id: 'gencat_bus:e1', lineRef: 'gencat_bus:e1', code: 'e2', agencyId: 'gencat_bus' }, { id: 'gencat_bus:x', lineRef: 'gencat_bus:x', code: 'e2', agencyId: 'gencat_bus' }]);
    expect(catalogLine('fgc:S1')?.code).toBe('S1');
    expect(catalogLine('l3')?.id).toBe('3');
    expect(catalogLine('gencat_bus:e2')).toBeUndefined();
  });
});

const starStops = (n: number) => { for (let i = 0; i < n; i++) toggleFavoriteStop(String(100 + i), `Parada ${i}`, ['3']); flush(); };

describe('favourites', () => {
  const answer = () => vi.fn(async (url: string) => {
    const ids = new URL(url, 'http://x').searchParams.get('stopIds')?.split(',') ?? [];
    return reply({ data: Object.fromEntries(ids.map((id) => [id, { departures: [{ lineId: '3', destination: 'Cap a <b>Hospital</b>', minutesAway: 1, isRealTime: true }] }])) });
  });

  it('asks in batches, only for new stops, and every minute while it is seen', async () => {
    const fetch = answer();
    vi.stubGlobal('fetch', fetch);
    starStops(60);
    const [active, setActive] = createSignal(true);
    mount(() => <Favorites active={active()} />);
    await pass();
    expect(fetch).toHaveBeenCalledTimes(2);
    expect($$('.landing-fav-arrival-pill')).toHaveLength(60);
    expect($('.fav-dest-text').textContent).toBe('<b>Hospital</b>');
    expect($('.landing-fav-arrivals b')).toBeNull();

    await setLang('es');
    flush();
    expect(fetch).toHaveBeenCalledTimes(2);
    toggleFavoriteStop('900', 'Nova', ['3']);
    await pass();
    expect(fetch).toHaveBeenCalledTimes(3);
    expect(fetch.mock.calls[2]![0]).toBe('/api/mataro/stops/departures?stopIds=900');
    toggleFavoriteStop('900');
    await pass();
    expect(fetch).toHaveBeenCalledTimes(3);

    await pass(60_000);
    expect(fetch).toHaveBeenCalledTimes(5);
    setActive(false);
    await pass(120_000);
    expect(fetch).toHaveBeenCalledTimes(5);
  });

  it('does not ask while the tab is hidden', async () => {
    const fetch = answer();
    vi.stubGlobal('fetch', fetch);
    starStops(1);
    const stop = startFleet();
    mount(() => <Favorites active />);
    await pass();
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    document.dispatchEvent(new Event('visibilitychange'));
    await pass(120_000);
    expect(fetch).toHaveBeenCalledTimes(1);
    hidden.mockRestore();
    document.dispatchEvent(new Event('visibilitychange'));
    await pass();
    // At once: the minutes on the screen are from before the pause.
    expect(fetch.mock.calls.filter(([url]) => String(url).includes('stopIds'))).toHaveLength(2);
    stop();
  });

  it('does not ask again when the address changes and the page stays seen', async () => {
    const fetch = answer();
    vi.stubGlobal('fetch', fetch);
    starStops(1);
    mount(() => <Favorites active={!routeNowSignal()} />);
    await pass();
    goHome();
    flush();
    await pass();
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('drops a late answer and keeps what it knew when a run is aborted', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const arrivals = createFavArrivals();
    const stops = [{ id: '101', lines: ['3'] }];
    const answer = (destination: string) => reply({ data: { 101: { departures: [{ destination }] } } });
    void arrivals.fetch(stops);
    void arrivals.fetch(stops);
    expect(calls[0]!.signal.aborted).toBe(true);
    calls[1]!.answer.resolve(answer('Fresh'));
    calls[0]!.answer.resolve(answer('Stale'));
    await pass();
    void arrivals.fetch(stops);
    arrivals.cancel();
    await pass();
    expect(arrivals.get('101')).toEqual({ status: 'ok', departures: [{ destination: 'Fresh' }] });
  });

  it('asks another operator one line at a time and says when nothing could be read', async () => {
    const fetch = vi.fn(async (_url: string) => reply({ success: false }));
    vi.stubGlobal('fetch', fetch);
    toggleFavoriteStop('fgc:PC', 'Catalunya', ['fgc:S1', 'fgc:S2']);
    flush();
    mount(() => <Favorites active />);
    await pass();
    expect(fetch.mock.calls.map((c) => c[0])).toEqual([
      '/api/line/fgc%3AS1/stop/fgc%3APC/departures?direction=both',
      '/api/line/fgc%3AS2/stop/fgc%3APC/departures?direction=both',
    ]);
    expect($('.landing-fav-arrivals').textContent).toBe(t('fav.fallback'));
  });

  it('shows starred lines and stops with a primary button and a separate remove button', async () => {
    vi.stubGlobal('fetch', answer());
    toggleFavoriteLine('3');
    starStops(1);
    mount(() => <Favorites active={false} />);
    expect($('#fav-lines-count-badge').textContent).toBe(t('landing.linesOne', { n: 1 }));
    expect($('.landing-fav-line-card .landing-line-card-main').tagName).toBe('BUTTON');
    expect($('.landing-fav-card .landing-fav-card-main').tagName).toBe('BUTTON');
    click($('.btn-fav-line-remove'));
    expect($<HTMLElement>('#landing-favorite-lines-section').hidden).toBe(true);
    click($('.landing-fav-card .btn-fav-remove'));
    expect($('#landing-favorites-section').classList.contains('u-hidden')).toBe(true);
    expect(favorites.count()).toBe(0);
  });
});

const picker = () => $<HTMLInputElement>('#line-picker-search-input');
const cards = () => $$('.line-grid-card');
const groupCards = (op: string) => $$(`.line-category-group[data-group-id="op:${op}"] .line-grid-card`);

describe('line picker', () => {
  const open = async () => {
    openLinePicker();
    await pass();
  };

  it('previews eight lines a group under the full count, and grows keeping the keyboard place', async () => {
    mount(() => <LinePicker />);
    // jsdom lays nothing out: without this nothing counts as visible.
    vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
    expect(cards()).toHaveLength(0);
    await open();
    expect(groupCards('fgc')).toHaveLength(8);
    expect($('.line-category-group[data-group-id="op:fgc"] .line-category-title').textContent).toBe('FGC (30)');
    expect(cards()[0]!.tagName).toBe('BUTTON');
    const button = $('.btn-expand-picker-group[data-group-id="op:fgc"]');
    button.focus();
    click(button);
    expect(groupCards('fgc')).toHaveLength(30);
    expect(document.activeElement).toBe(groupCards('fgc')[8]);
  });

  it('filters after a pause, at once when emptied, and starts over on each opening', async () => {
    mount(() => <LinePicker />);
    await open();
    type(picker(), 'r');
    await pass(60);
    type(picker(), 'ra');
    await pass(60);
    expect(groupCards('mataro')).toHaveLength(8);
    await pass(60);
    expect(groupCards('mataro')).toHaveLength(0);
    expect(groupCards('fgc')).toHaveLength(30);
    type(picker(), '');
    await pass();
    expect(groupCards('fgc')).toHaveLength(8);
    type(picker(), 'r');
    await pass(120);
    expect(groupCards('fgc')).toHaveLength(8);

    click($('#line-picker-filter-tabs [data-city="op:fgc"]'));
    type(picker(), '');
    await pass();
    expect(groupCards('fgc')).toHaveLength(30);
    expect(groupCards('mataro')).toHaveLength(0);
    type(picker(), 'terrassa');
    click($('#line-picker-close-btn'));
    await pass(200);
    await open();
    expect(picker().value).toBe('');
    expect(groupCards('fgc')).toHaveLength(30);
    type(picker(), 'zzzz');
    await pass(120);
    expect($('.empty-state-title').textContent).toBe(t('picker.noLines'));
  });

  it('marks the open line and opens the chosen one', async () => {
    mount(() => <LinePicker />);
    await open();
    click($('.line-grid-card[data-line-id="3"]'));
    await pass();
    expect(routeNow().line).toBe('3');
    await open();
    expect($('.line-grid-card[data-line-id="3"]').getAttribute('aria-current')).toBe('true');
    expect(landingFilterNow()).toBe('all');
  });
});
