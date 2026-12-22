/** What jsdom lacks for a Leaflet canvas map: a 2D context, ResizeObserver and a size. */
import { vi } from 'vitest';

export function stubCanvas() {
  const calls: string[] = [];
  const context = () => new Proxy({ canvas: null } as Record<string, unknown>, {
    get(target, key: string) {
      if (key in target) return target[key];
      if (key === 'measureText') return () => ({ width: 8 });
      return (...args: unknown[]) => {
        calls.push(`${key}(${args.join(',')})`);
      };
    },
    set(target, key: string, value) {
      target[key] = value;
      return true;
    },
  });
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(context as never);
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  });
  return calls;
}

export function sized(width = 800, height = 600): HTMLDivElement {
  const element = document.createElement('div');
  Object.defineProperty(element, 'clientWidth', { value: width });
  Object.defineProperty(element, 'clientHeight', { value: height });
  document.body.appendChild(element);
  return element;
}
