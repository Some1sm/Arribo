/** Ported from departure_renderer and the ETA parts of app_alerts_eta_alarms. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { departureModel, type BoardDeparture } from '../src/pages/home/line/panel/departureModel';
import { DepartureRows } from '../src/pages/home/line/panel/DepartureRows';
import { decodeHtml, isDisruptionActive, lineWarnings } from '../src/pages/home/line/panel/disruptions';
import { etaModel, type Segment } from '../src/pages/home/line/panel/etaModel';
import { nextRunning } from '../src/pages/home/line/panel/station';
import { namespaces } from '../src/pages/home/Page';
import { initI18n, setLang } from '../src/shared/i18n/runtime';

let dispose: (() => void) | undefined;
beforeEach(async () => {
  document.body.innerHTML = '';
  await initI18n(namespaces);
  await setLang('en');
});
afterEach(() => {
  dispose?.();
  dispose = undefined;
});

const deps: BoardDeparture[] = [
  { lineId: 'L1', departureTime: '12:05', scheduledTime: '12:00', minutesAway: 3, delayMins: 5, delayStatus: 'delayed', isRealTime: true, vehicleId: 'BUS_42', destination: 'Cap a Hospital de Mataró' },
  { lineId: 'L1', departureTime: '12:20', scheduledTime: '12:18', minutesAway: 18, delayMins: 2, isEstimated: true, delaySource: 'upstream_propagated', destination: 'Cirera' },
  { lineId: 'L1', departureTime: '12:40', minutesAway: 38, isCancelled: true, destination: 'Parc Central' },
];
const bus = { vehicleId: 'BUS_42', lat: 41.54, lon: 2.44 };

/** A bus whose trip we know by its GPS: our own time, next to the timetable's. */
it('says a time worked out from GPS is ours, and keeps the timetable next to it', () => {
  const m = departureModel({ lineId: 'e1', departureTime: '12:07', scheduledTime: '12:03', aimedIso: '2026-12-24T12:03:00Z', minutesAway: 5, delayMins: 4, delayStatus: 'delayed', isRealTime: false, isEstimated: true, delaySource: 'gps', vehicleId: 'B' }, { index: 1 });
  expect(m.note).toEqual({ text: '⚡ Estimated from where the bus is · Timetable: ', strong: '12:03' });
  expect(m.pill.text).toContain('4');
  expect(m.noteTitle).toContain('not the operator');
});

function rows(list: BoardDeparture[], extra: { destinations?: boolean; lineBadge?: boolean; lineId?: string } = {}) {
  dispose?.();
  document.body.innerHTML = '';
  dispose = render(() => (
    <DepartureRows
      departures={list}
      destinations={extra.destinations ?? false}
      lineBadge={extra.lineBadge ?? false}
      lineId={extra.lineId}
      resolve={(d) => (d.vehicleId === 'BUS_42' ? bus : null)}
    />
  ), document.body);
  flush();
  return [...document.querySelectorAll<HTMLElement>('.departure-item')];
}

describe('departure rows', () => {
  it('says how late the line usually is, but not next to a live time or a cancelled trip', () => {
    const dep: BoardDeparture = { lineId: 'R1', departureTime: '08:10', minutesAway: 20, usualDelayMins: 6 };
    const usual = (d: BoardDeparture) => rows([d])[0]!.querySelector('.dep-usual-late')?.textContent;
    expect(usual(dep)).toBe('usually +6 min late');
    expect(usual({ ...dep, isRealTime: true })).toBeUndefined();
    expect(usual({ ...dep, isEstimated: true })).toBeUndefined();
    expect(usual({ ...dep, isCancelled: true })).toBeUndefined();
    expect(usual({ ...dep, usualDelayMins: null })).toBeUndefined();
  });

  it('both boards share their markup; badge and destinations are the only differences', () => {
    const board = rows(deps).map((r) => r.outerHTML);
    const dialog = rows(deps, { lineBadge: true, destinations: true });
    expect(dialog[0]!.querySelector('.line-badge-sm')?.textContent).toBe('L1');
    expect(dialog[0]!.querySelector('.dep-dest')).not.toBeNull();
    expect(board.join('')).not.toContain('dep-dest');
    const stripped = dialog.map((r) => {
      r.querySelector('.dep-dest')?.remove();
      return r.outerHTML;
    });
    expect(stripped).toEqual(board);
  });

  it('the label falls back to the open line, and a departure without a line has no badge', () => {
    const plain = { departureTime: '14:10', minutesAway: 5, destination: 'Cerdanyola' };
    expect(rows([plain], { lineId: 'L3' })[0]!.getAttribute('aria-label')).toContain('L3');
    const dialog = rows([plain], { lineBadge: true, destinations: true })[0]!;
    expect(dialog.getAttribute('aria-label')).not.toContain('L3');
    expect(dialog.querySelector('.line-badge-sm')).toBeNull();
  });

  it('puts feed text in as text, and keeps the pill class to a safe word', () => {
    const evil = '"><img src=x onerror=alert(1)>';
    rows([{ departureTime: evil, scheduledTime: evil, destination: evil, lineId: evil, delayStatus: evil, isRealTime: true, minutesAway: 4 }], { lineBadge: true, destinations: true });
    expect(document.querySelector('img')).toBeNull();
    expect(document.querySelector('.dep-delay-pill')!.className).toBe('dep-delay-pill scheduled');
  });

  it('a regulating departure past midnight keeps arrival before departure', () => {
    const model = departureModel({ arrivalTime: '23:55', departureTime: '00:05', minutesAway: 12, isRegulating: true }, { index: 0 });
    expect(model.clock).toBe('00:05');
    expect(model.note.text).toContain('10');
  });

  it('a pause that only the timetable plans is not a bus seen waiting', () => {
    const planned = departureModel({ arrivalTime: '09:54', departureTime: '09:59', minutesAway: 0, arrivalMinutesAway: -5, isRegulating: true, isTerminalLayover: true, isRealTime: false }, { index: 1 });
    expect(planned.regulating).toBeNull();
    expect(planned.pill).toEqual(departureModel({ departureTime: '09:59', minutesAway: 0, isRealTime: false }, { index: 1 }).pill);
    const seen = departureModel({ arrivalTime: '09:54', departureTime: '09:59', minutesAway: 0, arrivalMinutesAway: -5, isRegulating: true, isRealTime: true }, { index: 1 });
    expect(seen.regulating).not.toBeNull();
  });

  it('a departure is never shown earlier than its arrival', () => {
    const model = departureModel({ arrivalTime: '14:05', departureTime: '14:00', minutesAway: 3 }, { index: 0 });
    expect(model.clock).toBe('14:05');
  });

  it('cancelled wins over every other state', () => {
    const model = departureModel({ departureTime: '12:00', scheduledTime: '11:50', minutesAway: 3, isCancelled: true, isRegulating: true, delayStatus: 'delayed', isRealTime: true }, { index: 0 });
    expect(model.pill).toMatchObject({ class: 'cancelled', text: 'Cancelled' });
    expect(model.tag).toBeNull();
    expect(model.note.strong).toBeUndefined();
  });

  it('a trip nobody sees is not counted down nor shown as the next one', () => {
    const dep: BoardDeparture = { lineId: '1', departureTime: '18:20', scheduledTime: '18:20', minutesAway: 1, isToday: true, isRealTime: false, delayStatus: 'scheduled', notSeen: true };
    const [row] = rows([dep]);
    expect(row!.textContent).toContain('18:20');
    expect(row!.textContent).not.toContain('1 min');
    expect(row!.querySelector('.dep-delay-pill')?.textContent).toBe('Not seen');
    expect(row!.textContent).toContain('it may not come');
    expect(row!.classList.contains('highlight-next')).toBe(false);

    const next: BoardDeparture = { departureTime: '18:33', minutesAway: 14 };
    expect(nextRunning([dep, { ...next, isCancelled: true }, next])).toBe(next);
    expect(nextRunning([dep])).toBe(dep);
    expect(etaModel(dep)).toMatchObject({ big: '18:20', pill: { class: 'scheduled', text: 'Not seen' } });
  });

  it('an unknown delay is never "on time"', () => {
    for (const extra of [{ delayMins: null }, { delayDiscarded: true }]) {
      const model = departureModel({ departureTime: '12:00', minutesAway: 3, isRealTime: true, ...extra }, { index: 1 });
      expect(model.pill.text.toLowerCase()).not.toContain('on time');
    }
  });

  it('a row with a vehicle is a button: click and Enter go to it, one without is not', () => {
    // On a phone, going to it brings the page back up to the map.
    const scroll = vi.fn();
    vi.stubGlobal('scrollTo', scroll);
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 1080px)' }));
    document.body.className = 'is-active-line-view';
    document.body.innerHTML = '';
    const [first, second] = rows(deps);
    expect(first!.getAttribute('role')).toBe('button');
    expect(first!.getAttribute('tabindex')).toBe('0');
    expect(second!.getAttribute('role')).toBe('group');
    expect(second!.hasAttribute('tabindex')).toBe(false);
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')));
    first!.click();
    first!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    second!.click();
    expect(scroll).toHaveBeenCalledTimes(2);
    expect(scroll).toHaveBeenLastCalledWith(expect.objectContaining({ top: 0 }));
    document.body.className = '';
    vi.unstubAllGlobals();
  });
});

const text = (parts: Segment[]): string => parts.map((p) => (typeof p === 'string' ? p : 'strong' in p ? p.strong : text(p.parts))).join('');

describe('target countdown', () => {
  it('empty, tomorrow morning and first service today', () => {
    expect(etaModel(null)).toMatchObject({ empty: true, pill: { class: 'scheduled' } });
    const tomorrow = etaModel({ departureTime: '06:15', isToday: false, isFirstOfDay: true });
    expect(tomorrow.big).toBe('🌅 06:15');
    expect(tomorrow.pill.class).toBe('scheduled');
    expect(etaModel({ departureTime: '07:00', isToday: true, isFirstOfDay: true, minutesAway: 200 }).big).toBe('🌅 07:00');
  });

  it('delayed: imminent, the official time named and no "retard" in the pill', () => {
    const m = etaModel({ departureTime: '12:05', aimedIso: '2026-09-05T12:00:00', minutesAway: 0, isRealTime: true, delayStatus: 'delayed', delayBadgeText: '+5 min retard' });
    expect(m.big).toBe('Imminent');
    expect(m.clock.some((p) => typeof p === 'object' && 'class' in p && p.class === 'eta-sched-tag')).toBe(true);
    expect(m.pill.class).toBe('delayed');
    expect(m.pill.text).toContain('+5 min');
    expect(m.pill.text).not.toContain('retard');
  });

  it('live only while fresh', () => {
    const base = { departureTime: '12:04', minutesAway: 4, isRealTime: true };
    expect(etaModel({ ...base, freshness: { fetchedAt: Date.now() } }).pill.class).toBe('live');
    expect(etaModel({ ...base, stale: true }).pill.class).toBe('estimated');
  });

  it('regulating, early and timetable-only', () => {
    const regulating = etaModel({ departureTime: '14:00', arrivalTime: '14:05', minutesAway: 1, isRegulating: true });
    expect(regulating.big).toBe('1 min');
    expect(regulating.pill.class).toBe('regulating');
    expect(text(regulating.clock)).toContain('14:00');
    const early = etaModel({ departureTime: '12:00', minutesAway: 5, delayStatus: 'early', delayBadgeText: '-2 min avançat' });
    expect(early.pill.class).toBe('early');
    expect(early.pill.text).toContain('2 min early');
    expect(early.pill.text).not.toContain('avançat');
    expect(etaModel({ departureTime: '12:00', minutesAway: 5 }).pill.class).toBe('scheduled');
  });
});

describe('notices', () => {
  const now = new Date(2026, 8, 5, 14, 0, 0).getTime();
  const active = (title: string, description = '') => isDisruptionActive({ title, description }, now);

  it('expiry fields, open-ended wording, ranges, dates and the last hour named', () => {
    expect(isDisruptionActive(null, now)).toBe(false);
    expect(isDisruptionActive({ title: 'Notice', active: false }, now)).toBe(false);
    expect(isDisruptionActive({ title: 'Past', expiresAt: new Date(2026, 8, 5, 13, 59).toISOString() }, now)).toBe(false);
    expect(isDisruptionActive({ title: 'Future', expiresAt: new Date(2026, 8, 5, 14, 1).toISOString() }, now)).toBe(true);
    expect(isDisruptionActive({ title: 'Invalid exp', expiresAt: 'not-a-date' }, now)).toBe(true);
    expect(active('Des del 01/09/2026 fins nou avís')).toBe(true);
    expect(active('Obres', 'Tall 01/09/2026 fins a nou avis')).toBe(true);
    expect(active('Desvío 01/09/2026', 'Hasta nuevo aviso')).toBe(true);
    expect(active('Del 01/09 al 05/09')).toBe(true);
    expect(active('Del 01/09 al 04/09')).toBe(false);
    expect(active('Des del 01.09.26 fins al 05.09.26')).toBe(true);
    expect(active('Del 01/09 hasta el 04/09')).toBe(false);
    expect(active('Tall 01/09/2026', 'Prorrogat 06/09/2026')).toBe(true);
    expect(active('Tall 03/09/2026')).toBe(false);
    expect(active('Tall 05/09/2026 fins a les 14.30 hores')).toBe(true);
    expect(active('Tall 05/09/2026 fins a les 13:30 h')).toBe(false);
    expect(active('Del 01/09 al 05/09 a 14.01 hores')).toBe(true);
    expect(active('Del 01/09 al 05/09 a 13.59 hores')).toBe(false);
  });

  it('decodes operator text, making a textarea only when there is markup', () => {
    const create = vi.spyOn(document, 'createElement');
    expect(decodeHtml('')).toBe('');
    expect(decodeHtml(null)).toBe('');
    expect(decodeHtml('  Servei   normal \n\t actiu  ')).toBe('Servei normal actiu');
    expect(create).not.toHaveBeenCalled();
    expect(decodeHtml('  <b>Tall</b>&nbsp;a&middot;Pl.&#39;s &amp; <i>Riera</i>  ')).toBe("Tall a·Pl.'s & Riera");
    create.mockRestore();
  });

  it('the banner takes current warnings of this line, or of none', () => {
    const list = [
      { title: 'mine', severity: 'warning', linesAffected: ['1'] },
      { title: 'all', severity: 'warning' },
      { title: 'other', severity: 'warning', linesAffected: ['2'] },
      { title: 'info', severity: 'info', linesAffected: ['1'] },
      { title: 'old', severity: 'warning', active: false },
    ];
    expect(lineWarnings(list, '1').map((d) => d.title)).toEqual(['mine', 'all']);
  });
});
