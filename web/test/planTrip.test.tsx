/** /plan: the time to change, what comes next, and the chosen trip followed on its way. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Itinerary, PlanConnection, PlanLive } from '../src/shared/api/plan';
import { liveUrl } from '../src/pages/plan/follow';
import { guideSteps } from '../src/pages/plan/guide';
import { reply } from './helpers';
import { $, $$, announced, click, close, found, itinerary, map, openPlan, origin, reset, searchFor, settle } from './planHarness';

vi.mock('../src/map/itineraryMap', async () => (await import('./planHarness')).mapModule);

const NOW = Date.parse('2026-12-22T08:00:00Z'); // 9:00 in Madrid
const at = (minutes: number) => new Date(NOW + minutes * 60000).toISOString();

const change = (over: Partial<PlanConnection> = {}): PlanConnection => ({ walk: null, minutes: 8, seconds: 480, needSeconds: 180, atRisk: false, ...over });

/** R1 leaves in `leaves` minutes, takes ten, and the bus leaves eight later. */
function trip(leaves: number, over: Partial<Itinerary> = {}): Itinerary {
  const base = itinerary().legs[0]!;
  return itinerary({
    id: `trip${leaves}`,
    type: 'transfer',
    arrivalAt: at(leaves + 40),
    legs: [
      { ...base, agencyId: 'renfe_rodalies', tripId: 'T1', lineCode: 'R1', boardAt: at(leaves), alightAt: at(leaves + 10), delayMinutes: 2, delaySeconds: 100, departureTime: '09:05', toStop: { id: 'X', name: 'Sants', lat: 41.379, lon: 2.14 } },
      { ...base, agencyId: 'gencat_bus', tripId: 'T2', lineCode: 'e1', boardAt: at(leaves + 18), alightAt: at(leaves + 40), isRealTime: false, departureTime: '09:23', fromStop: { id: 'Y', name: 'Sants Bus' } },
    ],
    connections: [change()],
    ...over,
  });
}

const live = (over: Partial<PlanLive> = {}): PlanLive => ({
  success: true,
  legs: [
    { boardAt: at(5), alightAt: at(15), isRealTime: true, delayMinutes: 2, canceled: false },
    { boardAt: at(23), alightAt: at(45), isRealTime: false, delayMinutes: 0, canceled: false },
  ],
  connections: [change()],
  canceled: false,
  missed: false,
  ...over,
});

beforeEach(reset);
afterEach(() => {
  close();
  vi.useRealTimers();
});

/** The page with these routes, and how the trip goes answered by `state.live`. */
async function open(...routes: Itinerary[]) {
  const state = { live: live(), routes };
  const asked: string[] = [];
  const page = await openPlan({
    answer: (url) => {
      asked.push(url);
      return url.startsWith('/api/plan/live') ? reply(state.live) : reply(found(...state.routes));
    },
  });
  vi.setSystemTime(NOW);
  await searchFor();
  return { ...page, state, asked, lives: () => asked.filter((url) => url.startsWith('/api/plan/live')) };
}

describe('a change', () => {
  it('says how long there is, its own walk, and not that of the first one', async () => {
    const walk = { distanceMeters: 240, walkingMinutes: 3, approximate: true };
    const base = trip(5);
    await open({ ...base, legs: [...base.legs, base.legs[1]!], transferWalk: walk, connections: [change({ walk }), change({ minutes: 12 })] });
    const changes = $$('.planner-change');
    expect(changes.map((el) => el.querySelector('.planner-change-time')!.textContent)).toEqual(['8 min to change', '12 min to change']);
    expect(changes.map((el) => el.textContent.includes('240 m'))).toEqual([true, false]);
    expect($$('.planner-change-next')).toHaveLength(0);
  });

  it('is none when the same bus goes on: nobody is told to get off', async () => {
    const base = trip(5, { type: 'direct' });
    const legs = [base.legs[0]!, { ...base.legs[1]!, staysOn: true, stopsCount: 1, destination: 'Rodalies' }];
    await open({ ...base, legs });
    const flow = $('.planner-legs-flow').textContent!;
    expect(flow).toContain('Don’t get off at Sants Bus: it is nearly always the same bus that goes on towards Rodalies.');
    expect(flow).toContain('3 stops, ~12 min');
    expect(flow).not.toContain('to change');
    expect(flow).not.toContain('Sants (');
    expect($('.planner-tag-direct')).toBeTruthy();
    expect(guideSteps({ ...base, legs }).map((s) => s.type)).toEqual(['board', 'stay', 'ride']);
    click('.btn-start-guided-nav');
    await settle();
    click('#btn-nav-next');
    expect($('.nav-step-title').textContent).toBe('Stay on the bus');
    const asked = JSON.parse(new URL(liveUrl({ ...base, legs })!, 'http://x').searchParams.get('trip')!) as { staysOn?: boolean }[];
    expect(asked.map((ride) => ride.staysOn)).toEqual([undefined, true]);
  });

  it('at risk: how late the ride is and what to take instead', async () => {
    await open(trip(5, { connections: [change({ minutes: 4, atRisk: true, lateMinutes: 3, next: { lineCode: 'e2', departAt: at(60), arrivalAt: at(90) } })] }));
    expect($('.planner-change.is-risk').textContent).toBe('Tight change: you have 4 min and R1 is 3 min late.If you miss it: e2 at 10:00, arriving at 10:30.');
  });

  it('at risk with nothing after it says so', async () => {
    await open(trip(5, { connections: [change({ minutes: 4, atRisk: true, lateMinutes: 3, next: null })] }));
    expect($('.planner-change-next').textContent).toContain('no other option');
  });

  it('at risk without having looked for another does not say that there is none', async () => {
    await open(trip(5, { connections: [change({ minutes: 4, atRisk: true, lateMinutes: 3 })] }));
    expect($('.planner-change.is-risk')).toBeTruthy();
    expect($$('.planner-change-next')).toHaveLength(0);
  });

  it('the guide walks to each ride by its own walk', () => {
    const walk = { distanceMeters: 240, walkingMinutes: 3 };
    const base = trip(5);
    const steps = guideSteps({ ...base, legs: [...base.legs, base.legs[1]!], transferWalk: walk, connections: [change(), change({ walk })] });
    expect(steps.map((s) => s.type)).toEqual(['board', 'ride', 'board', 'ride', 'transfer', 'board', 'ride']);
  });
});

describe('what comes after', () => {
  it('the next one and the last of the day', async () => {
    await open(trip(5, { nextOne: { departAt: at(35), arrivalAt: at(75) }, lastOne: { departAt: at(700), arrivalAt: at(740) } }));
    expect($('.planner-around').textContent).toBe('The next one leaves at 09:35 and arrives at 10:15. The last one of the day leaves at 20:40.');
  });

  it('the last one says so, with the day of the next', async () => {
    await open(trip(5, { isLast: true, lastOne: { departAt: at(5), arrivalAt: at(45) }, nextOne: { departAt: at(24 * 60), arrivalAt: at(24 * 60 + 40) } }));
    expect($('.planner-around').textContent).toBe('This is the last one of the day. The next one leaves at 09:00 (Wednesday) and arrives at 09:40.');
  });
});

describe('the chosen trip', () => {
  it('stays when it leaves, with its times of now', async () => {
    const page = await open(trip(5));
    click('.planner-itinerary-card');
    page.state.routes = [trip(50)];
    page.state.live = live({ legs: [live().legs[0]!, { ...live().legs[1]!, boardAt: at(25), isRealTime: true, delayMinutes: 2 }] });
    vi.setSystemTime(NOW + 6 * 60000);
    await settle(30000);
    expect(page.lives()).toHaveLength(1);
    // The timetable's times are asked, not the late ones.
    expect(JSON.parse(new URL(page.lives()[0]!, 'http://x').searchParams.get('trip')!)[0]).toMatchObject({ tripId: 'T1', boardAt: new Date(NOW + 200000).toISOString() });
    expect($('.plan-trip-note').textContent).toContain('Left at 09:05');
    expect($$('.planner-leg-header .is-live')[1]!.textContent).toContain('09:25');
    expect($$('.planner-itinerary-card')).toHaveLength(1);
  });

  it('stays while one walks to its first stop, though no search finds it any more', async () => {
    const page = await open(trip(15, { walkToFirstStop: { distanceMeters: 800, walkingMinutes: 10, durationSeconds: 600 } }));
    click('.planner-itinerary-card');
    page.state.routes = [trip(50)];
    page.state.live = live({ legs: [{ ...live().legs[0]!, boardAt: at(15), alightAt: at(25) }, { ...live().legs[1]!, boardAt: at(33), alightAt: at(55) }] });
    vi.setSystemTime(NOW + 6 * 60000);
    await settle(30000);
    expect(page.lives()).toHaveLength(1);
    expect($$('.plan-refresh-notice, .plan-trip-note')).toHaveLength(0);
    expect($$('.planner-change')).toHaveLength(1);
  });

  it('one that leaves in hours is left alone until an hour before, and followed to the end', async () => {
    const page = await open(trip(300));
    click('.planner-itinerary-card');
    await settle(16 * 60000);
    const asked = page.asked.length;
    await settle(3 * 3600000);
    expect(page.asked.length).toBe(asked);
    await settle(45 * 60000);
    expect(page.asked.length).toBeGreaterThan(asked);
    page.state.live = live({ legs: [{ ...live().legs[0]!, boardAt: at(300), alightAt: at(310) }, { ...live().legs[1]!, boardAt: at(318), alightAt: at(340) }] });
    await settle(70 * 60000);
    expect($('.plan-trip-note').textContent).toContain('Left at 14:00');
  });

  it('of the city buses, whose rides name no operator, is followed too', async () => {
    const page = await open(itinerary({ id: 'city', legs: [{ ...itinerary().legs[0]!, boardAt: at(5), alightAt: at(15) }] }));
    click('.planner-itinerary-card');
    vi.setSystemTime(NOW + 6 * 60000);
    await settle(30000);
    expect(JSON.parse(new URL(page.lives()[0]!, 'http://x').searchParams.get('trip')!)[0]).toMatchObject({ agencyId: 'mataro' });
  });

  it('a list nobody touched goes on to the next departures', async () => {
    const page = await open(trip(5));
    page.state.routes = [trip(50)];
    vi.setSystemTime(NOW + 6 * 60000);
    await settle(30000);
    expect($$('.planner-change')).toHaveLength(1);
    expect($$('.plan-trip-note .btn')).toHaveLength(0);
  });

  it('a missed change is said, and searched again from there at the time one gets there', async () => {
    const page = await open(trip(5));
    click('.planner-itinerary-card');
    vi.setSystemTime(NOW + 6 * 60000);
    page.state.live = live({ missed: true, legs: [{ ...live().legs[0]!, alightAt: at(26) }, live().legs[1]!], connections: [change({ minutes: 0, seconds: -180, atRisk: true, lateMinutes: 11, missed: true })] });
    await settle(30000);
    await settle(200);
    expect($('.plan-trip-note.is-trouble').textContent).toContain('You miss the change at Sants Bus: e1 leaves before you get there.');
    expect(announced()).toContain('You miss the change');
    expect($('.planner-change.is-missed').textContent).toContain('You will not make it: e1 leaves at 09:23.');
    click('.plan-trip-note .btn');
    await settle();
    const url = new URL(page.plans().at(-1)![0], 'http://x').searchParams;
    expect([url.get('from'), url.get('fromLat'), url.get('departureTime'), url.get('departureDate')]).toEqual(['Sants', '41.379', '09:26', '2026-12-22']);
    expect(origin().value).toBe('Sants');
  });

  it('a trip cancelled before it leaves is gone from the list, and the page says why', async () => {
    const page = await open(trip(20), trip(30));
    click($$('.planner-itinerary-card')[1]!);
    page.state.routes = [trip(20)];
    page.state.live = live({ canceled: true, legs: [{ ...live().legs[0]!, canceled: true }, live().legs[1]!] });
    await settle(30000);
    await settle();
    expect($('.plan-refresh-notice').textContent).toBe('R1 at 09:05 has been cancelled. Pick another option.');
    expect($$('.planner-itinerary-card')).toHaveLength(1);
  });

  it('is not drawn again while nothing changes', async () => {
    const page = await open(trip(5));
    click('.planner-itinerary-card');
    vi.setSystemTime(NOW + 6 * 60000);
    await settle(30000);
    map.render.mockClear();
    const note = $('.plan-trip-note');
    await settle(120000);
    expect(page.lives().length).toBeGreaterThan(1);
    expect($('.plan-trip-note')).toBe(note);
    expect(map.render).not.toHaveBeenCalled();
  });
});
