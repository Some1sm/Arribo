/** mountAfterPaint: the prerendered shell stays until it has been painted. */
import { flush } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { mountAfterPaint } from '../src/shared/ui/mountPage';

const page = { namespaces: [], default: () => <main id="live">live</main> };
const shown = () => { flush(); return document.querySelector('main')?.id; };

describe('mountAfterPaint', () => {
  afterEach(() => { vi.useRealTimers(); document.body.replaceChildren(); });

  function start(options: { painted?: boolean; frames?: boolean; hidden?: boolean }) {
    vi.useFakeTimers();
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')));
    vi.spyOn(performance, 'getEntriesByType').mockReturnValue((options.painted ? [{}] : []) as never);
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(options.hidden ? 'hidden' : 'visible');
    vi.stubGlobal('requestAnimationFrame', (fn: () => void) => (options.frames ? setTimeout(fn, 16) : 0));
    document.body.innerHTML = '<main id="shell">shell</main>';
    mountAfterPaint(page);
  }

  it('waits for the first frame, then replaces the shell once', () => {
    start({ frames: true });
    expect(shown()).toBe('shell');
    vi.advanceTimersByTime(17);
    expect(shown()).toBe('live');
    vi.advanceTimersByTime(500);
    expect(document.querySelectorAll('main')).toHaveLength(1);
  });

  it('does not wait for a frame that never comes', () => {
    start({ frames: false });
    vi.advanceTimersByTime(200);
    expect(shown()).toBe('live');
  });

  it.each([{ painted: true }, { hidden: true }])('starts at once: %o', (options) => {
    start(options);
    expect(shown()).toBe('live');
  });
});
