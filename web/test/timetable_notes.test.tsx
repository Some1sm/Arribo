/** What the pages say when a published timetable has ended or has nothing for a day. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { timetablePanel } from '../src/pages/dades/health/timetables';
import { namespaces } from '../src/pages/dades/Page';
import type { TimetableHealth } from '../src/shared/api/analytics';
import type { ServiceToday } from '../src/shared/api/service';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { ServiceNote, whyNone } from '../src/shared/ui/ServiceNote';
import { StopNotices } from '../src/shared/ui/StopNotices';

vi.mock('../src/map/gapsMap', () => ({ createGapsMap: () => ({}) }));

let dispose: (() => void) | undefined;
beforeEach(async () => {
  document.body.innerHTML = '';
  await initI18n(namespaces);
  await setLang('en');
});
afterEach(async () => {
  dispose?.();
  dispose = undefined;
  await setLang('ca');
});

function note(of: ServiceToday | null): string[] {
  dispose?.();
  document.body.innerHTML = '';
  dispose = render(() => <ServiceNote of={of} />, document.body);
  flush();
  return [...document.querySelectorAll('.service-note')].map((e) => e.textContent!);
}

describe('the note of a line', () => {
  it('keeps apart no service, a timetable that ended and one without data', () => {
    expect(note(null)).toEqual([]);
    expect(note({})).toEqual([]);
    expect(note({ noServiceToday: { next: null } })).toEqual(['This line does not call at this stop today.']);
    expect(note({ noServiceToday: { next: null, ended: '2026-12-28' } })[0]).toMatch(/^The published timetable of this line ended on .*28.*2026\.$/);
    expect(note({ timetableMissing: true })).toEqual(['The published timetable has no data for this day: we do not know what runs.']);
    expect(note({ timetableGap: true })).toEqual(['The published timetable has no data for this day: these are another day’s times.']);
  });

  it('says what Mataró’s timetable cannot know', () => {
    expect(note({ holiday: { kind: 'season' } })).toEqual(['The operator has not published this summer’s dates yet: these are the winter times.']);
    expect(note({ holiday: { kind: 'early' } })[0]).toContain('we do not have the times');
    expect(note({ holiday: { kind: 'endsEarly' } })[0]).toContain('leave earlier today than this timetable says');
  });

  it('says what an operator says of its trains and of a stop, with its words and a safe link', () => {
    expect(note({ holiday: { kind: 'section', url: 'https://x.example/n' } })[0]).toContain('has no trains');
    dispose!();
    document.body.innerHTML = '';
    dispose = render(() => (
      <StopNotices named list={[
        { kind: 'closed', stopName: 'Pl Major', title: 'Tall', text: 'Obres<br>al carrer', lang: 'ca', url: 'ftp://x.example/n' },
        { kind: 'moved', title: 'Trasllat', url: 'https://x.example/n' },
        { kind: 'affected' },
      ]} />
    ), document.body);
    flush();
    const notes = [...document.querySelectorAll('.service-note')];
    const says = ['Pl Major: The operator says this stop is closed.', 'The operator says this stop has moved.', 'There is an operator’s notice that may affect this stop.'];
    notes.forEach((e, i) => expect(e.textContent!.startsWith(says[i]!)).toBe(true));
    expect(notes).toHaveLength(3);
    expect([notes[0]!.querySelector('p')!.textContent, notes[0]!.querySelector('p')!.lang, notes[0]!.querySelector('a')]).toEqual(['Obres\nal carrer', 'ca', null]);
    expect(notes[1]!.querySelector('a')!.href).toBe('https://x.example/n');
    expect(notes[2]!.querySelector('details')).toBeNull();
  });

  it('gives the big card a reason only when there are no times', () => {
    expect(whyNone({ timetableMissing: true })).toContain('we do not know');
    expect(whyNone({ sourceDown: true })).toContain('That does not mean none is coming');
    expect(whyNone({ timetableGap: true })).toBe('');
    expect(whyNone({ calendarExpired: true })).toBe('');
    expect(whyNone(undefined)).toBe('');
  });
});

describe('the list of published timetables', () => {
  const feed = (over: Partial<TimetableHealth>): TimetableHealth => ({ agencyId: 'x', name: 'X', status: 'ok', effectiveEndDate: '2027-08-17', daysRemaining: 200, ...over });
  const notes = (over: Partial<TimetableHealth>) => timetablePanel([feed(over)])!.items.flatMap((i) => i.notes);

  it('says nothing of the ones that are right', () => {
    expect(timetablePanel(null)).toBeNull();
    expect(timetablePanel([])).toBeNull();
    const panel = timetablePanel([feed({}), feed({})])!;
    expect(panel.items).toEqual([]);
    expect(panel.summary).toEqual({ tone: 'ok', text: 'All 2 timetables have service for the next 60 days.' });
  });

  it('puts the ended ones first and counts the warnings', () => {
    const panel = timetablePanel([
      feed({ name: 'A' }),
      feed({ name: 'B', status: 'expiring_soon', effectiveEndDate: '2027-01-04', daysRemaining: 2 }),
      feed({ name: 'C', status: 'expired', effectiveEndDate: '2026-05-11' }),
    ])!;
    expect(panel.items.map((i) => [i.title, i.tone, i.badgeText])).toEqual([['C', 'bad', 'Ended'], ['B', 'warn', 'Attention']]);
    expect(panel.items[1]!.notes).toEqual([{ what: expect.stringMatching(/^It ends on .*4 Jan.* \(in 2 days\)\.$/) }]);
    expect(panel.summary).toEqual({ tone: 'bad', text: '2 of 3 timetables with warnings' });
  });

  it('names the network, the lines and at most three days', () => {
    const dates = ['2027-01-02', '2027-01-09', '2027-01-16', '2027-01-23', '2027-01-30'];
    expect(notes({ name: 'TMB Metro i Bus', holes: [{ kind: 'none', mode: 'bus', company: 'TMB', lines: 97, dates }] })).toEqual([
      { what: 'No buses', who: '97 lines', days: expect.stringMatching(/^[^·]*2 Jan · [^·]*9 Jan · [^·]*16 Jan and 2 more days$/) },
    ]);
    expect(notes({ holes: [{ kind: 'few', mode: 'train', company: 'Company', lines: 1, dates: ['2027-01-04'] }] })).toEqual([
      { what: 'Less than half of the usual trains', who: 'Company · 1 line', days: expect.stringMatching(/4 Jan$/) },
    ]);
    expect(notes({ kept: { since: '2026-12-22', reason: 'lines', lines: 40, newLines: 12 } })).toEqual([{ what: expect.stringContaining('12 lines, we had 40') }]);
    expect(notes({ kept: { since: '2026-12-22', reason: 'cutover', lines: 19, newLines: 21 } })).toEqual([{ what: expect.stringContaining('from the operator’s website') }]);
    expect(notes({ linesEnding: [{ date: '2026-12-31', lines: ['FIG-L1', 'FIG-L4'] }] })).toEqual([
      { what: expect.stringMatching(/^Lines whose timetable ends on .*31 Dec$/), lines: ['FIG-L1', 'FIG-L4'] },
    ]);
  });
});
