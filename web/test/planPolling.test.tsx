/** /plan: refreshing the shown routes, its backoff, idle cap, hidden tab and lost connection. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Itinerary } from '../src/shared/api/plan';
import { initPwa } from '../src/shared/pwa';
import { deferred, reply } from './helpers';
import { $, $$, click, close, found, itinerary, map, openPlan, reset, searchFor, settle, hang } from './planHarness';

vi.mock('../src/map/itineraryMap', async () => (await import('./planHarness')).mapModule);

beforeEach(reset);
afterEach(() => {
  close();
  setHidden(false);
  vi.useRealTimers();
});

function setHidden(hidden: boolean): void {
  Object.defineProperty(document, 'hidden', { value: hidden, configurable: true });
  document.dispatchEvent(new Event('visibilitychange'));
}

const timetable = () => itinerary({ isRealTime: false, legs: [{ ...itinerary().legs[0]!, isRealTime: false }] });

/** A search that is followed by polls, answered by whatever `answer` is now. */
async function open(first: () => Itinerary[] = () => [itinerary()]) {
  const server = { answer: (_init?: RequestInit): Response | Promise<Response> => reply(found(...first())) };
  const page = await openPlan({ answer: (_url, init) => server.answer(init) });
  await searchFor();
  const asked = () => page.plans().length;
  /** The number of requests after `ms` more. */
  const after = async (ms: number) => {
    await settle(ms);
    return asked();
  };
  /** Counts changes of the results list; reading it resets. */
  let changes = 0;
  const observer = new MutationObserver((records) => { changes += records.length; });
  observer.observe($('#page-planner-results'), { childList: true, subtree: true, characterData: true, attributes: true });
  const writes = () => {
    const n = changes + observer.takeRecords().length;
    changes = 0;
    return n;
  };
  return { ...page, server, asked, after, writes };
}

describe('cadence', () => {
  it('asks after 30 s with live data and 120 s with timetables, never with an interval', async () => {
    const live = await open();
    const interval = vi.spyOn(window, 'setInterval');
    expect(await live.after(29999)).toBe(1);
    expect(await live.after(1)).toBe(2);
    const scheduled = await open(() => [timetable()]);
    expect(await scheduled.after(119999)).toBe(1);
    expect(await scheduled.after(1)).toBe(2);
    expect(interval).not.toHaveBeenCalled();
  });

  it('backs off 30, 60, 120, 120 s while nothing changes and leaves the page alone', async () => {
    const page = await open();
    map.render.mockClear();
    expect(await page.after(30000)).toBe(2);
    expect(await page.after(59999)).toBe(2);
    expect(await page.after(1)).toBe(3);
    expect(await page.after(119999)).toBe(3);
    expect(await page.after(1)).toBe(4);
    expect(await page.after(120000)).toBe(5);
    expect(page.writes()).toBe(0);
    expect(map.render).not.toHaveBeenCalled();
  });

  it('a change redraws, keeps the elements and goes back to 30 s', async () => {
    let minutes = 4;
    const page = await open(() => [itinerary({ totalDurationMins: minutes * 10, waitMinutes: minutes })]);
    await settle(30000);
    await settle(60000);
    expect([page.asked(), page.writes()]).toEqual([3, 0]);
    const card = $('.planner-itinerary-card');
    minutes = 3;
    expect(await page.after(120000)).toBe(4);
    expect(page.writes()).toBeGreaterThan(0);
    expect($('.planner-itinerary-card')).toBe(card);
    expect(card.textContent).toContain('~30 min');
    expect(await page.after(30000)).toBe(5);
  });

  it('backs off after an HTTP error and a network error', async () => {
    const page = await open();
    page.server.answer = () => reply({ error: 'boom' }, 500);
    expect(await page.after(30000)).toBe(2);
    page.server.answer = () => Promise.reject(new Error('Network down'));
    expect(await page.after(59999)).toBe(2);
    expect(await page.after(1)).toBe(3);
    expect(await page.after(119999)).toBe(3);
    expect(await page.after(1)).toBe(4);
    expect($$('.planner-itinerary-card')).toHaveLength(1);
  });

  it('stops after 15 idle minutes; a card, the tab coming back or a search starts it again', async () => {
    const page = await open(() => [itinerary(), itinerary({ id: 'itin-2', totalDurationMins: 22 })]);
    for (let i = 0; i < 15; i++) await settle(60000);
    expect(page.asked() - 1).toBe(8);
    expect(await page.after(600000)).toBe(9);
    expect(page.writes()).toBe(0);

    click($$('.planner-itinerary-card')[1]!);
    expect(await page.after(30000)).toBe(10);
    for (let i = 0; i < 20; i++) await settle(60000);
    let before = page.asked();
    expect(await page.after(600000)).toBe(before);
    setHidden(true);
    setHidden(false);
    expect(await page.after(0)).toBe(before + 1);
    expect(await page.after(59999)).toBe(before + 1);
    expect(await page.after(1)).toBe(before + 2);

    for (let i = 0; i < 20; i++) await settle(60000);
    await searchFor();
    before = page.asked();
    expect(await page.after(30000)).toBe(before + 1);
  });

  it('a tab coming back waits out the 30 s since the last answer', async () => {
    const page = await open();
    await settle(5000);
    setHidden(true);
    expect(await page.after(7000)).toBe(1);
    setHidden(false);
    expect(await page.after(0)).toBe(1);
    expect(await page.after(17999)).toBe(1);
    expect(await page.after(1)).toBe(2);
    await settle(10000);
    setHidden(true);
    await settle(25000);
    setHidden(false);
    expect(await page.after(0)).toBe(3);
  });

  it('never asks again for a future departure', async () => {
    const page = await openPlan();
    click('#btn-time-future');
    await searchFor();
    await settle(300000);
    setHidden(true);
    setHidden(false);
    await settle();
    expect(page.plans()).toHaveLength(1);
  });

  it('keeps refreshing what is shown while another departure time is being chosen', async () => {
    const page = await open();
    click('#btn-time-future');
    expect(await page.after(300000)).toBeGreaterThan(1);
  });

  it('never asks while offline', async () => {
    const page = await open();
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
    expect(await page.after(300000)).toBe(1);
    setHidden(true);
    setHidden(false);
    expect(await page.after(0)).toBe(1);
  });
});

describe('an answer', () => {
  const two = () => [itinerary(), itinerary({ id: 'itin-2', totalDurationMins: 22 })];

  it('keeps the chosen route selected wherever it moved', async () => {
    const page = await open(two);
    click($$('.planner-itinerary-card')[1]!);
    page.server.answer = () => reply(found(itinerary({ id: 'itin-2', totalDurationMins: 22 }), itinerary({ id: 'itin-3' })));
    map.render.mockClear();
    await settle(30000);
    expect($('.plan-itinerary-active').getAttribute('data-itinerary-index')).toBe('0');
    expect($('.plan-refresh-notice')).toBeNull();
    expect(map.render).not.toHaveBeenCalled();
  });

  it('without the chosen route: closes the guide, says so and selects the first', async () => {
    const page = await open();
    click('.btn-start-guided-nav');
    await settle(100);
    page.server.answer = () => reply(found(itinerary({ id: 'other' })));
    await settle(30000);
    expect($('#nav-guide-modal').classList.contains('active')).toBe(false);
    const notice = $('.plan-refresh-notice');
    expect([notice.getAttribute('role'), notice.textContent!.length > 0]).toEqual(['status', true]);
    expect($('#page-planner-results').firstElementChild).toBe(notice);
    expect($('.plan-itinerary-active').getAttribute('data-itinerary-index')).toBe('0');
  });

  it('is waited for 10 s, one at a time, and ignored after a new search', async () => {
    const page = await open();
    const pending = deferred<Response>();
    page.server.answer = () => pending.promise;
    expect(await page.after(30000)).toBe(2);
    const { signal } = page.plans()[1]![1]!;
    // Choosing a route while a refresh is in flight does not start a second one.
    click('.planner-itinerary-card');
    await settle(9999);
    expect([page.asked(), signal!.aborted]).toEqual([2, false]);
    await settle(1);
    expect(signal!.aborted).toBe(true);

    const late = deferred<Response>();
    page.server.answer = () => late.promise;
    await settle(60000);
    const polled = page.asked();
    page.server.answer = () => reply(found(itinerary({ id: 'new', totalDurationMins: 44 })));
    await searchFor('C', 'D');
    late.resolve(reply(found(itinerary({ id: 'stale', totalDurationMins: 99 }))));
    await settle();
    expect(page.asked()).toBe(polled + 1);
    expect($('#page-planner-results').textContent).toContain('~44 min');
  });
});

describe('the connection', () => {
  const label = () => [$('[data-planner-status-label]').textContent, $('[data-planner-status-dot]').classList.contains('is-offline')];
  const live = ['Updating forecasts', false];
  const cached = ['Offline · Showing loaded routes (live arrivals paused)', true];

  it('offline: says the data is cached and stops; online again: asks at once', async () => {
    initPwa({ register: false });
    const page = await open();
    const online = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
    window.dispatchEvent(new Event('offline'));
    await settle();
    expect(label()).toEqual(cached);
    expect(await page.after(300000)).toBe(1);
    online.mockReturnValue(true);
    window.dispatchEvent(new Event('online'));
    await settle();
    expect(page.asked()).toBe(2);
    expect(label()).toEqual(live);
    expect(await page.after(60000)).toBeGreaterThan(2);
  });

  it('an answer proves the connection, whatever the browser reports', async () => {
    initPwa({ register: false });
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
    const page = await open();
    expect(label()).toEqual(live);
    expect(document.documentElement.classList.contains('is-offline')).toBe(false);
    expect(await page.after(30000)).toBe(2);
  });

  it('drops an answer still on its way when the connection goes', async () => {
    initPwa({ register: false });
    const page = await open();
    const pending = deferred<Response>();
    page.server.answer = () => pending.promise;
    await settle(30000);
    window.dispatchEvent(new Event('offline'));
    await settle();
    expect(page.plans()[1]![1]!.signal!.aborted).toBe(true);
  });

  it('a refresh that times out lengthens the wait', async () => {
    const page = await open();
    page.server.answer = hang;
    expect(await page.after(30000)).toBe(2);
    await settle(10000);
    expect(await page.after(59999)).toBe(2);
    expect(await page.after(1)).toBe(3);
  });
});
