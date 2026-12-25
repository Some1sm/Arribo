/** Every state of the map popups, built by the real functions and read back from the DOM. */
import { beforeEach, describe, expect, it } from 'vitest';
import { vehiclePopupHtml, type VehiclePopupContext } from '../src/map/popup';
import { formatAge, regionalPopupHtml, routePopupHtml, trainPopupHtml } from '../src/map/popupNetwork';
import { BUS_ICON } from '../src/map/icons';
import { BUS_ICON as LINE_BUS_ICON } from '../src/map/lineIcons';
import { redrawCard } from '../src/shared/a11y/mapPopup';
import { disclosureProps } from '../src/shared/a11y/disclosure';
import { contrastInk } from '../src/shared/colors';
import { initI18n, setLang, t } from '../src/shared/i18n/runtime';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import type { Vehicle } from '../src/shared/api/line';

const HOSTILE = '<img src=x onerror=alert(1)>';

function dom(html: string): HTMLElement {
  const root = document.createElement('div');
  root.innerHTML = html;
  document.body.appendChild(root);
  return root;
}
const popup = (more: Record<string, unknown> = {}, context: VehiclePopupContext = {}) =>
  dom(vehiclePopupHtml({ vehicleId: 'v7', lineCode: 'L1', lat: 41.5, lon: 2.4, ...more } as unknown as Vehicle, context));
const text = (root: Element, selector: string) => root.querySelector(selector)?.textContent?.trim();
const status = (root: Element) => root.querySelector('.map-popup-status-badge')!;
const delay = (root: Element) => [...root.querySelectorAll('.map-popup-metric-val')].find((el) => /critical|delayed|early|on-time|unknown|layover|ghost/.test(el.className))!;

beforeEach(async () => {
  document.body.innerHTML = '';
  await initI18n([commonNs, mainNs]);
  await setLang('ca');
});

describe('a town bus', () => {
  it.each([['ca', '2 min avançat'], ['es', '2 min adelantado'], ['en', '2 min early']] as const)('says how early without a minus sign (%s)', async (lang, words) => {
    await setLang(lang);
    for (const more of [{ delayMins: -2 }, { delayMinutes: -2, delayStatus: 'early' }]) expect(delay(popup(more)).textContent).toBe(words);
  });

  it.each([
    ['#e30613'], ['#009640'], ['#0066b3'], ['#f39200'], ['#ffd500'], ['#8b4c9f'], ['#00a0c6'], ['#000000'],
  ])('writes the line on %s in an ink that can be read', (color) => {
    const pill = popup({}, { busColor: color }).querySelector<HTMLElement>('.map-popup-line-pill')!;
    const probe = document.createElement('i');
    probe.style.color = contrastInk(color);
    expect(pill.textContent).toBe('L1');
    expect(pill.style.color).toBe(probe.style.color);
  });

  it('prefers the ink the feed asks for, and writes no style for a broken colour', () => {
    const asked = popup({ textColor: '#123456' }, { busColor: '#ffd500' }).querySelector<HTMLElement>('.map-popup-line-pill')!;
    expect(asked.style.color).toBe('rgb(18, 52, 86)');
    expect(popup({}, { busColor: 'red' }).querySelector('.map-popup-line-pill')!.getAttribute('style')).toBeNull();
  });

  it('says whether the position was measured, estimated or only timetabled', () => {
    expect(status(popup()).className).toContain('live');
    expect(status(popup({}, { isEst: true })).className).toContain('estimated');
    const ghost = popup({}, { isGhost: true });
    expect(status(ghost).className).toContain('ghost');
    expect(ghost.querySelector('.map-popup-source-notice')).toBeNull();
    for (const positionSource of ['stop_predictions', 'gps_extrapolated']) {
      expect(status(popup({ positionSource }, { isGhost: true, isEst: true })).className, positionSource).toContain('estimated');
    }
  });

  it.each([
    [{ positionSource: 'stop_predictions' }, 'sourceStopPreds'], [{ positionSource: 'gps_extrapolated' }, 'sourceDeadReckoning'],
    [{ positionSource: 'operator_gps' }, 'sourceAmbGps'], [{}, 'sourceLiveGps'],
    // Buses whose GPS was never seen: not "GPS lost".
    [{ positionSource: 'girona_stop_predictions', isEstimated: true }, 'sourceStopPreds'], [{ positionSource: 'sagales_gps_unofficial' }, 'sourceWebGps'],
  ] as const)('names the source of %o', (vehicle, key) => {
    expect(text(popup(vehicle), '.source-tag')).toBe(t(`map.popup.${key}`));
  });

  it.each([
    [{ delayMins: 6 }, 'critical'], [{ delayMins: 5 }, 'critical'], [{ delayMins: 2 }, 'delayed'],
    [{ delayMins: 1 }, 'on-time'], [{ delayMins: -1 }, 'early'], [{ delayMins: 9, delayStatus: 'on_time' }, 'on-time'],
    [{ delayMinutes: 3 }, 'delayed'], [{}, 'unknown'], [{ delayMins: 3, delayStatus: 'unknown' }, 'unknown'],
    [{ delayStatus: 'regulating' }, 'layover'], [{ isSpecialService: true, delayMins: 9 }, 'layover'],
  ])('marks %o as %s', (vehicle, cls) => {
    expect(delay(popup(vehicle)).classList.contains(cls)).toBe(true);
  });

  it('gives the speed only when it was measured', () => {
    const speed = (vehicle: Record<string, unknown>, context: VehiclePopupContext = {}) => text(popup(vehicle, context), '.map-popup-metric-val');
    expect(speed({ speedKmh: 27.6 })).toBe('28 km/h');
    expect(speed({ speedKmh: 0 })).toBe('0 km/h');
    expect(speed({})).toBe(t('map.popup.speedNoData'));
    expect(speed({}, { isEst: true })).toBe(t('map.popup.speedEst'));
    expect(speed({ speedKmh: 30 }, { isGhost: true })).toBe(t('map.popup.speedTimetable'));
  });

  it('keeps technical fleet details for nerd mode, and the accessibility and departure chips for all', () => {
    const chips = [...popup({ isAccessible: true, isElectric: true, modelName: 'eCitaro', tripStartTime: '08:15' }).querySelectorAll('.map-popup-chip')];
    expect(chips.map((chip) => [chip.classList[1], chip.classList.contains('nerd-only')]))
      .toEqual([['pmr', false], ['electric', true], ['model', true], ['start-time', false]]);
    expect(popup({ isHybrid: true }).querySelector('.map-popup-chip.hybrid.nerd-only')).not.toBeNull();
    expect(popup({ propulsion: 'CNG', departureTime: '09:00' }).querySelector('.map-popup-chip.start-time')!.textContent).toContain('09:00');
    expect(popup().querySelector('.map-popup-fleet-chips')).toBeNull();
  });

  it('shows where it is coming from and going to, and how far along', () => {
    const both = popup({ fromStop: 'Rodalies', toStop: 'Cirera', totalProgress: 140 });
    expect([...both.querySelectorAll('.map-popup-stop-name')].map((el) => el.textContent)).toEqual(['Rodalies', 'Cirera']);
    expect(both.querySelector<HTMLElement>('.map-popup-progress-fill')!.style.width).toBe('100%');
    expect(popup({ destination: 'Cirera' }).querySelectorAll('.map-popup-stop-name')).toHaveLength(1);
    expect(popup({ isSpecialService: true, totalProgress: 50 }).querySelector('.map-popup-progress-track')).toBeNull();
  });

  it('flags a bus off its route or held in place', () => {
    const notices = popup({ offRoute: true, offRouteM: 180, isHeldPosition: true }).querySelectorAll('.map-popup-offroute-notice');
    expect(notices).toHaveLength(2);
    expect(notices[0]!.textContent).toContain('180');
    expect(popup().querySelector('.map-popup-offroute-notice')).toBeNull();
  });

  it('describes a bus waiting at its terminus', () => {
    const waiting = popup({ isTerminalLayover: true, fromStop: 'Rodalies', toStop: 'Cirera', totalProgress: 10, departureTime: '10:05' });
    expect(status(waiting).className).toContain('layover');
    expect(text(waiting, '.map-popup-stop-name')).toBe('Rodalies');
    expect(waiting.querySelector('.map-popup-route-badge-layover')!.textContent).toContain('10:05');
    expect(waiting.querySelector('.map-popup-metric-tile.nerd-only')!.textContent).toContain('0 km/h');
    expect(text(popup({ isTerminalLayover: true, toStop: 'Cirera', totalProgress: 95 }), '.map-popup-stop-name')).toBe('Cirera');
    const timetabled = popup({ isTerminalLayover: true }, { isGhost: true });
    expect(status(timetabled).className).toContain('ghost');
    expect(timetabled.querySelector('.map-popup-ghost-notice')).not.toBeNull();
  });

  it('offers to share it, and to open its line only where asked', () => {
    const linked = popup({}, { showLineLink: true });
    expect(linked.querySelector<HTMLElement>('[data-share-vehicle]')!.dataset).toMatchObject({ shareVehicle: 'v7', shareLine: 'L1' });
    expect(linked.querySelector<HTMLElement>('[data-open-line]')!.dataset.openLine).toBe('L1');
    expect(popup().querySelector('[data-open-line]')).toBeNull();
  });

  it('escapes what the server sends', () => {
    const hostile = popup({ destination: HOSTILE, fromStop: HOSTILE, toStop: HOSTILE, vehicleId: HOSTILE, modelName: HOSTILE, attribution: HOSTILE, lineCode: HOSTILE });
    expect(hostile.querySelector('img')).toBeNull();
    expect(hostile.textContent).toContain(HOSTILE);
  });

  it('opens and closes its notices with one button each', () => {
    const root = popup({}, { isGhost: true });
    const button = root.querySelector<HTMLButtonElement>('[data-toggle-ghost-notice]')!;
    const notice = root.querySelector('.map-popup-ghost-notice')!;
    expect(button.getAttribute('aria-controls')).toBe(notice.id);
    for (const open of [true, false]) {
      button.click();
      expect(notice.classList.contains('is-open')).toBe(open);
      expect(button.getAttribute('aria-expanded')).toBe(String(open));
      expect(button.getAttribute('aria-label')).toBe(t(open ? 'map.popup.noGpsToggleCollapse' : 'map.popup.noGpsToggleExpand'));
    }
    const measured = popup();
    measured.querySelector<HTMLButtonElement>('[data-toggle-source-notice]')!.click();
    expect(measured.querySelector('.map-popup-source-notice')!.classList.contains('is-open')).toBe(true);
  });
});

describe('redrawing an open popup', () => {
  function open(isGhost: boolean) {
    const element = dom('');
    const card = { html: (notices: VehiclePopupContext) => vehiclePopupHtml({ vehicleId: 'v7' } as Vehicle, { isGhost, ...notices }) };
    redrawCard(element, card, true);
    return { element, redraw: (fresh = false) => redrawCard(element, card, fresh) };
  }

  it.each([['ghost', true], ['source', false]] as const)('keeps the %s notice open and the focus on its button, in the new language', async (kind, isGhost) => {
    const { element, redraw } = open(isGhost);
    const button = () => element.querySelector<HTMLButtonElement>(`[data-toggle-${kind}-notice]`)!;
    button().click();
    button().focus();
    await setLang('en');
    redraw();
    expect(element.querySelector(`.map-popup-${kind}-notice`)!.classList.contains('is-open')).toBe(true);
    expect(document.activeElement).toBe(button());
    expect(button().getAttribute('aria-label')).toBe(t(isGhost ? 'map.popup.noGpsToggleCollapse' : 'map.popup.sourceInfoCollapse'));
  });

  it('leaves the same card alone, and starts a new one with its notices closed', () => {
    const { element, redraw } = open(true);
    const first = element.firstElementChild;
    redraw();
    expect(element.firstElementChild).toBe(first);
    element.querySelector<HTMLElement>('[data-toggle-ghost-notice]')!.click();
    redraw(true);
    expect(element.querySelector('.map-popup-ghost-notice')!.classList.contains('is-open')).toBe(false);
  });

  it('refuses a toggle without both names', () => {
    expect(() => disclosureProps({ expanded: false, expandLabel: ' ', collapseLabel: 'x' })).toThrow();
    expect(disclosureProps({ expanded: true, expandLabel: 'open', collapseLabel: 'close', setTitle: false }))
      .toEqual({ 'aria-expanded': 'true', 'aria-label': 'close' });
  });
});

describe('a train', () => {
  const train = (more: Record<string, unknown> = {}, operator?: { name: string; attribution?: string }, lineRef?: string) =>
    dom(trainPopupHtml({ agencyId: 'fgc', lineCode: 'R5', ageSec: 20, ...more }, operator, lineRef));

  it.each([[16, 'critical', '+16 min'], [6, 'delayed', '+6 min'], [5, 'on-time', '+5 min'], [-1, 'on-time', '−1 min'], [-2, 'early', '−2 min']])(
    'marks %d minutes as %s', (delayMins, cls, label) => {
      const value = train({ delayMins }).querySelector('.map-popup-metric-val')!;
      expect(value.classList.contains(cls)).toBe(true);
      expect(value.textContent).toBe(label);
    });

  it('says when a delay is zero, unknown or thrown away', () => {
    const value = (more: Record<string, unknown>) => text(train(more), '.map-popup-metric-val');
    expect(value({ delayMins: 0 })).toBe(t('trainPopup.onTime'));
    expect(value({})).toBe(t('trainPopup.noDelay'));
    const discarded = train({ delayMins: 40, delayDiscarded: true });
    expect(text(discarded, '.map-popup-metric-val')).toBe(t('trainPopup.delayDiscarded'));
    expect(text(discarded, '.train-popup-note')).toBe(t('trainPopup.delayDiscardedNote'));
  });

  it('says that a tram or metro worked out from predictions is estimated', () => {
    const card = dom(vehiclePopupHtml({ positionSource: 'tram_predictions', isEstimated: true, mode: 'tram', lineCode: 'T4', ageSec: 20 } as never));
    expect(card.querySelector('.map-popup-status-badge')!.className).toContain('estimated');
    expect(card.textContent).toContain(t('trainPopup.tram'));
    expect(card.textContent).toContain(t('movPopup.note'));
    expect(train({}).textContent).not.toContain(t('movPopup.note'));
  });

  it('does not call a position of unknown or old age live', () => {
    const unknown = train({ ageSec: null });
    expect(status(unknown).classList.contains('ghost')).toBe(true);
    expect(status(unknown).textContent).toBe(t('trainPopup.posUnknown'));
    expect(unknown.querySelectorAll('.map-popup-metric-val')[1]!.textContent).toBe('--');
    expect(status(train({ stale: true })).classList.contains('ghost')).toBe(true);
    expect(status(train()).classList.contains('live')).toBe(true);
  });

  it('writes the age in seconds, minutes and hours', () => {
    expect([0, 42, 60, 120, 3660].map(formatAge)).toEqual(['fa 0 s', 'fa 42 s', 'fa 1 min', 'fa 2 min', 'fa 1 h 1 min']);
    expect(formatAge(Number.NaN)).toBeNull();
  });

  it('shows the accessibility and unit chips, the operator and the way into the line', () => {
    const full = train(
      { wheelchairAccessible: false, unit: { series: '465', coupledCount: 2 }, stopName: HOSTILE, platform: '3' },
      { name: 'FGC', attribution: 'Dades FGC (font no oficial)' }, 'fgc:R5');
    const chips = [...full.querySelectorAll('.train-popup-meta-chip')];
    expect(chips.map((chip) => chip.classList.contains('nerd-only'))).toEqual([true, false]);
    expect(chips[1]!.textContent).toBe('♿ No PMR');
    expect(full.querySelector('img')).toBeNull();
    expect(text(full, '.map-popup-subtitle')).toBe('FGC');
    expect(full.querySelector<HTMLElement>('[data-open-rail-line]')!.dataset.openRailLine).toBe('fgc:R5');
    expect(train({ usualSeries: ['112', '113'], wheelchairAccessible: true }).textContent).toContain('🚆 112, 113');
    expect(train().querySelector('[data-open-rail-line]')).toBeNull();
  });

  it('is what a bus from a GTFS-RT feed gets', () => {
    const root = dom(vehiclePopupHtml({ positionSource: 'gtfsrt', agency: 'AMB', lineCode: 'e11', agencyId: 'amb' } as unknown as Vehicle));
    expect(root.querySelector('.train-popup-card')).not.toBeNull();
    expect(text(root, '.map-popup-subtitle')).toBe('AMB');
  });
});

describe('a regional bus', () => {
  const bus = (more: Record<string, unknown> = {}, feed?: { attribution: string }) =>
    dom(regionalPopupHtml({ agencyId: 'moventis', lineCode: 'e11', ...more }, feed));

  it('tells measured, extrapolated and predicted positions apart', () => {
    expect(status(bus({ isRealTime: true })).classList.contains('live')).toBe(true);
    expect(text(bus({ isRealTime: true }), '.train-popup-note')).toBe(t('movPopup.noteGps'));
    const extrapolated = bus({ positionSource: 'gps_extrapolated', isEstimated: true, predictionAgeSec: 120 });
    expect(status(extrapolated).classList.contains('ghost')).toBe(true);
    expect(text(extrapolated, '.train-popup-note')).toBe(t('movPopup.noteGpsExtrap'));
    expect(extrapolated.textContent).toContain(t('movPopup.tileGpsAge'));
    expect(text(bus(), '.train-popup-note')).toBe(t('movPopup.note'));
  });

  it('fills the gaps, keeps a safe colour and credits the feed', () => {
    const empty = bus({ color: 'url(x)' }, { attribution: 'Moventis, font no oficial' });
    expect([...empty.querySelectorAll('.map-popup-metric-val')].map((el) => el.textContent)).toEqual(['Moventis', '--']);
    expect(empty.querySelector<HTMLElement>('.map-popup-line-pill')!.style.background).toBe('rgb(0, 122, 90)');
    expect(text(empty, '.source-tag')).toContain(t('trainPopup.unofficialTag'));
    expect(empty.querySelector<HTMLElement>('[data-open-rail-line]')!.dataset.openRailLine).toBe('moventis:e11');
  });
});

describe('who the position is from', () => {
  it('is said in the language of the page', async () => {
    await setLang('en');
    const credit = 'Sagalés (font no oficial)';
    expect(text(popup({ attribution: credit }), '.map-popup-source-meta')).toBe('Sagalés (unofficial source)');
    expect(text(dom(regionalPopupHtml({ agencyId: 'moventis', lineCode: 'e11', attribution: credit })), '.source-tag')).toBe('Sagalés (unofficial source)');
  });
});

describe('the lines under a click', () => {
  const hit = { code: 'R5', name: HOSTILE, agency: 'FGC', color: '#00ff00', openLine: null, openRailLine: null };

  it('counts them when there are several and offers only what can be opened', () => {
    const one = dom(routePopupHtml([hit]));
    expect(one.querySelector('.netmap-route-popup-head')).toBeNull();
    expect(one.querySelector('button')).toBeNull();
    expect(one.querySelector('img')).toBeNull();
    const several = dom(routePopupHtml([{ ...hit, openLine: 'L1' }, { ...hit, openRailLine: 'fgc:R5' }]));
    expect(several.querySelector('.netmap-route-popup-head')!.textContent).toContain('2');
    expect(several.querySelector('[data-open-line]')).not.toBeNull();
    expect(several.querySelector('[data-open-rail-line]')).not.toBeNull();
  });
});

describe('the bus pictogram', () => {
  it.each([['popups', BUS_ICON], ['map markers', LINE_BUS_ICON]])('in the %s is a side view whose strokes stay off the wheels', (_, icon) => {
    const root = dom(icon);
    const wheels = [...root.querySelectorAll('circle')].map((c) => ['cx', 'cy', 'r'].map((name) => Number(c.getAttribute(name))));
    expect(wheels).toEqual([[7, 17.5, 2.3], [17, 17.5, 2.3]]);
    const upright = [...root.querySelectorAll('path')].flatMap((p) => [...p.getAttribute('d')!.matchAll(/M([\d.]+) ([\d.]+)v([\d.]+)/g)]);
    expect(upright.length).toBeGreaterThan(0);
    for (const [, x, y, height] of upright.map((match) => match.map(Number))) {
      for (const [cx, cy, r] of wheels) expect(Math.abs(x! - cx!) < r! && y! + height! > cy! - r!, `stroke at x=${x}`).toBe(false);
    }
  });
});

it('a measured position that is minutes old says its age, not "live"', () => {
  const badge = (ageSec: number | null) => {
    document.body.innerHTML = vehiclePopupHtml({ vehicleId: '1413', lineCode: '550', lat: 41.5, lon: 2.4, positionSource: 'gps', ageSec } as never);
    return document.querySelector('.map-popup-status-badge')!;
  };
  const live = badge(20).textContent;
  expect(badge(null).textContent).toBe(live);
  expect(badge(300).textContent).toMatch(/^\D*5 min/);
  expect(badge(300).className).toContain('estimated');
});

it('shows FGC crowding band and per-car occupancy badges in train popups', () => {
  const root = dom(trainPopupHtml({
    agencyId: 'fgc',
    lineCode: 'S2',
    label: '112.01',
    ageSec: 15,
    unit: {
      series: '112',
      occupancyPercent: 45,
      occupancyBand: 'medium',
      cars: [
        { car: 'M1', percent: 20, band: 'low' },
        { car: 'MI', percent: 75, band: 'high' },
      ],
    },
  }, { id: 'fgc', name: 'FGC' }));
  const chip = root.querySelector('.occ-chip');
  expect(chip?.className).toContain('occ-medium');
  expect(chip?.textContent).toContain('45%');
  const cars = [...root.querySelectorAll('.occ-car')];
  expect(cars).toHaveLength(2);
  expect(cars[0]!.className).toContain('occ-low');
  expect(cars[0]!.textContent).toBe('M1 20%');
  expect(cars[1]!.className).toContain('occ-high');
  expect(cars[1]!.textContent).toBe('MI 75%');
});
