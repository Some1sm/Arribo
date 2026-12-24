/** /plan: searching, its views, the URL, the form's bindings and the suggestions. */
import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { parseTripLink } from '../src/pages/plan/link';
import type { PlanResponse } from '../src/shared/api/plan';
import { journeys } from '../src/shared/journeys/journeys';
import { deferred, reply } from './helpers';
import {
  $, $$, announced, click, close, dest, found, itinerary, map, mapOptions, openPlan, origin, press, reset, searchFor, settle, type, hang } from './planHarness';

vi.mock('../src/map/itineraryMap', async () => (await import('./planHarness')).mapModule);

beforeEach(reset);
afterEach(() => {
  close();
  delete (navigator as { geolocation?: unknown }).geolocation;
  vi.useRealTimers();
});

const two = () => reply(found(itinerary(), itinerary({ id: 'itin-2' })));
const results = () => $('#page-planner-results');
const hint = () => $('#plan-scroll-hint').classList;

describe('start from the URL', () => {
  it.each([
    ['?from=Station%20A&to=Hospital%20B&itin=1', 'Station A', 'Hospital B', '1'],
    ['?origin=Port&destination=Market&itin=abc', 'Port', 'Market', '0'],
    ['?from=North&dest=South', 'North', 'South', '0'],
  ])('fills and searches %s', async (search, from, to, selected) => {
    const { plans } = await openPlan({ search, answer: two });
    expect([origin().value, dest().value]).toEqual([from, to]);
    expect(plans()).toHaveLength(1);
    expect($('.plan-itinerary-active').getAttribute('data-itinerary-index')).toBe(selected);
    expect(location.search).toBe(`?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}&itin=${selected}`);
  });

  it('opens the linked trip from the fragment and keeps the address', async () => {
    const at = (id: string, departureTime: string) => itinerary({ id, legs: [{ ...itinerary().legs![0]!, departureTime }] });
    const hash = '#from=Casa&fromLat=41.5447&fromLon=2.4416&to=Rodalies%20de%20Matar%C3%B3&trip=B&at=16%3A51&departureTime=16%3A40&preference=least_walking&maxWalkingDistance=900';
    const { plans } = await openPlan({ search: hash, answer: () => reply(found(at('A', '16:51'), at('B', '16:21'), at('B', '16:52'))) });
    expect(plans()).toHaveLength(1);
    const asked = new URL(String(plans()[0]![0]), 'http://x').searchParams;
    expect(Object.fromEntries(asked)).toMatchObject({
      from: 'Casa', to: 'Rodalies de Mataró', fromLat: '41.5447', fromLon: '2.4416', departureTime: '16:40', preference: 'least_walking', maxWalkingDistance: '900',
    });
    expect($('.plan-itinerary-active').getAttribute('data-itinerary-index')).toBe('2');
    expect(location.hash).toBe(hash);
  });

  it.each(['#', '#from=A', '#from=A&toLat=95&toLon=2', '#fromLat=41&to=B'])('ignores the incomplete link %s', (hash) => {
    expect(parseTripLink(hash)).toBeNull();
  });

  it('names a linked point by its coordinates and drops what is not valid', () => {
    const link = parseTripLink('#fromLat=0&fromLon=2.44161&to=B&departureTime=9&preference=cheap&maxWalkingDistance=9');
    expect(link).toEqual({ from: { text: '0.0000, 2.4416', lat: '0', lon: '2.44161' }, to: { text: 'B' }, date: '', time: '', preference: null, maxWalk: '', trip: '', at: '', timeMode: 'now', speed: '', without: [], stepFree: false });
  });

  it('a stop\'s own link leaves from that stop, not from whatever has its name', async () => {
    const { plans, fetch } = await openPlan({ search: '?from=Rodalies&fromStop=1016&fromLat=41.5325&fromLon=2.4447', answer: two });
    expect(origin().value).toBe('Rodalies');
    expect(fetch).not.toHaveBeenCalled();
    type(dest(), 'Hospital');
    click('#btn-page-planner-search');
    await settle();
    const asked = new URL(String(plans()[0]![0]), 'http://x').searchParams;
    expect(Object.fromEntries(asked)).toMatchObject({ from: '1016', fromName: 'Rodalies', fromLat: '41.5325', fromLon: '2.4447' });
    // The address still says which stop, to reload or share it.
    expect(window.location.search).toBe('?from=Rodalies&fromStop=1016&fromLat=41.5325&fromLon=2.4447&to=Hospital&itin=0');
    type(origin(), 'Porta Laietana');
    click('#btn-page-planner-search');
    await settle();
    expect(window.location.search).toBe('?from=Porta%20Laietana&to=Hospital&itin=0');
  });

  it('fills a single end without searching', async () => {
    const { fetch } = await openPlan({ search: '?from=OnlyOrigin' });
    expect([origin().value, dest().value]).toEqual(['OnlyOrigin', '']);
    expect(fetch).not.toHaveBeenCalled();
  });
});

describe('search', () => {
  it('names the operators that are not in the answer', async () => {
    await openPlan({ answer: () => reply({ ...found(), leftOut: [{ reason: 'expired', names: ['A', 'B'] }, { reason: 'missing', names: ['C'] }] }) });
    await searchFor();
    expect($$('.service-note').map((e) => e.textContent)).toEqual([expect.stringContaining('A, B'), expect.stringContaining('C')]);
  });

  it('says of a route which stop has moved and which ride is a bus instead of a train', async () => {
    const base = itinerary();
    await openPlan({ answer: () => reply(found(itinerary({
      notices: [{ id: '1', kind: 'moved', title: 'Trasllat de parada', stopName: 'Beta' }, { title: 'Desviament L1' }],
      legs: base.legs.map((leg) => ({ ...leg, replacementBus: true })),
    }))) });
    await searchFor();
    expect($('.service-note').textContent).toContain('Beta');
    expect($$('.planner-service-notice-link').map((e) => e.textContent)).toEqual(['Desviament L1']);
    expect($('.replacement-bus').textContent).toBe('Bus instead of train');
  });

  it('a route without distance or savings has no empty strip', async () => {
    await openPlan({ answer: () => reply(found(itinerary(), itinerary({ id: 'b', transitDistanceKm: 4 }))) });
    await searchFor();
    expect($$('.planner-itinerary-card').map((card) => card.querySelectorAll('.planner-eco-strip').length)).toEqual([0, 1]);
  });

  it('asks with both ends, shows the routes, draws the first and announces them', async () => {
    const { plans } = await openPlan({ answer: two });
    await searchFor('Rodalies (Centre)', 'Hospital');
    expect(plans()[0]![0]).toBe('/api/mataro/plan?from=Rodalies&to=Hospital&fromName=Rodalies%20(Centre)&toName=Hospital'
      + '&preference=fastest&walkingSpeed=80&maxWalkingDistance=2000');
    expect($$('.planner-itinerary-card')).toHaveLength(2);
    expect($('.planner-results-count').textContent).toContain('2');
    expect(map.render).toHaveBeenLastCalledWith(expect.objectContaining({ id: 'itin-1' }), { fitBounds: true });
    expect($('#trip-summary-from').textContent).toBe('Rodalies (Centre)');
    expect($('#label-sheet-routes').textContent).toContain('2');
    await settle(200);
    expect(announced()).toContain('2');
  });

  it('a search that is cancelled by an incomplete form does not leave the spinner on', async () => {
    await openPlan({ answer: () => new Promise<Response>(() => {}) });
    await searchFor();
    const waiting = results().innerHTML;
    origin().value = '';
    click('#btn-page-planner-search');
    await settle();
    expect(results().innerHTML).not.toBe(waiting);
  });

  it('shows what is missing instead of asking', async () => {
    const { plans } = await openPlan();
    click('#btn-page-planner-search');
    await settle(200);
    expect(plans()).toHaveLength(0);
    for (const input of [origin(), dest()]) {
      expect(input.getAttribute('aria-invalid')).toBe('true');
      expect($(`#${input.id}-error`).hidden).toBe(false);
    }
    expect(announced()).not.toBe('|');
    type(origin(), '   ');
    expect(origin().getAttribute('aria-invalid')).toBe('true');
    type(origin(), 'Plaça');
    expect(origin().hasAttribute('aria-invalid')).toBe(false);
    expect($('#page-planner-origin-error').hidden).toBe(true);
    expect(dest().getAttribute('aria-invalid')).toBe('true');
  });

  it('Enter in either input searches', async () => {
    const { plans } = await openPlan();
    origin().value = 'A';
    dest().value = 'B';
    press(origin(), 'Escape');
    expect(plans()).toHaveLength(0);
    press(origin(), 'Enter');
    await settle();
    press(dest(), 'Enter');
    await settle();
    expect(plans()).toHaveLength(2);
  });

  it('aborts the previous search and ignores its late answer', async () => {
    const answers = [deferred<Response>(), deferred<Response>()];
    let asked = 0;
    const { plans } = await openPlan({ answer: () => answers[asked++]!.promise });
    await searchFor('Origin A', 'Dest B');
    await searchFor('Origin A', 'Dest C');
    expect(plans()[0]![1]!.signal!.aborted).toBe(true);
    answers[1]!.resolve(reply(found(itinerary({ id: 'latest', totalDurationMins: 11 }))));
    await settle();
    answers[0]!.resolve(reply(found(itinerary({ id: 'stale', totalDurationMins: 99 }))));
    await settle();
    expect(results().textContent).toContain('~11 min');
    expect(results().textContent).not.toContain('~99 min');
    expect(location.search).toContain('to=Dest%20C');
    expect(map.render).toHaveBeenCalledTimes(1);
  });

  it('not found and no routes: their own cards, a cleared map, and only the latter is recorded', async () => {
    let body: unknown = { success: false, error: 'Origin stop could not be resolved' };
    await openPlan({ answer: () => reply(body) });
    await searchFor('Unknown', 'Hospital');
    await settle(200);
    expect(results().textContent).toContain('Stop or street not found');
    expect(results().textContent).toContain('Origin stop could not be resolved');
    expect($('#plan-search-box').classList.contains('has-results')).toBe(false);
    expect([hint().contains('is-visible'), hint().contains('is-dismissed')]).toEqual([false, false]);
    expect(map.clear).toHaveBeenCalled();
    expect(journeys.listRecent()).toEqual([]);
    expect(announced()).toContain('Stop or street not found');

    body = { success: true, itineraries: [], message: 'No buses running at this hour.' };
    map.clear.mockClear();
    await searchFor('Unknown', 'Hospital');
    expect(results().textContent).toContain('No routes available');
    expect(results().textContent).toContain('No buses running at this hour.');
    expect(map.clear).toHaveBeenCalled();
    expect(journeys.listRecent()).toHaveLength(1);
  });

  it('puts the routes to check under a heading of their own, and they can be picked', async () => {
    const leg = itinerary().legs[0]!;
    const booked = itinerary({ id: 'ave', legs: [{ ...leg, agencyId: 'renfe_ld', lineCode: 'AVE' }] });
    const unsure = itinerary({ id: 'l0168', legs: [{ ...leg, agencyId: 'gencat_bus', lineCode: 'L0168', unconfirmed: true }] });
    let body: PlanResponse = { ...found(itinerary(), itinerary({ id: 'itin-2' })), toCheck: [booked, unsure] };
    await openPlan({ answer: () => reply(body) });
    await searchFor();
    await settle(200);
    const order = () => [...results().querySelectorAll('.planner-check-title, .planner-itinerary-card')].map((el) => (el.matches('h3') ? 'title' : 'card'));
    expect(order()).toEqual(['card', 'card', 'title', 'card', 'card']);
    expect($('.planner-check-title').textContent).toBe('Check before you go');
    const notes = $$('.planner-itinerary-card').map((card) => card.textContent!);
    expect(notes.map((text) => [text.includes('seat reservation'), text.includes('not in the operator’s')]))
      .toEqual([[false, false], [false, false], [true, false], [false, true]]);
    click('.planner-itinerary-card[data-itinerary-index="3"] button');
    expect(map.render.mock.lastCall![0]).toMatchObject({ id: 'l0168' });

    // Nothing sure: they are the answer, without the heading.
    body = found(booked);
    await searchFor();
    await settle(200);
    expect(order()).toEqual(['card']);
  });

  it.each([
    ['a JSON error', () => reply({ error: 'Invalid departure time' }, 400), 'Invalid departure time'],
    ['a status without JSON', () => ({ ok: false, status: 502, headers: new Headers(), json: async () => { throw new Error(); } }) as unknown as Response, 'HTTP error 502'],
    ['a fetch failure', () => Promise.reject(new TypeError('Failed to fetch')), 'server unavailable'],
  ])('shows %s with a retry button', async (_, answer, text) => {
    const { plans } = await openPlan({ answer });
    await searchFor();
    await settle(200);
    expect(results().textContent).toContain(text);
    expect(map.clear).toHaveBeenCalled();
    click('.plan-retry-btn');
    await settle();
    expect(plans()).toHaveLength(2);
  });

  it('gives up after 15 s with an error', async () => {
    const { plans } = await openPlan({ answer: (_url, init) => hang(init) });
    await searchFor();
    await settle(14999);
    expect(plans()[0]![1]!.signal!.aborted).toBe(false);
    await settle(1);
    expect(plans()[0]![1]!.signal!.aborted).toBe(true);
    await settle(200);
    expect(results().querySelector('.plan-retry-btn')).not.toBeNull();
  });

  it('says it is offline, as an alert', async () => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
    await openPlan({ answer: () => Promise.reject(new Error('network down')) });
    await searchFor();
    await settle(200);
    expect(results().textContent).toContain('No Internet connection');
    expect($('#arribo-live-assertive').textContent).toContain('No Internet connection');
  });

  it('shows the scroll hint for several routes until the list is scrolled past 30px', async () => {
    let answer: () => Response | Promise<Response> = two;
    await openPlan({ answer: () => answer() });
    let scrolled = 0;
    Object.defineProperty(results(), 'scrollTop', { get: () => scrolled, set: (v: number) => { scrolled = v; } });
    const scroll = (to: number) => {
      scrolled = to;
      results().dispatchEvent(new Event('scroll'));
    };
    const classes = async () => {
      await settle();
      return [hint().contains('is-visible'), hint().contains('is-dismissed')];
    };
    await searchFor();
    expect(await classes()).toEqual([true, false]);
    scroll(30);
    expect(await classes()).toEqual([true, false]);
    scroll(45);
    expect(await classes()).toEqual([true, true]);
    await searchFor();
    expect(await classes()).toEqual([true, false]);
    for (const next of [() => reply(found()), () => reply({ success: true, itineraries: [] }), () => Promise.reject(new Error('boom'))]) {
      answer = next;
      await searchFor();
      expect(await classes()).toEqual([false, false]);
    }
  });

  it('a card click selects it, a link or the guide button does not', async () => {
    await openPlan({ answer: () => reply(found(itinerary(), itinerary({ id: 'itin-2', notices: [{ title: 'Detour', url: '/info' }] }))) });
    await searchFor();
    map.render.mockClear();
    const second = $$('.planner-itinerary-card')[1]!;
    const link = second.querySelector('a')!;
    link.addEventListener('click', (e) => e.preventDefault());
    click(link);
    expect(map.render).not.toHaveBeenCalled();
    click(second.querySelector('.journey-timeline')!);
    expect(map.render).toHaveBeenLastCalledWith(expect.objectContaining({ id: 'itin-2' }), { fitBounds: true });
    expect(second.classList.contains('plan-itinerary-active')).toBe(true);
    expect(second.querySelector('.planner-itinerary-select-btn')!.getAttribute('aria-pressed')).toBe('true');
  });

  it.each([
    ['https://example.org/a?b=1&c=2', 'https://example.org/a?b=1&c=2'],
    ['  http://example.org/info  ', 'http://example.org/info'],
    ['/notices/line-1', '/notices/line-1'],
    ['javascript:alert(1)', '#'],
    ['  JAVASCRIPT:void(0)', '#'],
    ['data:text/html,<script>alert(1)</script>', '#'],
    ['//evil.example/phish', '#'],
    ['relative/path', '#'],
  ])('a notice link %s becomes %s', async (url, href) => {
    await openPlan({ answer: () => reply(found(itinerary({ notices: [{ title: '<b>x</b>', url }] }))) });
    await searchFor();
    const link = $('.planner-service-notice-link');
    expect(link.getAttribute('href')).toBe(href);
    expect(link.textContent).toBe('<b>x</b>');
  });

  it('writes the walks, ride, fare, CO₂ and times of a route, escaped', async () => {
    await openPlan({ answer: () => reply(found(itinerary({
      type: 'transfer', arrivalAt: '2026-06-15T12:05:00Z', co2SavedGrams: 1540, transitDistanceKm: 4.26, isRealTime: false,
      walkToFirstStop: { distanceMeters: 123.6, walkingMinutes: 2, approximate: true, fromName: '12345' },
      walkFromLastStop: { distanceMeters: 240, walkingMinutes: 3, toName: 'Pier <4>' },
      fare: { cheapestSingle: { price: 2.65 }, perTripWithTen: { price: 1.25 }, zones: { count: 1 }, validFrom: '2026-01-15', needsRevalidation: true },
      legs: [{ lineCode: 'L1', lineColor: 'javascript:alert(1)', departureTime: 'En breu', stopCount: 1, travelTimeMins: 5, fromStop: { name: 'A & B' }, toStop: { name: 'C' } }],
    }))) });
    await searchFor('Typed origin', 'Typed dest');
    const card = $('.planner-itinerary-card').textContent!;
    for (const part of ['14:05', '~1.5 kg', '4.3', '€2.65', '€1.25', '15/01/2026', '124 m', '240 m', 'Pier <4>', 'A & B', 'approx']) {
      expect(card).toContain(part);
    }
    expect(card).not.toContain('12345');
    expect($('.planner-leg-badge').getAttribute('style')).not.toContain('javascript');
    expect($('.planner-wait-badge').textContent).toContain('Soon');
  });

  it('leaves out the fare, CO₂ and distance the server does not give, and says when a time is unknown', async () => {
    await openPlan({ answer: () => reply(found(itinerary({ fare: {}, isRealTime: false, legs: [{ lineCode: 'L1', fromStop: { name: 'A' }, toStop: { name: 'B' } }] }))) });
    await searchFor();
    expect($('.planner-fare')).toBeNull();
    expect($('.planner-eco-strip')).toBeNull();
    expect($('.planner-itinerary-card').textContent).toContain('--:--');
  });
});

describe('markup', () => {
  it('has a labelled guide dialog with a polite body', async () => {
    await openPlan();
    const dialog = $('#nav-guide-modal');
    expect(dialog.getAttribute('aria-labelledby')).toBe('nav-guide-title');
    expect($('#nav-guide-title')).not.toBeNull();
    expect($('#nav-guide-body').getAttribute('aria-live')).toBe('polite');
    expect(dialog.hasAttribute('style')).toBe(false);
  });

  it('skips no heading level, with routes and the guide open', async () => {
    await openPlan();
    await searchFor();
    click('.btn-start-guided-nav');
    await settle(100);
    expect($('.nav-step-title').tagName).toBe('H2');
    const levels = $$('h1,h2,h3,h4,h5,h6').map((h) => Number(h.tagName[1]));
    expect(levels[0]).toBe(1);
    levels.forEach((level, i) => expect(level).toBeLessThanOrEqual((levels[i - 1] ?? 1) + 1));
  });

  it('has a labelled results region, native buttons and no second live region', async () => {
    await openPlan();
    const list = results();
    expect([list.getAttribute('tabindex'), list.getAttribute('role'), Boolean(list.getAttribute('aria-label')), list.hasAttribute('aria-live')])
      .toEqual(['0', 'region', true, false]);
    for (const id of ['#btn-expand-search', '#btn-trip-edit']) {
      expect([$(id).tagName, $(id).getAttribute('type'), $(id).hasAttribute('role')]).toEqual(['BUTTON', 'button', false]);
    }
    for (const input of [origin(), dest()]) {
      expect(input.getAttribute('role')).toBe('combobox');
      expect(input.getAttribute('aria-autocomplete')).toBe('list');
      expect($(`#${input.getAttribute('aria-controls')}`).getAttribute('role')).toBe('listbox');
      expect($(`#${input.id}-error`).hidden).toBe(true);
    }
    expect([$('#plan-map-pick-banner').getAttribute('role'), $('#plan-map-pick-banner').getAttribute('aria-live')]).toEqual(['status', 'polite']);
  });

  it('keeps a focus ring on its own controls', () => {
    const styles = resolve(import.meta.dirname, '../src/styles');
    const css = readdirSync(styles, { recursive: true, encoding: 'utf8' }).filter((f) => f.endsWith('.css'))
      .map((f) => readFileSync(resolve(styles, f), 'utf8')).join('\n');
    for (const selector of ['button.trip-summary-content', '.planner-itinerary-select-btn', '.plan-results-area']) {
      expect(css).toContain(`${selector}:focus-visible`);
    }
  });
});

describe('form', () => {
  it('swaps text and data together, and searches only with both ends', async () => {
    const { plans } = await openPlan();
    Object.assign(origin().dataset, { stopId: 'STOP_A', lat: '41.5001', lon: '2.4001' });
    Object.assign(dest().dataset, { stopId: 'STOP_B', direction: 'Nord' });
    origin().value = 'Parada A';
    dest().value = 'Parada B';
    click('#btn-page-planner-swap');
    await settle();
    expect([origin().value, dest().value]).toEqual(['Parada B', 'Parada A']);
    expect({ ...origin().dataset }).toEqual({ stopId: 'STOP_B', direction: 'Nord' });
    expect({ ...dest().dataset }).toEqual({ stopId: 'STOP_A', lat: '41.5001', lon: '2.4001' });
    expect(plans()).toHaveLength(1);
    origin().value = 'Parada B';
    dest().value = '';
    click('#btn-page-planner-swap');
    await settle();
    expect([origin().value, dest().value]).toEqual(['', 'Parada B']);
    expect(plans()).toHaveLength(1);
  });

  it('preference pills and time tabs search again when both ends are filled', async () => {
    vi.setSystemTime(new Date('2026-05-15T09:07:00+02:00'));
    const { plans } = await openPlan();
    const pill = (p: string) => $(`[data-pref="${p}"]`);
    const change = async (id: string) => {
      $(id).dispatchEvent(new Event('change', { bubbles: true }));
      await settle();
    };
    click(pill('direct_only'));
    await settle();
    expect(plans()).toHaveLength(0);
    origin().value = 'A';
    dest().value = 'B';
    click(pill('least_walking'));
    await settle();
    expect([pill('least_walking').classList.contains('active'), pill('least_walking').getAttribute('aria-pressed')]).toEqual([true, 'true']);
    expect(pill('direct_only').classList.contains('active')).toBe(false);
    expect(plans().at(-1)![0]).toContain('preference=least_walking');
    expect($<HTMLInputElement>('#plan-time-val').value).toMatch(/^\d\d:\d\d$/);
    expect($<HTMLInputElement>('#plan-date-val').value).toMatch(/^\d{4}-\d\d-\d\d$/);

    const before = plans().length;
    click('#btn-toggle-secondary-options');
    click('#btn-time-future');
    await settle();
    expect($('#planner-time-inputs').getAttribute('style')).toContain('block');
    $<HTMLInputElement>('#plan-time-val').value = '09:15';
    await change('#plan-time-val');
    $<HTMLInputElement>('#plan-date-val').value = '2026-12-24';
    await change('#plan-date-val');
    // Still being filled in: nothing is asked and the options stay open.
    expect(plans()).toHaveLength(before);
    expect($('#planner-secondary-options').classList.contains('is-collapsed')).toBe(false);
    click('#btn-page-planner-search');
    await settle();
    expect(plans()).toHaveLength(before + 1);
    expect(plans().at(-1)![0]).toContain('departureTime=09%3A15&departureDate=2026-12-24');
    click('#btn-time-now');
    await settle();
    expect($('#planner-time-inputs').hasAttribute('style')).toBe(false);
    expect(plans()).toHaveLength(before + 1);
    click('#btn-page-planner-search');
    await settle();
    expect(plans().at(-1)![0]).not.toContain('departureTime=');
  });

  it('opens and closes the other options, with their state on the button', async () => {
    await openPlan({ width: 390 });
    const toggle = $('#btn-toggle-secondary-options');
    const options = $('#planner-secondary-options');
    const scroll = vi.fn();
    options.scrollIntoView = scroll;
    const state = () => [options.classList.contains('is-collapsed'), toggle.classList.contains('is-open'), toggle.getAttribute('aria-expanded'), $('#label-secondary-toggle').textContent];
    const closed = state();
    expect(closed.slice(0, 3)).toEqual([true, false, 'false']);
    click(toggle);
    expect(state().slice(0, 3)).toEqual([false, true, 'true']);
    expect(state()[3]).not.toBe(closed[3]);
    expect($('#plan-sidebar').classList.contains('sheet-expanded')).toBe(true);
    await settle(59);
    expect(scroll).not.toHaveBeenCalled();
    await settle(1);
    expect(scroll).toHaveBeenCalledWith({ behavior: 'smooth', block: 'nearest' });
    click(toggle);
    expect(state()).toEqual(closed);
  });

  it('GPS: says when there is no geolocation, without a dialog', async () => {
    await openPlan();
    click('#btn-page-planner-gps');
    expect($('#page-planner-origin-error').textContent).toBe('Geolocation is not available in your browser. Enter or select an origin manually.');
    expect(origin().getAttribute('aria-invalid')).toBe('true');
  });

  const geo = () => {
    const calls: { ok: PositionCallback; error: PositionErrorCallback; options: PositionOptions | undefined }[] = [];
    const getCurrentPosition = vi.fn((ok: PositionCallback, error: PositionErrorCallback, options?: PositionOptions) => {
      calls.push({ ok, error, options });
    });
    Object.defineProperty(navigator, 'geolocation', { value: { getCurrentPosition }, configurable: true });
    return { calls, getCurrentPosition };
  };
  const position = (latitude: number, longitude: number) => ({ coords: { latitude, longitude } }) as GeolocationPosition;

  it('GPS: only after a press; fills the nearest stop', async () => {
    const { calls, getCurrentPosition } = geo();
    const { fetch } = await openPlan({ answer: () => reply({ data: { stops: [{ id: 'STOP_12', name: 'Central Plaza' }] } }) });
    expect(getCurrentPosition).not.toHaveBeenCalled();
    click('#btn-page-planner-search');
    click('#btn-page-planner-gps');
    const button = $<HTMLButtonElement>('#btn-page-planner-gps');
    expect([button.disabled, button.textContent!.includes('⏳')]).toEqual([true, true]);
    expect(calls[0]!.options).toEqual({ timeout: 8000, enableHighAccuracy: true });
    click(button);
    expect(getCurrentPosition).toHaveBeenCalledTimes(1);
    calls[0]!.ok(position(41.536, 2.442));
    await settle();
    expect(fetch.mock.calls[0]![0]).toBe('/api/stops/nearby?lat=41.536&lon=2.442&departures=false&limit=1');
    expect([origin().value, origin().dataset.stopId]).toEqual(['Central Plaza', 'STOP_12']);
    expect(origin().hasAttribute('aria-invalid')).toBe(false);
    expect([button.disabled, button.textContent]).toEqual([false, 'GPS']);
  });

  it('GPS: a position that arrives after another origin was typed is not given to it', async () => {
    const { calls } = geo();
    const { fetch } = await openPlan();
    click('#btn-page-planner-gps');
    origin().value = 'Hospital';
    calls[0]!.ok(position(41.536, 2.442));
    await settle();
    expect([origin().value, origin().dataset.lat, fetch.mock.calls.length]).toEqual(['Hospital', undefined, 0]);
    expect($<HTMLButtonElement>('#btn-page-planner-gps').disabled).toBe(false);
  });

  it.each([
    [1, 'denied'],
    [2, 'Could not get your location'],
    [3, 'timed out'],
  ])('GPS: error %i is said in the field, and typing can start there', async (code, words) => {
    const { calls } = geo();
    await openPlan();
    click('#btn-page-planner-gps');
    calls[0]!.error({ code } as GeolocationPositionError);
    await settle(200);
    const said = $('#page-planner-origin-error').textContent!;
    expect(said.toLowerCase()).toContain(words.toLowerCase());
    expect($('#arribo-live-assertive').textContent).toBe(said);
    expect(document.activeElement).toBe(origin());
  });

  it('GPS: keeps what was typed meanwhile, and recovers from errors', async () => {
    const { calls } = geo();
    let answer: () => Response | Promise<Response> = () => reply({ stops: [{ id: 'STOP_99', name: 'Should not overwrite' }] });
    await openPlan({ answer: () => answer() });
    click('#btn-page-planner-gps');
    const run = calls[0]!.ok(position(41.537, 2.443)) as unknown as Promise<void>;
    origin().value = 'User typed';
    await run;
    await settle();
    expect([origin().value, origin().dataset.stopId]).toEqual(['User typed', undefined]);
    click('#btn-page-planner-gps');
    calls[1]!.error({ code: 2 } as GeolocationPositionError);
    await settle();
    expect($('#page-planner-origin-error').textContent).toBe('Could not get your location. Enter or select an origin stop or address manually.');
    expect($<HTMLButtonElement>('#btn-page-planner-gps').disabled).toBe(false);
    answer = () => Promise.reject(new Error('offline'));
    click('#btn-page-planner-gps');
    calls[2]!.ok(position(41.538, 2.444));
    await settle();
    expect($<HTMLButtonElement>('#btn-page-planner-gps').disabled).toBe(false);
  });
});

describe('suggestions', () => {
  const list = () => $('#page-planner-origin-dropdown');

  it('debounces 180 ms, aborts what is running and drops stale answers', async () => {
    const answers: ReturnType<typeof deferred<Response>>[] = [];
    const { fetch } = await openPlan({ answer: () => {
      answers.push(deferred<Response>());
      return answers.at(-1)!.promise;
    } });
    Object.assign(origin().dataset, { stopId: 'S1', direction: 'North', lat: '41.5', lon: '2.4' });
    type(origin(), 'M');
    expect({ ...origin().dataset }).toEqual({});
    await settle(1000);
    expect(fetch).not.toHaveBeenCalled();

    type(origin(), 'Ma');
    await settle(100);
    type(origin(), 'Mat');
    await settle(100);
    expect(fetch).not.toHaveBeenCalled();
    await settle(80);
    expect(fetch.mock.calls.map(([url]) => url)).toEqual(['/api/search/stops?q=Mat']);
    type(origin(), 'Mataro');
    expect(fetch.mock.calls[0]![1]!.signal!.aborted).toBe(true);
    answers[0]!.resolve(reply({ stops: [{ id: 'OLD', name: 'Stale Stop' }] }));
    await settle();
    expect(list().textContent).toBe('');

    await settle(180);
    answers[1]!.resolve(reply({
      stops: [{ id: 'ST1', code: '101', name: 'Pl. <Tereses>', directionText: 'Centre', lat: 41.54, lon: 2.44 }],
      streets: [{ name: 'Carrer Synthetic 10', lat: 41.541, lon: 2.442, nearestStop: { id: 'ST1' } }],
    }));
    await settle();
    expect(list().textContent).toContain('Pl. <Tereses>');
    expect(list().textContent).toContain('Carrer Synthetic 10');
    expect(list().style.display).toBe('block');
    expect(origin().getAttribute('aria-expanded')).toBe('true');

    type(origin(), 'Nowhere');
    await settle(180);
    answers[2]!.resolve(reply({ stops: [], streets: [] }));
    await settle();
    expect(list().textContent).toContain('No stops or streets found');

    type(origin(), 'Error');
    await settle(180);
    answers[3]!.reject(new Error('network glitch'));
    await settle();
    expect(list().style.display).toBe('none');
  });

  it('a chosen stop or street fills the input and its data', async () => {
    await openPlan({ answer: () => reply({
      stops: [{ id: 'ST1', name: 'Tereses', directionText: 'Centre', lat: 41.54, lon: 2.44 }],
      streets: [{ name: 'Carrer 10', lat: 41.5, lon: 2.4, nearestStop: { id: 'ST9' } }],
    }) });
    type(origin(), 'Ter');
    await settle(180);
    press(origin(), 'ArrowDown');
    press(origin(), 'Enter');
    await settle();
    expect(origin().value).toBe('Tereses (Centre)');
    expect({ ...origin().dataset }).toEqual({ stopId: 'ST1', lat: '41.54', lon: '2.44', direction: 'Centre' });
    type(dest(), 'Car');
    await settle(180);
    click('#page-planner-dest-dropdown [data-type="street"]');
    await settle();
    expect(dest().value).toBe('Carrer 10');
    expect({ ...dest().dataset }).toEqual({ stopId: 'ST9', lat: '41.5', lon: '2.4' });
  });
});

describe('picking on the map', () => {
  const picking = () => ({ banner: !$('#plan-map-pick-banner').hidden, origin: $('#btn-page-planner-pick-origin').getAttribute('aria-pressed'), dest: $('#btn-page-planner-pick-dest').getAttribute('aria-pressed') });

  it('toggles from either button, cancels, and Escape works only without a dialog', async () => {
    await openPlan({ width: 640 });
    click('#btn-page-planner-pick-origin');
    expect(picking()).toEqual({ banner: true, origin: 'true', dest: 'false' });
    expect($('#btn-page-planner-pick-origin').classList.contains('is-picking')).toBe(true);
    expect($('#plan-map-pick-text').textContent).toContain('origin');
    expect($('#plan-sidebar').classList.contains('sheet-peek')).toBe(true);
    expect(map.setPicking).toHaveBeenLastCalledWith(true);
    click('#btn-page-planner-pick-dest');
    expect(picking()).toEqual({ banner: true, origin: 'false', dest: 'true' });
    expect($('#plan-map-pick-dot').classList.contains('is-dest')).toBe(true);
    expect($('#plan-map-pick-text').textContent).toContain('destination');
    click('#btn-page-planner-pick-dest');
    expect(picking().banner).toBe(false);
    expect(map.setPicking).toHaveBeenLastCalledWith(false);
    click('#btn-page-planner-pick-origin');
    click('#btn-plan-map-pick-cancel');
    expect(picking().banner).toBe(false);
    click('#btn-page-planner-pick-origin');
    press(document.body, 'Escape');
    expect(picking().banner).toBe(false);
  });

  it('snaps to a stop within 60 m, searches once both ends are set, and drops a late lookup', async () => {
    const lookups: ReturnType<typeof deferred<Response>>[] = [];
    const { fetch, plans } = await openPlan({ answer: (url) => {
      if (!url.startsWith('/api/stops/nearby')) return reply(found());
      lookups.push(deferred<Response>());
      return lookups.at(-1)!.promise;
    } });
    const pick = async (side: 'origin' | 'dest', lat: number, lon: number) => {
      click(`#btn-page-planner-pick-${side}`);
      mapOptions.onClick!(lat, lon);
      await settle();
    };
    const answer = async (i: number, body: unknown) => {
      lookups[i]!.resolve(reply(body));
      await settle();
    };
    mapOptions.onClick!(41.5, 2.4);
    expect(fetch).not.toHaveBeenCalled();

    await pick('origin', 41.5400012, 2.440001);
    expect(picking().banner).toBe(false);
    expect([origin().dataset.lat, origin().dataset.lon]).toEqual(['41.540001', '2.440001']);
    expect(map.setPickMarker).toHaveBeenLastCalledWith('origin', 41.540001, 2.440001);
    await answer(0, { stops: [{ id: 'SNAP_60', name: 'Within 60 m', distanceMeters: 60 }] });
    expect([origin().value, origin().dataset.stopId]).toEqual(['Within 60 m', 'SNAP_60']);
    expect(plans()).toHaveLength(0);

    await pick('dest', 41.550002, 2.450002);
    await answer(1, { data: { stops: [{ id: 'NO_SNAP', name: 'At 61 m', distanceMeters: 61 }] } });
    expect([dest().value, dest().dataset.stopId]).toEqual(['At 61 m', undefined]);
    expect(plans()).toHaveLength(1);

    await pick('origin', 41.541, 2.441);
    await pick('origin', 41.549, 2.449);
    await answer(3, { stops: [{ id: 'NEW', name: 'Newer', distanceMeters: 25 }] });
    await answer(2, { stops: [{ id: 'OLD', name: 'Stale', distanceMeters: 10 }] });
    expect([origin().value, origin().dataset.stopId]).toEqual(['Newer', 'NEW']);
  });
});
