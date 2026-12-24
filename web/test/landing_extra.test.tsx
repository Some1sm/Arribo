/** Search boxes, line finding, the line picker, nearby cards, the hero drawing and the map filter's focus. */
import { createSignal, flush } from 'solid-js';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { NetworkFilter } from '../src/map/types';
import { BusIllustration } from '../src/pages/home/landing/BusIllustration';
import { LinePicker, loadPicker } from '../src/pages/home/landing/LinePicker';
import { lineMatcher } from '../src/pages/home/landing/lineSearch';
import FilterDialog from '../src/pages/home/landing/network/FilterDialog';
import { SearchBox } from '../src/pages/home/landing/SearchBox';
import { buildCatalog, catalogLine, railCatalogLine } from '../src/pages/home/state/catalog';
import { closeLinePicker, openLinePicker } from '../src/pages/home/state/dialogs';
import { goHome } from '../src/pages/home/state/route';
import type { Nearby, NearbyState } from '../src/shared/stops/nearby';
import { NearbySection } from '../src/shared/stops/NearbySection';
import { reply } from './helpers';
import { $, $$, click, fakeTimers, mount, pass, prepare, type, unmountAll, useCatalog } from './home_landing_helpers';

const RESULTS = [
  { isLine: true, lineId: '1', lineCode: 'L1', lineName: 'Circular' },
  { lineId: '2', lineCode: 'L2', stopId: 's0', stopName: 'Zero', lat: 0, lon: '0' },
  { lineId: '2', lineCode: 'L2', stopId: 's1', stopName: 'Nowhere', lat: null, lon: 'x' },
];
let asked: { url: string; signal: AbortSignal }[] = [];
let answer: () => Promise<Response>;

// Its code is there: what is tested is the list, not the wait for it.
beforeAll(async () => { await loadPicker(); });
beforeEach(async () => {
  await prepare();
  useCatalog();
  window.scrollTo = vi.fn() as typeof window.scrollTo;
  vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
  asked = [];
  answer = async () => reply({ success: true, results: RESULTS });
  vi.stubGlobal('fetch', vi.fn((url: string, init: RequestInit) => {
    asked.push({ url, signal: init.signal! });
    return answer();
  }));
  fakeTimers();
});
afterEach(() => {
  closeLinePicker();
  unmountAll();
  goHome();
  vi.useRealTimers();
});

const boxes = () => mount(() => (
  <>
    <div><SearchBox id="head" class="c" listId="head-list" listClass="l" placeholder="p" ariaLabel="a" icon={null} /></div>
    <div><SearchBox id="hero" class="c" listId="hero-list" listClass="l" placeholder="p" ariaLabel="a" icon={null} /></div>
  </>
));

describe('the two search fields', () => {
  it('each asks once after a pause and drops the answer it no longer wants', async () => {
    boxes();
    answer = () => new Promise<Response>(() => {});
    type($<HTMLInputElement>('#head'), 'es');
    await pass(179);
    expect(asked).toHaveLength(0);
    await pass(1);
    type($<HTMLInputElement>('#head'), 'est');
    expect(asked[0]!.signal.aborted).toBe(true);
    await pass(180);
    expect(asked.map((r) => r.url)).toEqual(['/api/search/stops?q=es&streets=0', '/api/search/stops?q=est&streets=0']);
  });

  it('empties both and aborts what runs when a result is picked', async () => {
    boxes();
    type($<HTMLInputElement>('#head'), 'circ');
    await pass(180);
    answer = () => new Promise<Response>(() => {});
    type($<HTMLInputElement>('#hero'), 'zz');
    await pass(180);
    click($('#head-list [data-type="line"]'));
    expect(asked[1]!.signal.aborted).toBe(true);
    expect($<HTMLInputElement>('#head').value).toBe('');
    expect($<HTMLInputElement>('#hero').value).toBe('');
    expect($$('.search-result-item')).toHaveLength(0);
  });

  it('writes a zero coordinate as zero and a missing one as empty', async () => {
    boxes();
    type($<HTMLInputElement>('#hero'), 'ze');
    await pass(180);
    expect($$('#hero-list [data-type="stop"]').map((el) => [el.dataset.lat, el.dataset.lon])).toEqual([['0', '0'], ['', '']]);
  });
});

describe('finding a line', () => {
  const line = (code: string, more: Record<string, unknown> = {}) => ({ id: code, code, name: 'x', agencyId: 'mataro', ...more });

  it('reads "l 1" as L1 alone', () => {
    const { matches } = lineMatcher('línia l 1');
    expect(['L1', 'L10', 'C-10'].filter((code) => matches(line(code)))).toEqual(['L1']);
  });

  it('matches a code without its dash together with the town', () => {
    const { matches } = lineMatcher('c10 mataró');
    expect(matches(line('C-10', { agency: 'Mataró - Barcelona' }))).toBe(true);
    expect(matches(line('C-1', { agency: 'Mataró - Barcelona' }))).toBe(false);
  });

  it('opens an old gencat link by code only while one line has it', () => {
    const gencat = (id: string, code: string) => ({ id, lineRef: `gencat_bus:${id}`, code, name: id, agencyId: 'gencat_bus', trackable: false, openable: true });
    const one = buildCatalog([gencat('100', 'e1')], []);
    expect(railCatalogLine('gencat_bus:E1', one)?.id).toBe('100');
    const two = buildCatalog([gencat('100', 'e1'), gencat('200', 'e1')], []);
    expect(railCatalogLine('gencat_bus:e1', two)).toBeUndefined();
    expect(railCatalogLine('gencat_bus:200', two)?.id).toBe('200');
    expect(catalogLine('l3', buildCatalog([line('3', { code: 'L3' }), line('L3', { code: 'other' })], []))?.id).toBe('3');
  });
});

describe('the line picker', () => {
  const search = () => $<HTMLInputElement>('#line-picker-search-input');
  async function opened(): Promise<void> {
    mount(() => <LinePicker />);
    openLinePicker();
    await pass(50);
  }

  it('applies a half-typed search at once when a tab is clicked, and drops it when closed', async () => {
    await opened();
    type(search(), 'Ramal 2');
    click($('#line-picker-filter-tabs [data-city="op:fgc"]'));
    const names = () => $$('.line-card-name').map((el) => el.textContent!);
    expect(names().length).toBeGreaterThan(0);
    expect(names().every((name) => name.includes('Ramal 2'))).toBe(true);
    type(search(), 'Ramal 29');
    closeLinePicker();
    await pass(200);
    openLinePicker();
    await pass(50);
    expect(search().value).toBe('');
    expect(names().some((name) => !name.includes('Ramal 2'))).toBe(true);
  });

  it('does not pull the focus into a group expanded from elsewhere', async () => {
    await opened();
    search().focus();
    click($('.btn-expand-picker-group'));
    await pass(0);
    expect(document.activeElement).toBe(search());
  });
});

describe('nearby stop cards', () => {
  it('open by a button of their own, with each line a button beside it', () => {
    const state: NearbyState = {
      status: 'stops', lat: 41.5, lon: 2.4, radius: 500,
      stops: [{ id: 's1', name: 'Plaça', distanceMeters: 1200, walkingMinutes: 15, lineId: '1', lines: [{ id: '1', code: 'L1' }] }],
    } as unknown as NearbyState;
    const onStop = vi.fn();
    const onLine = vi.fn();
    mount(() => <NearbySection nearby={{ state: () => state, close() {} } as unknown as Nearby} onChangeZone={() => {}} onStop={onStop} onLine={onLine} />);
    const card = $('.landing-nearby-card');
    expect(card.getAttribute('role')).toBeNull();
    expect(card.getAttribute('tabindex')).toBeNull();
    const main = $<HTMLButtonElement>('button.landing-nearby-card-main');
    expect(main.querySelector('button, a')).toBeNull();
    click(main);
    expect(onStop).toHaveBeenCalledExactlyOnceWith('s1', 'Plaça', '1');
    click(card.querySelector('button.nearby-line-jump')!);
    expect(onLine).toHaveBeenCalledExactlyOnceWith('1');
    expect(onStop).toHaveBeenCalledTimes(1);
    expect(card.querySelector('.nearby-dist-badge')!.textContent).toContain('1.2 km');
  });
});

describe('the bus above the title', () => {
  it('is a labelled drawing of the town bus in theme colours', () => {
    mount(() => <BusIllustration />);
    const svg = $('svg.landing-hero-bus');
    expect(svg.getAttribute('role')).toBe('img');
    expect(svg.getAttribute('aria-label')).toBe('Autobús urbà de Mataró');
    expect(svg.querySelector('text')!.textContent).toBe('MATARÓ');
    expect(svg.innerHTML).not.toMatch(/(fill|stroke)="#[0-9a-f]{3,6}"/i);
    const number = (el: Element, name: string) => Number(el.getAttribute(name));
    const wheels = [...new Set([...svg.querySelectorAll('circle')].map((c) => number(c, 'cx')))];
    expect(wheels).toEqual([90, 226]);
    const doors = [...svg.querySelectorAll('rect[y="22"][height="64"]')].map((r) => [number(r, 'x'), number(r, 'x') + number(r, 'width')] as const);
    expect(doors).toHaveLength(3);
    const [rear, middle] = doors;
    // Between the tail (x 10) and the rear wheel arch, then between the axles.
    expect(Math.abs((rear![0] + rear![1]) / 2 - (10 + 75) / 2)).toBeLessThanOrEqual(3);
    expect(middle![0]).toBeGreaterThan(105);
    expect(middle![1]).toBeLessThan(211);
  });
});

describe('the map filter keeps the focus', () => {
  const [filter, setFilter] = createSignal<NetworkFilter>({ modes: [], operators: [], lines: [] });
  let chosen: NetworkFilter;
  async function opened(start: Partial<NetworkFilter> = {}): Promise<void> {
    setFilter({ modes: [], operators: [], lines: [], ...start });
    flush();
    mount(() => <FilterDialog open filter={filter()} onChange={(next) => {
      chosen = next;
      setFilter(next);
    }} onClose={() => {}} trigger={() => null} />);
    await pass(50);
  }
  const box = (value: string) => $<HTMLInputElement>(`input[data-filter-val="${value}"]`);
  const toggle = (value: string) => {
    box(value).focus();
    click(box(value));
  };

  it('on the ticked box, which stays the same element', async () => {
    await opened();
    const before = box('fgc');
    toggle('fgc');
    expect(box('fgc')).toBe(before);
    expect(document.activeElement).toBe(before);
    expect(chosen.operators).toEqual(['fgc']);
  });

  it('on a neighbour when the unticked line leaves the list, and on the search when none is left', async () => {
    await opened({ lines: ['fgc:S1', 'fgc:S2', 'fgc:S3'] });
    toggle('fgc:S2');
    expect(box('fgc:S2')).toBeNull();
    expect(document.activeElement).toBe(box('fgc:S3'));
    toggle('fgc:S3');
    expect(document.activeElement).toBe(box('fgc:S1'));
    toggle('fgc:S1');
    expect(document.activeElement).toBe($('#network-map-filter-search'));
  });

  it('and clears only the operators the search shows', async () => {
    await opened({ operators: ['reus'] });
    type($<HTMLInputElement>('#network-map-filter-search'), 'fgc');
    await pass(150);
    click($('#network-map-filter-ops-toggle-all'));
    expect(chosen.operators).toEqual(['reus', 'fgc']);
    click($('#network-map-filter-ops-toggle-all'));
    expect(chosen.operators).toEqual(['reus']);
  });
});
