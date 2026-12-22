/** Code that loads on demand and does not arrive: a message in its place, and a page that goes on. */
import { render } from '@solidjs/web';
import { createSignal, flush, Loading } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { lazyView, loadModule } from '../src/shared/ui/lazyView';
import { mountPage } from '../src/shared/ui/mountPage';

const missing = () => Promise.reject(new TypeError('Failed to fetch dynamically imported module'));
const settle = async (ms = 0) => { await vi.advanceTimersByTimeAsync(ms); flush(); };
let dispose: (() => void) | undefined;

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(console, 'error').mockImplementation(() => {});
});
afterEach(() => {
  dispose?.();
  dispose = undefined;
  vi.useRealTimers();
  document.body.replaceChildren();
});

function show(load: () => Promise<{ default: (props: { name: string }) => unknown }>) {
  const View = lazyView(load as never) as (props: { name: string }) => never;
  const [count, setCount] = createSignal(0);
  dispose = render(() => <><p id="clock">{count()}</p><Loading fallback={<i id="wait" />}><View name="A" /></Loading></>, document.body);
  flush();
  return { setCount };
}

describe('lazyView', () => {
  it('shows the part once its code is there', async () => {
    show(async () => ({ default: (props) => <b id="part">{props.name}</b> }));
    expect(document.getElementById('wait')).not.toBeNull();
    await settle();
    expect(document.getElementById('part')?.textContent).toBe('A');
    expect(document.querySelector('.load-failed')).toBeNull();
  });

  it('says so when the code does not arrive, and the rest of the page keeps updating', async () => {
    const load = vi.fn(missing);
    const { setCount } = show(load);
    await settle(1600);
    expect(load).toHaveBeenCalledTimes(2);
    expect(document.querySelector('.load-failed button')).not.toBeNull();
    setCount(7);
    flush();
    expect(document.getElementById('clock')?.textContent).toBe('7');
  });

  it('takes an error of the part itself too', async () => {
    const { setCount } = show(async () => ({ default: () => { throw new Error('broken'); } }));
    await settle();
    expect(document.querySelector('.load-failed')).not.toBeNull();
    setCount(8);
    flush();
    expect(document.getElementById('clock')?.textContent).toBe('8');
  });
});

describe('loadModule', () => {
  it('tries again as soon as the connection is back', async () => {
    const load = vi.fn<() => Promise<string>>().mockImplementationOnce(missing).mockResolvedValue('ok');
    const done = loadModule(load);
    await settle(10);
    expect(load).toHaveBeenCalledTimes(1);
    window.dispatchEvent(new Event('online'));
    await expect(done).resolves.toBe('ok');
  });
});

it('a page that breaks says so instead of stopping silently', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')));
  const [broken, setBroken] = createSignal(false);
  dispose = mountPage({ namespaces: [], default: () => <main>{(() => { if (broken()) throw new Error('x'); return 'fine'; })()}</main> as never });
  flush();
  expect(document.querySelector('main')?.textContent).toBe('fine');
  setBroken(true);
  await settle();
  expect(document.querySelector('.load-failed')).not.toBeNull();
});
