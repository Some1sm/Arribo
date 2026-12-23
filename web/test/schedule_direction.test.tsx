/** The timetable opens on the direction of the page, whatever numbers the timetable uses. */
import { describe, expect, it } from 'vitest';
import type { LineData } from '../src/shared/api/line';
import type { LineSchedule } from '../src/shared/api/schedule';
import { matchDirection } from '../src/pages/home/line/schedule/direction';
import { $, open, server, settle, stop, STOPS, useHomeCards } from './home_cards';

useHomeCards();

const day = { weekday: { times: ['08:00'], count: 1 } };
const back = [...STOPS].reverse();
const direction = (id: string, stops = STOPS) => ({ direction: id, name: `Cap a ${id}`, stops: stops.map((s) => ({ id: s.id!, name: s.name })), days: day });
/** The town's answers: the page counts 0 and 1, the timetable names the routes, in either order. */
const view = (dir: string, stops = STOPS): LineData => ({
  code: 'L1', name: 'Circular', direction: dir, stops, activeBuses: [],
  directions: [{ dirId: '0', routeId: '12' }, { dirId: '1', routeId: '11' }],
});
const selected = () => $<HTMLSelectElement>('#sched-dir-select').value;

describe('timetable direction', () => {
  for (const [dir, route, order] of [['0', '12', ['11', '12']], ['1', '11', ['11', '12']], ['1', '11', ['12', '11']]] as const) {
    it(`opens route ${route} for the page's direction ${dir}, listed ${order.join(', ')}`, async () => {
      server.schedule = { directions: order.map((id) => direction(id)), todayDayType: 'weekday' };
      await open(view(dir), dir);
      await settle();
      expect(selected()).toBe(route);
    });
  }

  const other: LineSchedule = { directions: [direction('0', back), direction('1')] };

  it('goes by the order of the stops when the other feed numbers them the other way', () => {
    expect(matchDirection(other, { directions: [{ dirId: '0' }] }, '0', STOPS)).toBe('1');
    expect(matchDirection(other, {}, '1', back)).toBe('0');
  });

  it('goes by the names when the other feed has other stop ids', () => {
    const renamed = STOPS.map((s, i) => stop(i + 1, { id: `other-${i}`, name: s.name.toUpperCase() }));
    expect(matchDirection(other, {}, '0', renamed)).toBe('1');
  });

  it('falls back to the same number, and else says nothing', () => {
    expect(matchDirection(other, {}, '1', [])).toBe('1');
    expect(matchDirection(other, {}, '7', [])).toBeNull();
  });
});
