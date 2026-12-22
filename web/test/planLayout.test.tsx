/** /plan: the bottom sheet, the collapsing form and where the focus goes, the guide and the journeys. */
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { guideSteps } from '../src/pages/plan/guide';
import { ModalFocusManager } from '../src/shared/a11y/modal';
import type { Itinerary, PlanWalk } from '../src/shared/api/plan';
import { setLang } from '../src/shared/i18n/runtime';
import { journeys } from '../src/shared/journeys/journeys';
import { reply } from './helpers';
import {
  $, $$, click, close, dest, found, itinerary, map, openPlan, origin, press, reset, searchFor, settle,
} from './planHarness';

vi.mock('../src/map/itineraryMap', async () => (await import('./planHarness')).mapModule);

beforeEach(() => {
  reset();
  // jsdom lays nothing out: every attached element counts as visible to the focus helpers.
  vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
});
afterEach(() => {
  close();
  vi.useRealTimers();
});

const sidebar = () => $('#plan-sidebar');
const sheetState = () => ['peek', 'split', 'expanded'].find((s) => sidebar().classList.contains(`sheet-${s}`));
const shown = () => [$('#plan-search-form').style.display, $('#plan-trip-summary').style.display];
const active = () => (document.activeElement as HTMLElement | null)?.id;
const resize = async (width: number) => {
  vi.stubGlobal('innerWidth', width);
  window.dispatchEvent(new Event('resize'));
  await settle();
};

describe('search form and summary', () => {
  it('on a phone a search collapses the form and expanding it brings the focus back', async () => {
    await openPlan({ width: 390 });
    $('#btn-page-planner-search').focus();
    await searchFor();
    expect(shown()).toEqual(['none', 'flex']);
    expect(active()).toBe('btn-trip-edit');
    // The first route is drawn under the full sheet, which then gives the map half.
    expect(sheetState()).toBe('split');
    click('#btn-trip-edit');
    await settle();
    expect(shown()).toEqual(['block', 'none']);
    expect(active()).toBe('page-planner-origin');
    origin().focus();
    await searchFor();
    expect(active()).toBe('btn-trip-edit');
    $('#btn-expand-search').focus();
    click('#btn-expand-search');
    await settle();
    expect(active()).toBe('page-planner-origin');
  });

  it('a disabled target gives the focus to the next that can take it', async () => {
    await openPlan({ width: 390 });
    await searchFor();
    origin().disabled = true;
    $('#btn-trip-edit').focus();
    click('#btn-trip-edit');
    await settle();
    expect($('#plan-search-form').contains(document.activeElement)).toBe(true);
    expect(document.activeElement).not.toBe(origin());
    $<HTMLButtonElement>('#btn-trip-edit').disabled = true;
    $('#btn-page-planner-search').focus();
    await searchFor();
    expect(active()).toBe('btn-expand-search');
  });

  it('takes no focus from the body or from outside the hidden part', async () => {
    await openPlan({ width: 390, search: '?from=A&to=B' });
    expect(document.activeElement).toBe(document.body);
    expect(shown()).toEqual(['none', 'flex']);
    $('#btn-header-map').focus();
    click('#btn-trip-edit');
    await settle();
    expect(active()).toBe('btn-header-map');
  });

  it('a wide screen keeps the form and its focus; widening a phone brings it back', async () => {
    await openPlan();
    $('#btn-page-planner-search').focus();
    await searchFor();
    expect(shown()).toEqual(['block', 'none']);
    expect(active()).toBe('btn-page-planner-search');
    await resize(390);
    await searchFor();
    $('#btn-trip-edit').focus();
    await resize(1024);
    expect(shown()).toEqual(['block', 'none']);
    expect(active()).toBe('page-planner-origin');
    $('#btn-header-map').focus();
    await resize(1024);
    expect(active()).toBe('btn-header-map');
  });

  it('a peeking sheet hides the results from the keyboard and rescues the focus', async () => {
    await openPlan({ width: 390 });
    await searchFor();
    const wrapper = $('.plan-results-wrapper');
    const state = () => [wrapper.hidden, wrapper.hasAttribute('inert'), wrapper.getAttribute('aria-hidden')];
    $('.planner-itinerary-select-btn').focus();
    click('#btn-sheet-map');
    await settle();
    expect(state()).toEqual([true, true, 'true']);
    expect(active()).toBe('btn-sheet-map');
    expect($('#btn-floating-routes').style.display).toBe('flex');
    click('#btn-sheet-split');
    await settle();
    expect(state()).toEqual([false, false, null]);
    click('#btn-sheet-map');
    await resize(1024);
    expect(state()).toEqual([false, false, null]);
  });

  it('keeps the map below the suggestions', () => {
    const css = readFileSync(resolve(import.meta.dirname, '../src/styles/plan/layout.css'), 'utf8');
    const rule = /\.plan-map-view\s*\{([^}]*)\}/.exec(css)![1]!;
    expect(rule).toMatch(/z-index:\s*1\s*;/);
    expect(rule).toMatch(/isolation:\s*isolate\s*;/);
  });
});

describe('bottom sheet', () => {
  const bar = () => $('#plan-sheet-bar');
  const pointer = (type: string, y = 0, target: Element = bar(), button = 0) => {
    target.dispatchEvent(new MouseEvent(type, { bubbles: true, clientY: y, button }));
    flush();
  };
  const drag = async (from: number, to: number, end = 'pointerup') => {
    pointer('pointerdown', from);
    pointer('pointermove', to);
    pointer(end);
    await settle(120);
  };

  it('its buttons and the floating one choose a view; the handle cycles', async () => {
    await openPlan({ width: 390 });
    const press = async (id: string) => {
      click(id);
      await settle();
      return sheetState();
    };
    expect(await press('#btn-sheet-map')).toBe('peek');
    expect(await press('#btn-sheet-split')).toBe('split');
    expect(await press('#btn-sheet-routes')).toBe('expanded');
    await press('#btn-sheet-map');
    expect(await press('#btn-floating-routes')).toBe('expanded');
    await press('#btn-sheet-map');
    expect(await press('#sheet-drag-pill')).toBe('split');
    expect(await press('#sheet-drag-pill')).toBe('expanded');
    expect(await press('#sheet-drag-pill')).toBe('split');
    await settle(320);
    expect(map.resized).toHaveBeenCalled();
  });

  it('follows a drag: 8 px to move, 30 px to change, then the nearest view', async () => {
    await openPlan({ width: 390 });
    sidebar().getBoundingClientRect = () => ({ height: 400 }) as DOMRect;
    const capture = vi.fn();
    bar().setPointerCapture = capture;
    pointer('pointerdown', 400, bar(), 2);
    pointer('pointermove', 200);
    expect([bar().classList.contains('is-dragging'), sidebar().style.height]).toEqual([false, '']);

    pointer('pointerdown', 400);
    pointer('pointermove', 394);
    expect([bar().classList.contains('is-dragging'), sidebar().style.height]).toEqual([false, '']);
    expect(capture).toHaveBeenCalledTimes(1);
    pointer('pointermove', 391);
    expect([bar().classList.contains('is-dragging'), sidebar().style.transition]).toEqual([true, 'none']);
    pointer('pointermove', 394);
    pointer('pointerup');
    expect([bar().classList.contains('is-dragging'), sidebar().style.transition, sheetState()]).toEqual([false, '', 'split']);

    pointer('pointerdown', 400);
    pointer('pointermove', 385);
    expect(sidebar().style.height).toBe('415px');
    // The stylesheet's view heights are !important.
    expect(sidebar().style.getPropertyPriority('height')).toBe('important');
    pointer('pointerup');
    expect([sidebar().style.height, sheetState()]).toEqual(['', 'split']);
    click('#sheet-drag-pill');
    await settle(119);
    click('#sheet-drag-pill');
    expect(sheetState()).toBe('split');
    await settle(1);
    click('#sheet-drag-pill');
    await settle();
    expect(sheetState()).toBe('expanded');

    const steps: [number, number, string][] = [
      [200, 240, 'split'], [200, 240, 'peek'], [500, 460, 'split'], [500, 460, 'expanded'], [600, 450, 'expanded'], [100, 250, 'peek'], [600, 450, 'expanded'],
    ];
    for (const [from, to, state] of steps) {
      await drag(from, to);
      expect(sheetState()).toBe(state);
    }
    // The three buttons are part of the handle: dragging one does not press it.
    $('#btn-sheet-map').setPointerCapture = vi.fn();
    pointer('pointerdown', 500, $('#btn-sheet-map'));
    pointer('pointermove', 600, $('#btn-sheet-map'));
    pointer('pointerup', 0, $('#btn-sheet-map'));
    click('#btn-sheet-map');
    expect(sheetState()).toBe('split');
    await settle(120);
    await drag(100, 250, 'pointercancel');
    expect([bar().classList.contains('is-dragging'), sheetState()]).toEqual([false, 'peek']);
  });

  it('focusing an input in a peeking sheet opens it', async () => {
    await openPlan({ width: 360 });
    click('#btn-sheet-map');
    await settle();
    origin().focus();
    await settle();
    expect(sheetState()).toBe('split');
  });
});

const walk = (distanceMeters: number, over: Partial<PlanWalk> = {}): PlanWalk => ({ distanceMeters, walkingMinutes: 2, to: [41.535, 2.441], ...over });
const multiLeg = (approximate = false): Itinerary => itinerary({
  type: 'transfer',
  legs: [
    { lineCode: 'L1', lineColor: 'javascript:alert(1)', destination: 'Hospital <North>', departureTime: 'En breu', isRealTime: true, stopsCount: 1, travelTimeMins: 5,
      fromStop: { name: 'Origin Plaza & Co', lat: 41.535, lon: 2.441 }, toStop: { name: 'Central Hub', lat: 41.54, lon: 2.445 } },
    { lineCode: 'L2', lineColor: '#0ea5e9', departureTime: '14:35', isRealTime: false, stopCount: 4, durationMinutes: 12,
      fromStop: { name: 'Central Avenue', lat: 41.541, lon: 2.446 }, toStop: { name: 'Harbor Terminal', lat: 41.548, lon: 2.452 } },
  ],
  walkToFirstStop: walk(210, { fromName: 'Start <Street>', approximate }),
  transferWalk: walk(140, { approximate }),
  walkFromLastStop: walk(320, { fromName: 'Harbor Terminal', toName: 'Pier <4>', approximate }),
});

describe('guide', () => {
  const modal = () => $('#nav-guide-modal');
  const step = () => ({
    counter: $('#nav-guide-step-counter').textContent,
    title: $('.nav-step-title').textContent,
    desc: $('.nav-step-desc').textContent,
    details: $('.nav-step-details').textContent,
  });
  const next = () => click('#btn-nav-next');

  it('has seven steps over two legs and three walks, and drops walks too short to say', () => {
    expect(guideSteps(multiLeg()).map((s) => s.type)).toEqual(['walk', 'board', 'ride', 'transfer', 'board', 'ride', 'dest']);
    const short = { ...multiLeg(), walkToFirstStop: walk(15), transferWalk: walk(10), walkFromLastStop: walk(12) };
    expect(guideSteps(short).map((s) => s.type)).toEqual(['board', 'ride', 'board', 'ride']);
  });

  it('writes each step, moves the map, and Finish closes it', async () => {
    await openPlan({ answer: () => reply(found(multiLeg())) });
    await searchFor('Typed Origin', 'Typed Dest');
    map.panTo.mockClear();
    $('.btn-start-guided-nav').focus();
    click('.btn-start-guided-nav');
    await settle(100);
    expect(modal().classList.contains('active')).toBe(true);
    expect(active()).toBe('btn-close-nav-guide');
    expect(map.panTo).toHaveBeenLastCalledWith([41.535, 2.441], true);
    expect($<HTMLButtonElement>('#btn-nav-prev').disabled).toBe(true);
    expect($('#nav-guide-progress-fill').style.width).toBe('14%');
    expect(step()).toMatchObject({ counter: 'Step 1 of 7', title: 'Walk to the first stop', details: '210 m • approximately 2 minutes' });
    expect(step().desc).toContain('Start <Street>');
    expect(step().desc).toContain('Origin Plaza & Co');
    click('#btn-nav-prev');
    expect(step().counter).toBe('Step 1 of 7');

    next();
    expect(step().desc).toContain('Hospital <North>');
    expect(step().details).toBe('Departure: Soon • Real time');
    expect($('.planner-leg-badge-inline').getAttribute('style')).not.toContain('javascript');
    expect($<HTMLButtonElement>('#btn-nav-prev').disabled).toBe(false);
    next();
    expect(step()).toMatchObject({ title: '1-stop ride', desc: 'Ride for 1 stop (~5 min).' });
    expect(step().details).toContain('Central Hub');
    next();
    expect(step()).toMatchObject({ title: 'Walking transfer', details: 'Connect to line L2' });
    expect(step().desc).toContain('140 m (~2 min)');
    next();
    expect(step().desc).toContain('Harbor Terminal');
    expect(step().details).toBe('Departure: 14:35 • Official timetable');
    next();
    expect(step()).toMatchObject({ title: '4-stop ride', desc: 'Ride for 4 stops (~12 min).' });
    next();
    expect(step()).toMatchObject({ counter: 'Step 7 of 7', title: 'Arrive at destination', details: 'You have completed your trip with Arribo!' });
    expect(step().desc).toContain('Pier <4>');
    expect($('#nav-guide-progress-fill').style.width).toBe('100%');
    expect($('#btn-nav-next').textContent).toContain('Finish');
    expect(active()).toBe('btn-close-nav-guide');
    next();
    await settle(100);
    expect(modal().classList.contains('active')).toBe(false);
    expect(document.activeElement).toBe($('.btn-start-guided-nav'));
  });

  it('labels approximate walks, falls back to the typed names, and does not animate with reduced motion', async () => {
    const it_ = multiLeg(true);
    delete it_.walkToFirstStop!.fromName;
    delete it_.walkFromLastStop!.toName;
    localStorage.setItem('arribo_reduced_motion', 'true');
    const { matchMedia } = window;
    window.matchMedia = ((query: string) => ({ matches: query.includes('reduced-motion'), addEventListener() {}, removeEventListener() {} })) as unknown as typeof matchMedia;
    try {
      await openPlan({ answer: () => reply(found(it_)) });
      await searchFor('Typed Origin', 'Typed Dest');
      click('.btn-start-guided-nav');
      await settle(100);
      expect(map.panTo).toHaveBeenLastCalledWith([41.535, 2.441], false);
      expect(step().desc).toContain('Typed Origin');
      expect(step().details).toMatch(/approx/i);
      for (let i = 0; i < 3; i++) next();
      expect(step().desc).toMatch(/approx/i);
      for (let i = 0; i < 3; i++) next();
      expect(step().desc).toContain('Typed Dest');
      expect(step().desc).toMatch(/approx/i);
    } finally {
      window.matchMedia = matchMedia;
    }
  });

  it('closes on its button, on the backdrop and on Escape, not on a click inside', async () => {
    await openPlan();
    await searchFor();
    const open = async () => {
      click('.btn-start-guided-nav');
      await settle(100);
    };
    const isOpen = () => modal().classList.contains('active');
    await open();
    click('.nav-guide-sheet');
    expect(isOpen()).toBe(true);
    click(modal());
    expect(isOpen()).toBe(false);
    await open();
    click('#btn-close-nav-guide');
    expect(isOpen()).toBe(false);
    await open();
    press(document, 'Escape');
    expect(isOpen()).toBe(false);
    expect(ModalFocusManager.isOpen()).toBe(false);
  });
});

describe('language', () => {
  it('rewrites the shown results, errors, options label, pick banner and the map', async () => {
    await openPlan({ width: 390 });
    await searchFor();
    origin().value = '';
    click('#btn-page-planner-search');
    click('#btn-page-planner-pick-dest');
    click('.btn-start-guided-nav');
    await settle(100);
    const texts = () => ['#label-secondary-toggle', '#plan-map-pick-text', '#page-planner-origin-error', '#label-sheet-routes', '.planner-results-count', '.nav-step-title']
      .map((s) => $(s).textContent);
    const english = texts();
    map.render.mockClear();
    await setLang('ca');
    await settle();
    const catalan = texts();
    catalan.forEach((text, i) => expect(text).not.toBe(english[i]));
    expect($('#label-sheet-routes').textContent).toContain('1');
    expect(map.render).toHaveBeenLastCalledWith(expect.anything(), { fitBounds: false });
    expect(map.relabel).toHaveBeenCalled();
    expect($('#page-planner-dest-error').hidden).toBe(true);
  });
});

describe('saved and recent journeys', () => {
  const rows = () => $$('#journey-library [data-journey]').map((b) => [b.textContent, b.getAttribute('data-saved')]);
  const fill = (input: HTMLInputElement, value: string, data: Record<string, string>) => {
    input.value = value;
    Object.assign(input.dataset, data);
  };
  const keep = (on: boolean) => {
    if ($<HTMLInputElement>('#journey-keep-time').checked !== on) click('#journey-keep-time');
  };
  const save = () => click('#journey-library [data-save]');

  it('saves with and without the time, restores with one search, renames, removes and clears', async () => {
    const { plans } = await openPlan();
    fill(origin(), 'Estacio Nord', { stopId: 'S10', lat: '41.531', lon: '2.441' });
    fill(dest(), 'Hospital Central', { stopId: 'S20', lat: '41.551', lon: '2.431' });
    $<HTMLSelectElement>('#plan-walking-speed').value = '100';
    $<HTMLInputElement>('#plan-max-walk').value = '1500';
    click('[data-pref="least_walking"]');
    await settle();
    $<HTMLInputElement>('#plan-date-val').value = '2026-12-20';
    $<HTMLInputElement>('#plan-time-val').value = '09:15';
    save();
    expect(journeys.listSaved()[0]).toMatchObject({ departureDate: null, departureTime: null, walkingSpeed: 100, maxWalkingDistance: 1500, preference: 'least_walking' });

    fill(origin(), 'Parc Sud', { stopId: 'S30' });
    fill(dest(), 'Campus Tech', { stopId: 'S40' });
    click('[data-pref="direct_only"]');
    await settle();
    keep(true);
    save();
    expect($<HTMLInputElement>('#journey-keep-time').checked).toBe(true);
    const [future, now] = journeys.listSaved();
    expect(future).toMatchObject({ departureDate: '2026-12-20', departureTime: '09:15' });

    const restore = async (id: string) => {
      const before = plans().length;
      click(`#journey-library [data-journey="${id}"]`);
      await settle();
      return plans().length - before;
    };
    fill(origin(), 'stale', { stopId: 'STALE', direction: 'Old' });
    fill(dest(), '', { extra: 'x' });
    click('#btn-page-planner-search');
    $<HTMLInputElement>('#plan-date-val').value = '';
    $<HTMLInputElement>('#plan-time-val').value = '';
    expect(await restore(future!.id)).toBe(1);
    expect([origin().value, dest().value, origin().dataset.stopId, origin().dataset.direction]).toEqual(['Parc Sud', 'Campus Tech', 'S30', undefined]);
    expect(dest().hasAttribute('aria-invalid')).toBe(false);
    expect($('[data-pref="direct_only"]').classList.contains('active')).toBe(true);
    expect($('#btn-time-future').classList.contains('active')).toBe(true);
    expect([$<HTMLInputElement>('#plan-date-val').value, $<HTMLInputElement>('#plan-time-val').value]).toEqual(['2026-12-20', '09:15']);
    expect([$<HTMLSelectElement>('#plan-walking-speed').value, $<HTMLInputElement>('#plan-max-walk').value]).toEqual(['100', '1500']);

    expect(await restore(now!.id)).toBe(1);
    expect([origin().value, dest().value]).toEqual(['Estacio Nord', 'Hospital Central']);
    expect($('[data-pref="least_walking"]').classList.contains('active')).toBe(true);
    expect($('#btn-time-now').classList.contains('active')).toBe(true);
    expect(rows().filter(([, saved]) => saved === 'false').length).toBeGreaterThan(0);

    vi.spyOn(window, 'prompt').mockReturnValue('Morning commute');
    click(`#journey-library [data-rename="${now!.id}"]`);
    expect(rows()).toContainEqual(['Morning commute', 'true']);
    click(`#journey-library [data-remove="${now!.id}"]`);
    expect(journeys.listSaved()).toHaveLength(1);

    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    click('#journey-library [data-clear]');
    expect(journeys.listSaved()).toHaveLength(1);
    expect(journeys.listRecent().length).toBeGreaterThan(0);
    confirm.mockReturnValue(true);
    click('#journey-library [data-clear]');
    expect([journeys.listSaved(), journeys.listRecent(), rows()]).toEqual([[], [], []]);
  });

  it('does not save with an end missing, and says which', async () => {
    await openPlan();
    origin().value = 'Only';
    save();
    expect(journeys.listSaved()).toEqual([]);
    expect(dest().getAttribute('aria-invalid')).toBe('true');
  });
});
