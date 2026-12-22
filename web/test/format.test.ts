import { beforeAll, describe, expect, it } from 'vitest';
import { applyLineColors, chipTextColor, contrastInk, isHexColor, isRailLineId, lineKey, safeCssColor } from '../src/shared/colors';
import { formatCoordAttr, parseCoord, parseCoordPair, pickCoord } from '../src/shared/coords';
import { formatPct, formatSignedDelay, formatTimeHHMM, normalizeDisplayLineName, resolveDirection, timeStringToSeconds } from '../src/shared/format';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { initI18n } from '../src/shared/i18n/runtime';
import { seasonProvenance } from '../src/shared/season';
import { esc, safeUrl } from '../src/shared/text';
import { allEstimatedVehicles, formatFriendlyBusLabel, freshness, busNumber, isEstimatedVehicle, newestGpsFix } from '../src/shared/vehicles';

beforeAll(() => initI18n([commonNs, mainNs]));

describe('formatters', () => {
  it('times', () => {
    expect(timeStringToSeconds('01:02:03')).toBe(3720);
    expect(timeStringToSeconds('bad')).toBe(0);
    expect(timeStringToSeconds(null)).toBe(0);
    expect(formatTimeHHMM('08:05:00')).toBe('08:05');
    expect(formatTimeHHMM('')).toBe('--:--');
    expect(formatTimeHHMM(null)).toBe('--:--');
  });

  it('delays and percentages', () => {
    expect(formatSignedDelay(3)).toBe('+3 min');
    expect(formatSignedDelay(-1.5, ' min', { dec: true, lang: 'ca' })).toBe('-1,5 min');
    expect(formatSignedDelay(-1.5, ' min', { dec: true, lang: 'en' })).toBe('-1.5 min');
    expect(formatSignedDelay(-0.04, ' min', { fixed: 1 })).toBe('0.0 min');
    expect(formatSignedDelay('', ' min')).toBe('—');
    expect(formatPct(99.44, { fixed: 1 })).toBe('99.4%');
    expect(formatPct('x', { empty: 'n/a' })).toBe('n/a');
  });

  it('line names and directions', () => {
    expect(normalizeDisplayLineName('Sant Vicenc -Circuït')).toBe('Sant Vicenç – Circuit');
    expect(resolveDirection(null, 'both')).toBeNull();
    expect(resolveDirection({ stops: [1] }, '1')).toBeNull();
    const both = resolveDirection({ stops: [1], secondaryStops: [2], directionName: 'Anada' }, 'both')!;
    expect(both.map((d) => [d.dirId, d.stops])).toEqual([['1', [1]], ['0', [2]]]);
    expect(both[0]!.name).toBe('Anada');
  });

  it('escaping', () => {
    expect(esc('<a href="x">\'&</a>')).toBe('&lt;a href=&quot;x&quot;&gt;&#39;&amp;&lt;/a&gt;');
    expect(esc(null)).toBe('');
    expect(esc(0)).toBe('0');
    expect(safeUrl('https://a.cat/?q=1&b=2')).toBe('https://a.cat/?q=1&amp;b=2');
    expect(safeUrl('/plan')).toBe('/plan');
    for (const bad of ['javascript:alert(1)', '//evil.test', 'data:text/html,x', '']) expect(safeUrl(bad)).toBe('#');
  });
});

describe('coordinates keep zero', () => {
  it('parses and picks', () => {
    expect(parseCoord(0)).toBe(0);
    expect(parseCoord('0')).toBe(0);
    expect(Object.is(parseCoord(-0), 0)).toBe(true);
    for (const bad of ['', '  ', 'x', null, undefined, NaN, Infinity, {}, true]) expect(parseCoord(bad)).toBeNull();
    expect(pickCoord({ lat: '', latitude: 0 }, 'lat', 'latitude')).toBe(0);
    expect(pickCoord(null, 'lat')).toBeNull();
    expect(parseCoordPair(0, 0)).toEqual({ lat: 0, lon: 0 });
    expect(parseCoordPair(1, null)).toBeNull();
    expect(formatCoordAttr(0)).toBe('0');
    expect(formatCoordAttr(null)).toBe('');
  });
});

describe('colors', () => {
  it('validates and picks readable ink', () => {
    expect(isHexColor('#abc')).toBe(true);
    expect(isHexColor('red')).toBe(false);
    expect(safeCssColor(' #ABCDEF ')).toBe('#ABCDEF');
    expect(safeCssColor('url(x)')).toBe('#009485');
    expect(chipTextColor('#fff')).toBe('#000');
    expect(chipTextColor('#000')).toBe('#fff');
    expect(chipTextColor('nope')).toBeNull();
    expect(contrastInk('#ffffff', '#000000')).toBe('#000000');
    expect(contrastInk('#ffffff', '#eeeeee')).toBe('#111315');
    expect(contrastInk('#000000')).toBe('#ffffff');
    expect(isRailLineId('rodalies:R1')).toBe(true);
    expect(isRailLineId('L1')).toBe(false);
    expect(lineKey({ id: 'L1' })).toBe('mataro:L1');
  });

  it('writes one stylesheet and escapes the selector', () => {
    applyLineColors([{ id: 'a"]b', color: '#123456' }, { id: 'bad', color: 'x' }, null]);
    const css = document.getElementById('arribo-line-colors')!.textContent!;
    expect(css).toBe('[data-line="mataro:a\\"]b"]{--line-color:#123456;--line-ink:#ffffff}');
  });
});

describe('telemetry honesty', () => {
  const now = 1_000_000_000;

  it('labels live, extrapolated, stale and timetable data apart', () => {
    const live = freshness({ isRealTime: true, freshness: { fetchedAt: now - 5000 } }, now, false);
    expect(live).toMatchObject({ source: 'live', stale: false, age: 5000 });
    const position = freshness({ isEstimated: true, freshness: { fetchedAt: now - 5000 } }, now, false);
    expect(position.source).toBe('position');
    expect(position.label).not.toBe(live.label);
    expect(freshness({ isRealTime: true, freshness: { fetchedAt: now - 61000 } }, now, false).stale).toBe(true);
    expect(freshness({ isRealTime: true, freshness: { fetchedAt: now - 1000, fallback: true } }, now, false).stale).toBe(true);
    expect(freshness({ isRealTime: true }, now, false)).toMatchObject({ stale: true, age: null });
    expect(freshness({ isRealTime: true, freshness: { fetchedAt: now - 1000 } }, now, true).stale).toBe(true);
    expect(freshness({}, now, true)).toMatchObject({ source: 'timetable', stale: false });
  });

  it('recognises synthetic vehicles', () => {
    expect(isEstimatedVehicle({ vehicleId: 'EST_a_b_0830' })).toBe(true);
    expect(isEstimatedVehicle({ isGhostVehicle: true })).toBe(true);
    expect(isEstimatedVehicle({ isTheoretical: true })).toBe(true);
    expect(isEstimatedVehicle({ vehicleId: '12', isRealTime: true })).toBe(false);
    expect(allEstimatedVehicles([])).toBe(false);
    expect(formatFriendlyBusLabel({ vehicleId: 'EST_L1_x_0830' })).toContain('08:30');
    expect(formatFriendlyBusLabel({ departureTime: '09:15:00' })).toContain('09:15');
  });

  it('never steps a marker back to an older fix', () => {
    const newer = { vehicleId: '1', observedAt: now };
    const older = { vehicleId: '1', observedAt: now - 20000 };
    expect(newestGpsFix(older, newer)).toBe(newer);
    expect(newestGpsFix(newer, older)).toBe(newer);
    const estimate = { ...newer, isEstimated: true };
    expect(newestGpsFix(older, estimate)).toBe(older);
    expect(newestGpsFix({ ...older, observedAt: now - 100000 }, newer).observedAt).toBe(now - 100000);
  });
});

describe('season pill', () => {
  it('marks an unverified season', () => {
    expect(seasonProvenance(null)).toBeNull();
    expect(seasonProvenance({ season: 'summer', seasonKnown: false } as never)!.text).toMatch(/\?$/);
    expect(seasonProvenance({ season: 'winter', seasonSource: 'calendar' } as never)!.known).toBe(true);
  });
});

describe('busNumber', () => {
  it('is what the bus carries, never an id of ours', () => {
    expect(busNumber({ vehicleId: '4031' })).toBe('4031');
    expect(busNumber({ vehicleId: 'EST_0_1', vehicleRef: '712' })).toBe('712');
    for (const id of ['EST_0_1', 'GPS_2_9', '', null]) expect(busNumber({ vehicleId: id, vehicleRef: id })).toBe('');
    expect(busNumber(undefined)).toBe('');
  });
});
