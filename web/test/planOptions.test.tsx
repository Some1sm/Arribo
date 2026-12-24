/** /plan: arriving by an hour, earlier and later trips, what to do without, stairs, and shared links. */
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { linkedIndex, parseTripLink, tripHash } from '../src/pages/plan/link';
import type { SearchForm } from '../src/pages/plan/query';
import { dateAndHour, laterThan, momentOf, soonerThan } from '../src/pages/plan/when';
import { companiesOf, companySlug } from '../src/pages/plan/wishes';
import type { Itinerary, PlanResponse } from '../src/shared/api/plan';
import { journeys } from '../src/shared/journeys/journeys';
import { reply } from './helpers';
import { $, $$, announced, click, close, dest, found, itinerary, openPlan, origin, reset, searchFor, settle } from './planHarness';

vi.mock('../src/map/itineraryMap', async () => (await import('./planHarness')).mapModule);

beforeEach(reset);
afterEach(() => {
  close();
  delete (navigator as { clipboard?: unknown }).clipboard;
  vi.useRealTimers();
});

const DAY = '2026-12-22';
const at = (hour: string, day = DAY) => new Date(momentOf(day, hour)).toISOString();
const trip = (id: string, from: string, to: string, over: Partial<Itinerary> = {}) => itinerary({
  id, isRealTime: false, requestedDepartureAt: at('09:00'), arrivalAt: at(to), walkToFirstStop: { distanceMeters: 400, walkingMinutes: 5, durationSeconds: 300 },
  legs: [{ ...itinerary().legs[0]!, isRealTime: false, departureTime: from, boardAt: at(from), alightAt: at(to) }], ...over,
});
const asked = (call: unknown[]) => Object.fromEntries(new URL(String(call[0]), 'http://x').searchParams);
const plan = (answer: PlanResponse) => (url: string) => reply(url.startsWith('/api/lines') ? catalog : answer);
const catalog = {
  success: true,
  operators: [{ id: 'tmb', name: 'TMB' }, { id: 'gencat_bus', name: 'Interurban' }],
  lines: [
    { id: '1', code: 'V1', name: 'V1', agency: 'TMB', agencyId: 'tmb' },
    { id: '2', code: 'E1', name: 'E1', agency: 'Empresa Plana', agencyId: 'gencat_bus', groupName: 'Interurban' },
    { id: '3', code: 'E2', name: 'E2', agency: 'Empresa Plana', agencyId: 'gencat_bus', groupName: 'Interurban' },
  ],
};
const setTime = (mode: string, time: string) => {
  click(`#btn-time-${mode}`);
  $<HTMLInputElement>('#plan-time-val').value = time;
  $<HTMLInputElement>('#plan-date-val').value = DAY;
};

describe('times', () => {
  it('reads and writes the hours of Catalonia, also on the days the clock changes', () => {
    for (const [day, hour, iso] of [[DAY, '09:00', '2026-12-22T08:00:00.000Z'], ['2026-07-01', '00:30', '2026-06-30T22:30:00.000Z'],
      ['2026-03-29', '04:00', '2026-03-29T02:00:00.000Z'], ['2026-10-25', '12:00', '2026-10-25T11:00:00.000Z']] as const) {
      expect(new Date(momentOf(day, hour)).toISOString()).toBe(iso);
      expect(dateAndHour(Date.parse(iso))).toEqual({ date: day, time: hour });
    }
    expect(momentOf('', '09:00')).toBeNaN();
  });

  it('asks to arrive by an hour', async () => {
    const { plans } = await openPlan({ answer: plan({ ...found(trip('a', '10:05', '10:50', { requestedArrivalAt: at('11:00') })), arriveBy: at('11:00') }) });
    setTime('arrive', '11:00');
    expect($('#plan-time-val').getAttribute('aria-label')).toBe('Arrival time');
    expect($('#label-secondary-toggle').textContent).toBe('More options (1)');
    await searchFor();
    const query = asked(plans()[0]!);
    expect(query).toMatchObject({ arrivalTime: '11:00', arrivalDate: DAY });
    expect(query).not.toHaveProperty('departureTime');
    expect($('.plan-asked-text').textContent).toContain('Arriving by 11:00');
    // 5 minutes on foot, and one to be at the stop.
    expect($('.planner-itinerary-card').textContent).toContain('Leave at 09:59');
    expect($('[data-planner-status-label]').textContent).toBe('Scheduled timetable');
  });

  it('fills in what one leaves out, but for the hour to arrive', async () => {
    const { plans } = await openPlan({ answer: plan(found(trip('a', '10:05', '10:50'))) });
    setTime('arrive', '');
    await searchFor();
    expect(plans()).toHaveLength(0);
    expect($('#plan-time-val').matches(':invalid')).toBe(true);
    setTime('future', '');
    $<HTMLInputElement>('#plan-date-val').value = '';
    await searchFor();
    const now = dateAndHour(Date.now());
    expect(asked(plans()[0]!)).toMatchObject({ departureDate: now.date });
    expect($<HTMLInputElement>('#plan-time-val').value).toMatch(/^\d\d:\d\d$/);
  });

  it('says when nobody gets there by then, and offers no earlier ones', async () => {
    await openPlan({ answer: plan({ ...found(trip('a', '10:05', '10:50')), arriveBy: at('09:30'), tooLate: true }) });
    setTime('arrive', '09:30');
    await searchFor();
    expect($('.service-note').textContent).toContain('No trip gets there by then');
    expect([$<HTMLButtonElement>('#plan-earlier').disabled, $<HTMLButtonElement>('#plan-later').disabled]).toEqual([true, false]);
  });

  it('goes to the later trips and back without filling in the form', async () => {
    const { plans } = await openPlan({ answer: plan(found(trip('a', '10:05', '10:50'), trip('b', '10:35', '11:20'))) });
    setTime('future', '10:00');
    await searchFor();
    $('#plan-later').focus();
    click('#plan-later');
    await settle();
    // The last one leaves at 10:35, five minutes from the door.
    expect(asked(plans()[1]!)).toMatchObject({ departureTime: '10:30', departureDate: DAY, from: 'Rodalies', to: 'Hospital' });
    expect(document.activeElement?.id).toBe('plan-later');
    click('#plan-earlier');
    await settle();
    expect(asked(plans()[2]!)).toMatchObject({ arrivalTime: '10:49', arrivalDate: DAY });
    expect($('#btn-time-arrive').classList).toContain('active');
  });

  it('goes back to the trips it had when there are no later ones', async () => {
    const { plans } = await openPlan({ answer: (url) => plan(url.includes('departureTime=10%3A30') || url.includes('departureTime=10:30') ? { success: true, itineraries: [] } : found(trip('b', '10:35', '11:20')))(url) });
    setTime('future', '10:00');
    await searchFor();
    click('#plan-later');
    await settle();
    expect($('.planner-itinerary-card')).toBeNull();
    click('#plan-go-back');
    await settle();
    expect(asked(plans()[2]!)).toMatchObject({ departureTime: '10:00', departureDate: DAY });
    expect($('.planner-itinerary-card')).not.toBeNull();
    expect($('#plan-go-back')).toBeNull();
  });

  it('has nothing before now, nor around trips without times', async () => {
    await openPlan({ answer: plan(found(trip('a', '10:05', '10:50'))) });
    await searchFor();
    expect([$<HTMLButtonElement>('#plan-earlier').disabled, $<HTMLButtonElement>('#plan-later').disabled]).toEqual([true, false]);
    expect(laterThan([itinerary()], 'future', 0)).toBeNull();
    expect(soonerThan([itinerary()], 'future', 0)).toBeNull();
  });

  it('skips no trip, whatever the order of a full answer', () => {
    // The fifth is there for its few changes: between it and the others there are more.
    const five = [trip('a', '10:05', '10:50'), trip('b', '10:20', '11:05'), trip('c', '10:35', '11:20'), trip('d', '10:50', '11:35'), trip('e', '14:00', '15:00')];
    expect(dateAndHour(laterThan(five, 'future', momentOf(DAY, '10:00'))!).time).toBe('10:30');
    // The same trips again would be no step forward.
    expect(dateAndHour(laterThan([five[0]!], 'future', momentOf(DAY, '10:00'))!).time).toBe('10:01');
    expect(dateAndHour(soonerThan([five[0]!], 'arrive', momentOf(DAY, '10:50'))!).time).toBe('10:49');
  });

  it('says the day of a trip that is not of the day asked for', async () => {
    const next = '2026-12-23';
    await openPlan({ answer: plan(found(trip('a', '05:10', '06:00', {
      requestedDepartureAt: at('23:30'), arrivalAt: at('06:00', next), legs: [{ ...itinerary().legs[0]!, isRealTime: false, departureTime: '05:10', boardAt: at('05:10', next) }],
    }))) });
    setTime('future', '23:30');
    await searchFor();
    expect($('.planner-wait-badge').textContent).toContain('05:10 (Wednesday)');
    expect($('.journey-timeline').textContent).toContain('06:00 (Wednesday)');
  });
});

describe('what to do without', () => {
  it('leaves out kinds of transport, but never all', async () => {
    const { plans } = await openPlan({ answer: plan(found()) });
    const kind = (name: string) => $<HTMLButtonElement>(`[data-kind=${name}]`);
    click(kind('bus'));
    click(kind('tram'));
    expect([kind('bus').getAttribute('aria-pressed'), kind('train').getAttribute('aria-pressed')]).toEqual(['false', 'true']);
    await searchFor();
    expect(asked(plans()[0]!).without).toBe('bus,tram');
    expect($('.plan-asked-note').textContent).toContain('Without: Bus, Tram.');
    click(kind('metro'));
    expect(kind('train').disabled).toBe(true);
    click('#plan-clear-wishes');
    await settle();
    expect(asked(plans()[1]!)).not.toHaveProperty('without');
    expect(kind('bus').getAttribute('aria-pressed')).toBe('true');
  });

  it('leaves out a company, by its name', async () => {
    const { plans, fetch } = await openPlan({ answer: plan(found()) });
    expect(fetch).not.toHaveBeenCalled();
    click('#btn-toggle-secondary-options');
    await settle();
    const select = $<HTMLSelectElement>('#plan-without');
    expect([...select.options].map((o) => o.textContent)).toEqual(['Choose a company…', 'Empresa Plana', 'TMB']);
    select.value = 'empresa_plana';
    select.dispatchEvent(new Event('change', { bubbles: true }));
    flush();
    expect(select.value).toBe('');
    await searchFor();
    expect(asked(plans()[0]!).without).toBe('empresa_plana');
    expect($('.plan-asked-note').textContent).toContain('Without: Empresa Plana.');
    click('.planner-without-chip');
    expect($$('.planner-without-chip')).toHaveLength(0);
  });

  it('names a company as the server does', () => {
    expect(['Empresa Plana', 'Sagalés', 'TRAM · Trambaix', 'Bus municipal de Vandellòs i l\'Hospitalet de l\'Infant', 'ALSA (Alsina Graells)'].map(companySlug))
      .toEqual(['empresa_plana', 'sagales', 'tram_trambaix', 'bus_municipal_de_vandellos_i_l_hospitalet_de_l_infant', 'alsa_alsina_graells']);
    expect(companiesOf(catalog).map((c) => c.id)).toEqual(['empresa_plana', 'tmb']);
  });

  it('says of each ride what is known of its steps', async () => {
    const ride = (stepFree: NonNullable<Itinerary['legs'][0]['stepFree']>) => ({ ...itinerary().legs[0]!, stepFree });
    const { plans } = await openPlan({ answer: plan(found(itinerary({ legs: [
      ride({ from: 'yes', to: 'yes', vehicle: 'yes' }), ride({ from: 'unknown', to: 'unknown', vehicle: 'unknown' }), ride({ from: 'yes', to: 'partly', vehicle: 'unknown' }),
    ] }))) });
    $<HTMLInputElement>('#plan-step-free').click();
    flush();
    await searchFor();
    expect(asked(plans()[0]!).stepFree).toBe('1');
    expect($('.plan-asked-note').textContent).toContain('OpenStreetMap');
    expect($$('.planner-leg-steps').map((e) => e.textContent)).toEqual([
      'Step-free: both stops and the vehicle.', 'We don’t know if this is step-free.', 'Step-free: Rodalies, yes; Hospital, partly; vehicle, not known.',
    ]);
  });

  it('offers to search with everything when there is no way without it', async () => {
    const { plans } = await openPlan({ answer: plan({ success: true, itineraries: [] }) });
    click('[data-kind=bus]');
    await searchFor();
    expect($('.planner-state-card').textContent).toContain('Without: Bus.');
    click('#plan-clear-wishes');
    await settle();
    expect(asked(plans()[1]!)).not.toHaveProperty('without');
    expect($('.plan-asked-note')).toBeNull();
  });

  it('keeps them with a saved trip', async () => {
    const { plans } = await openPlan({ answer: plan(found()) });
    journeys.save({ query: 'A', name: 'A' }, { query: 'B', name: 'B' }, null, { departureDate: DAY, departureTime: '11:00', arriveBy: true, without: ['bus', '../x'], stepFree: true });
    const saved = journeys.listSaved()[0]!;
    expect(saved).toMatchObject({ arriveBy: true, without: ['bus'], stepFree: true });
    await searchFor();
    expect(journeys.listRecent()[0]).not.toHaveProperty('without');
    click('[data-kind=tram]');
    await searchFor();
    expect(journeys.listRecent()[0]!.without).toEqual(['tram']);
    expect(plans()).toHaveLength(2);
  });
});

describe('sharing', () => {
  const form: SearchForm = {
    from: { value: 'Casa', lat: '41.5', lon: '2.4' }, to: { value: 'Sants', stopId: '71801' }, preference: 'least_walking', timeMode: 'now', time: '09:00', date: DAY,
    walkingSpeed: '50', maxWalk: '900', without: ['bus', 'empresa_plana'], stepFree: true,
  };

  it('makes a link that says the whole search, a little before the trip leaves', () => {
    const late = trip('rail|a:R1:77:X:Y', '10:12', '10:50');
    Object.assign(late.legs[0]!, { isRealTime: true, delaySeconds: 420 });
    expect(parseTripLink(tripHash(form, late))).toEqual({
      from: { text: 'Casa', lat: '41.5', lon: '2.4' }, to: { text: 'Sants', stopId: '71801' }, timeMode: 'future', date: DAY, time: '09:58', preference: 'least_walking',
      maxWalk: '900', speed: '50', without: ['bus', 'empresa_plana'], stepFree: true, trip: 'rail|a:R1:77:X:Y', at: '10:05',
    });
    expect(parseTripLink(tripHash({ ...form, timeMode: 'arrive' }, late))).toMatchObject({ timeMode: 'arrive', date: DAY, time: '10:52', at: '10:05' });
  });

  it('finds the trip again, also after the operator has given it another number', () => {
    const link = parseTripLink('#from=A&to=B&trip=rail%7Ca%3AR1%3A77%3AX%3AY&at=10:05')!;
    const now = (id: string, from: string) => trip(id, from, '11:00');
    expect(linkedIndex([now('rail|a:R1:80:X:Y', '10:05'), now('rail|a:R1:77:X:Y', '10:05')], link)).toBe(1);
    expect(linkedIndex([now('rail|a:R1:81:X:Y', '09:35'), now('rail|a:R1:80:X:Y', '10:05')], link)).toBe(1);
    expect(linkedIndex([now('rail|a:R1:80:X:Z', '10:05'), now('rail|a:R1:77:X:Y', '11:05')], link)).toBe(-1);
    expect(linkedIndex([now('x', '10:05')], { ...link, trip: '' })).toBe(0);
    expect(linkedIndex([now('rail|f:RL2:9|8:X:Y', '10:05')], { ...link, trip: 'rail|f:RL2:7|6:X:Y' })).toBe(0); // FGC's trips have a "|"
    // The server says which one it is, however it is called now.
    expect(linkedIndex([now('x', '10:05'), { ...now('y', '10:09'), linked: true }], link)).toBe(1);
  });

  it('copies the link of the trip whose button was pressed', async () => {
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    await openPlan({ answer: plan(found(trip('a', '10:05', '10:50'), trip('b', '10:35', '11:20'))) });
    await searchFor();
    click($$('.plan-share')[1]!);
    await settle(200);
    const url = new URL(String((writeText.mock.calls as unknown[][])[0]![0]));
    expect(url.pathname).toBe('/plan');
    expect(parseTripLink(url.hash)).toMatchObject({ from: { text: 'Rodalies' }, to: { text: 'Hospital' }, trip: 'b', at: '10:35', date: DAY, time: '10:28' });
    expect(announced()).toContain('Link copied');
    // Sharing is not choosing.
    expect($('.plan-itinerary-active').getAttribute('data-itinerary-index')).toBe('0');
  });

  it('opens the whole search of a link, and says when its trip is gone', async () => {
    const hash = '#from=Casa&fromLat=41.5&fromLon=2.4&to=Sants&toStop=71801&arrivalDate=2026-12-22&arrivalTime=11:00&walkingSpeed=50&without=tram&stepFree=1&trip=gone&at=10:05';
    const { plans } = await openPlan({ search: hash, answer: plan(found(trip('a', '10:05', '10:50'))) });
    expect(asked(plans()[0]!)).toMatchObject({ from: 'Casa', to: '71801', arrivalTime: '11:00', arrivalDate: DAY, walkingSpeed: '50', without: 'tram', stepFree: '1', trip: 'gone', tripAt: '10:05' });
    expect([origin().value, dest().value]).toEqual(['Casa', 'Sants']);
    expect($('#btn-time-arrive').classList).toContain('active');
    expect($('.plan-trip-note').textContent).toContain('no longer there');
    // Another one pasted in the same tab, after choosing otherwise here.
    click('[data-pref=direct_only]');
    $<HTMLInputElement>('#plan-max-walk').value = '300';
    await settle();
    const before = plans().length;
    window.history.replaceState({}, '', '/plan#from=Casa&to=Vic');
    window.dispatchEvent(new Event('hashchange'));
    await settle();
    expect(asked(plans()[before]!)).toMatchObject({ to: 'Vic', preference: 'fastest', maxWalkingDistance: '2000', walkingSpeed: '80' });
    expect(asked(plans()[before]!)).not.toHaveProperty('without');
    expect($('.plan-trip-note')).toBeNull();
  });
});
