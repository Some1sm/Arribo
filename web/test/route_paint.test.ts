import { describe, expect, it } from 'vitest';
import { routeStroke } from '../src/map/networkRoutes';
import { paintRoutes } from '../src/map/routePaint';

describe('bus routes seen from afar', () => {
  it('are thinner and fainter; the trains stay as they are', () => {
    const drawn: number[][] = [];
    const ctx = { setTransform() {}, beginPath() {}, moveTo() {}, lineTo() {}, setLineDash() {}, globalAlpha: 1, lineWidth: 1, stroke() { drawn.push([this.lineWidth, this.globalAlpha]); } };
    const line = [[41.3, 2.0], [41.5, 2.3]] as [number, number][];
    const routes = [routeStroke(line, '#ff0000', { bus: true }), routeStroke(line, '#00ff00')];
    for (const route of routes) route.visible = true;
    const view = { scale: 256, left: 0, top: 0, width: 256, height: 256, ratio: 1 };
    paintRoutes(ctx as never, routes, { ...view, thinBuses: true });
    paintRoutes(ctx as never, routes, { ...view, thinBuses: false });
    const [bus, train, nearBus, nearTrain] = drawn;
    expect(bus![0]).toBeLessThan(train![0]! / 2);
    expect(bus![1]).toBeLessThan(train![1]!);
    expect(nearBus).toEqual(nearTrain);
    expect(train).toEqual(nearTrain);
  });
});
