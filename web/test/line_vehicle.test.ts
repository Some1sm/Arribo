/** Ported from main_screen_tracking_vm (vehicle of a departure, trail) and line_id_encoding. */
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it, vi } from 'vitest';
import { isTracked, resolveVehicle } from '../src/pages/home/line/panel/resolve';
import { findStop, findVehicle } from '../src/pages/home/line/stops/sharedLink';
import { focusVehicle, shareVehicle } from '../src/pages/home/state/vehicleActions';
import { connectLineMap } from '../src/pages/home/state/lineMap';
import type { LineMap } from '../src/map/types';
import type { LineStop } from '../src/shared/api/line';
import { reply, until } from './helpers';

const stops = ([
  { id: 'a', name: 'Alfa' },
  { id: 'b', name: 'Beta', gtfsStopId: 'G2', code: 'C2', mouteStopId: 'M2', seq: 7 },
  { id: 'c', name: 'Gamma' },
] as Array<{ id: string; name: string } & Record<string, unknown>>).map((s) => ({ lat: 41.5, lon: 2.4, ...s }) as LineStop);
const v = (over: Record<string, unknown>) => ({ lat: 41.5, lon: 2.4, ...over });

describe('which vehicle a departure is', () => {
  it('nothing without vehicles or without anything to match on', () => {
    expect(resolveVehicle({ vehicleId: '1' }, {}, [], stops)).toBeNull();
    expect(resolveVehicle({}, {}, [v({ vehicleId: '1' })], stops)).toBeNull();
    expect(isTracked({})).toBe(false);
    expect(isTracked({ isEstimated: true })).toBe(true);
  });

  it('by id first, then by position within 0.001 degrees', () => {
    const all = [v({ vehicleId: '1', lat: 41.6 }), v({ tripId: 't2' })];
    expect(resolveVehicle({ tripId: 't2' }, {}, all, stops)).toBe(all[1]);
    expect(resolveVehicle({ busCoords: { lat: 41.6004, lon: 2.4004 } }, {}, all, stops)).toBe(all[0]);
    expect(resolveVehicle({ busCoords: { lat: 41.7, lon: 2.4 } }, {}, all, stops)).toBeNull();
  });

  it('by stop sequence: every id of the stop, the closest upstream first, the n-th for the n-th', () => {
    const all = [v({ vehicleId: 'far', fromSeq: 2 }), v({ vehicleId: 'near', fromSeq: 6 }), v({ vehicleId: 'past', fromSeq: 9 })];
    for (const id of ['b', 'G2', 'C2', 'M2']) expect(resolveVehicle({}, { stopId: id }, all, stops)).toBe(all[1]);
    expect(resolveVehicle({}, { stopSeq: 7, index: 1 }, all, stops)).toBe(all[0]);
    expect(resolveVehicle({}, { stopId: 'c' }, all, stops)).toBe(all[0]);
    expect(resolveVehicle({}, { stopSeq: 7, index: 2 }, all, stops)).toBeNull();
  });

  it('only vehicles of the departure direction', () => {
    const all = [v({ vehicleId: 'other', fromSeq: 6, direction: '0' }), v({ vehicleId: 'own', fromSeq: 3, direction: '1' })];
    expect(resolveVehicle({ direction: '1' }, { stopSeq: 7 }, all, stops)).toBe(all[1]);
  });

  it('finds what a shared link names', () => {
    expect(findVehicle([v({ vehicleId: 'BUS-42' })], ' 42 ')?.vehicleId).toBe('BUS-42');
    expect(findStop(stops, 'GAMM')?.id).toBe('c');
    expect(findStop(stops, 'C2')?.id).toBe('b');
  });
});

describe('the trail of a vehicle', () => {
  it('asks with the id encoded, shows only the last one asked and ignores failures', async () => {
    const trails: unknown[] = [];
    const disconnect = connectLineMap({
      selectVehicle: vi.fn(), showTrail: (p: unknown) => { trails.push(p); }, clearTrail: vi.fn(), fitRoute: vi.fn(), focusStop: vi.fn(),
    } as unknown as LineMap);
    const points = [{ lat: 1, lon: 1 }, { lat: 2, lon: 2 }];
    const answers: Array<(r: Response) => void> = [];
    const fetch = vi.fn((_url: string) => new Promise<Response>((done) => answers.push(done)));
    vi.stubGlobal('fetch', fetch);
    focusVehicle({ vehicleId: 'a/1' });
    focusVehicle({ vehicleId: 'b' });
    expect(fetch.mock.calls[0]![0]).toBe('/api/vehicle/a%2F1/trail');
    answers[0]!(reply({ success: true, trail: points }));
    answers[1]!(reply({ success: true, trail: points }));
    await until(() => trails.length > 0, 20);
    expect(trails).toHaveLength(1);
    fetch.mockImplementation(() => Promise.reject(new Error('down')));
    focusVehicle({ vehicleId: 'c' });
    await until(() => false, 5);
    expect(trails).toHaveLength(1);
    disconnect();
    vi.unstubAllGlobals();
  });
});

describe('line and stop ids in addresses', () => {
  const files = (dir: string): string[] => readdirSync(dir, { withFileTypes: true })
    .flatMap((e) => (e.isDirectory() ? files(join(dir, e.name)) : [join(dir, e.name)]));

  it('every id put into an /api/ path of the line view is encoded or goes through linePath', () => {
    const root = join(__dirname, '../src/pages/home');
    for (const file of [...files(join(root, 'line/panel')), join(root, 'state/line.ts'), join(root, 'state/vehicleActions.ts')]) {
      const source = readFileSync(file, 'utf8');
      for (const [, expression] of source.matchAll(/\/api\/(?:line|vehicle|mataro\/stop)\/\$\{([^}]*)\}/g)) {
        expect(expression, file).toMatch(/^encodeURIComponent\(/);
      }
      for (const [, expression] of source.matchAll(/(?:\/stop\/|stopId=)\$\{([^}]*)\}/g)) {
        expect(expression, file).toMatch(/^encodeURIComponent\(/);
      }
    }
  });
});

describe('sharing a bus', () => {
  it('copies a link that opens its line and follows it, with the id encoded', async () => {
    const writeText = vi.fn(async (_text: string) => {});
    vi.stubGlobal('navigator', { userAgent: 'test', clipboard: { writeText } });
    shareVehicle('');
    shareVehicle('a b', 'L3');
    await until(() => writeText.mock.calls.length > 0, 20);
    expect(writeText).toHaveBeenCalledTimes(1);
    expect(writeText.mock.calls[0]![0]).toMatch(/\/en\/line\/mataro-bus\/l3\?bus=a%20b$/);
    vi.unstubAllGlobals();
  });
});
