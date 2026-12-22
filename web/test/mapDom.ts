/** What jsdom lacks for a real Leaflet map: a canvas, sizes, observers and a frame clock. */
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import L from 'leaflet';
import { vi } from 'vitest';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { initI18n, setLang } from '../src/shared/i18n/runtime';

// jsdom still runs a frame that was cancelled, so a removed map's canvas would draw on nothing.
const canvasProto = L.Canvas.prototype as unknown as { _redraw: () => void; _ctx?: unknown };
const redraw = canvasProto._redraw;
canvasProto._redraw = function (this: typeof canvasProto) { if (this._ctx) redraw.call(this); };

export class FakeObserver {
  static last: FakeObserver | null = null;
  constructor(readonly callback: (entries: unknown[]) => void) {
    FakeObserver.last = this;
  }
  observe() {}
  disconnect() {}
  see(isIntersecting: boolean) { this.callback([{ isIntersecting }]); }
}

class NoResize {
  observe() {}
  disconnect() {}
}

export function frameClock() {
  const queued = new Map<number, FrameRequestCallback>();
  let id = 0;
  let now = 1000;
  const clock = {
    scheduled: 0,
    get pending() { return queued.size; },
    /** Runs one queued frame; false when there is none. */
    step(ms = 1000 / 60): boolean {
      const next = queued.entries().next().value;
      if (!next) return false;
      queued.delete(next[0]);
      now += ms;
      next[1](now);
      return true;
    },
    run(limit = 600): number {
      let frames = 0;
      while (frames < limit && clock.step()) frames++;
      return frames;
    },
  };
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
    clock.scheduled++;
    queued.set(++id, cb);
    return id;
  });
  vi.stubGlobal('cancelAnimationFrame', (n: number) => { queued.delete(n); });
  return clock;
}

export function mapElement(): HTMLElement {
  const canvas = new Proxy({}, { get: (target: Record<string, unknown>, key: string) => (key in target ? target[key] : () => ({ width: 0 })) });
  // Assigned, not spied: Leaflet redraws on a later frame, after the mocks are restored.
  HTMLCanvasElement.prototype.getContext = (() => canvas) as never;
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(600);
  vi.stubGlobal('ResizeObserver', NoResize);
  vi.stubGlobal('IntersectionObserver', FakeObserver);
  document.body.innerHTML = '<div id="map-container"></div>';
  return document.getElementById('map-container')!;
}

export async function language(lang: 'ca' | 'es' | 'en' = 'ca'): Promise<void> {
  await initI18n([commonNs, mainNs]);
  await setLang(lang);
}

const STYLES = resolve(import.meta.dirname, '../src/styles');
export const stylesheet = (...files: string[]): string => files.map((f) => readFileSync(resolve(STYLES, f), 'utf8')).join('\n');

export const all = <T extends HTMLElement = HTMLElement>(selector: string) => [...document.querySelectorAll<T>(selector)];
export const labels = (selector: string) => all(selector).map((e) => e.getAttribute('aria-label'));
