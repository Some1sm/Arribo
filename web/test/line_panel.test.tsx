/**
 * The mounted line view: banner and reliability (app_alerts_eta_alarms), the rail notices drawer,
 * the stop picker and station board (main_screen_tracking_vm), the outage banner
 * (app_sse_routing_offline) and the stop dialog (modal_focus_manager, departure_renderer).
 */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { namespaces } from '../src/pages/home/Page';
import LineView from '../src/pages/home/line/LineView';
import { statsView } from '../src/pages/home/line/panel/lineStats';
import { StopDialog } from '../src/pages/home/line/StopDialog';
// Its code loads with the first stop: read before the tests, which count turns and not time.
import '../src/pages/home/line/panel/StopDialogBody';
import { closeStop, inspectStop, inspectedStop } from '../src/pages/home/state/dialogs';
import { leaveLine, showLine, targetStopId } from '../src/pages/home/state/line';
import { setExplore, toggleExplore } from '../src/pages/home/state/explore';
import { openLine } from '../src/pages/home/state/route';
import { checkUpstream } from '../src/pages/home/state/fleet';
import { clearSharedCache } from '../src/shared/api/client';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { reply, until } from './helpers';
import { stubCanvas } from './mapStubs';

const stops = [
  { id: 's1', name: 'Alfa', seq: 1, lat: 41.53, lon: 2.44 },
  { id: 's2', name: '<b>Beta</b>', seq: 2, lat: 41.54, lon: 2.45 },
  { id: 's3', name: 'Gamma', seq: 3, lat: 41.55, lon: 2.46 },
];
const departure = { departureTime: '12:05', minutesAway: 3, destination: 'Gamma', isRealTime: false };
let visits = 19;
let requests: string[] = [];
let outage = false;

const api = (url: string): Response => {
  requests.push(url);
  if (url.startsWith('/api/ready')) return reply(outage ? { status: 'degraded', upstream: { canaryOk: false } } : { status: 'ready' });
  if (url.startsWith('/api/line/3/stats')) return reply({ success: true, stats: { totalVisits: visits, latePct: 32, avgDelayMins: 3 } });
  if (url.startsWith('/api/line/3/target-eta')) {
    return reply({ success: true, data: { targetStop: stops[1], upcomingDepartures: Array.from({ length: 6 }, () => departure), nextBus: departure, holiday: { kind: 'season' } } });
  }
  if (url.startsWith('/api/line/3/stop/')) return reply({ success: true, data: { departures: [departure], stop: { name: 'Alfa', lat: 41.53, lon: 2.44 } } });
  if (url.startsWith('/api/line/3?')) {
    return reply({
      success: true,
      data: {
        id: '3', code: 'L3', name: 'Serra', color: '#808080', stops, activeBuses: [],
        disruptions: [{ title: '<i>Obres</i> &amp; talls', severity: 'warning', linesAffected: ['3'] }],
      },
    });
  }
  if (url.startsWith('/api/line/fgc')) {
    if (url.includes('/stop/')) return reply({ success: false }, 500);
    if (url.includes('/stats')) return reply({ success: true, stats: { totalVisits: 40, latePct: 8, avgDelayMins: 1 } });
    return reply({
      success: true,
      data: {
        id: 'L6', lineRef: 'fgc:L6', code: 'L6', mode: 'rail', agencyId: 'fgc', stops, activeBuses: [],
        railAlerts: [
          { header: 'Obres', description: 'Sense trens a Beta', lang: 'es', url: 'https://example.org/a' },
          { header: 'Altra', description: 'x', url: 'javascript:alert(1)' },
        ],
      },
    });
  }
  return reply({ success: false }, 404);
};

let dispose: () => void;
const $ = <T extends HTMLElement = HTMLElement>(s: string) => document.querySelector<T>(s)!;
const settle = async (check: () => boolean) => {
  await until(() => { flush(); return check(); });
  expect(check()).toBe(true);
};

beforeAll(async () => {
  localStorage.clear();
  clearSharedCache();
  stubs();
  window.scrollTo = () => {};
  Element.prototype.scrollIntoView = () => {};
  await initI18n(namespaces);
  await setLang('en');
  openLine('3', '1');
  dispose = render(() => <><LineView active /><StopDialog /></>, document.body);
  showLine();
  await settle(() => $('#dep-count-badge')?.textContent === '5 departures');
});
afterAll(() => {
  closeStop();
  leaveLine();
  dispose();
  vi.unstubAllGlobals();
});
const stubs = () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => api(String(url))));
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  stubCanvas();
};
beforeEach(stubs);
afterEach(() => flush());

describe('a town line', () => {
  it('draws the frame in the reading order of the page', () => {
    expect([...document.querySelectorAll('.line-workspace-panel [data-workspace-card]')].map((e) => (e as HTMLElement).dataset.workspaceCard)
      .slice(0, 2)).toEqual(['target', 'departures']);
    expect($('#active-line-badge').textContent).toBe('L3');
    expect(document.querySelectorAll('#departures-list-container .departure-item')).toHaveLength(5);
  });

  it('the picker names the stop the answer is about, with names as text', async () => {
    await settle(() => $<HTMLSelectElement>('#target-stop-select').value === 's2');
    expect($('#target-stop-select').querySelector('b')).toBeNull();
    const select = $<HTMLSelectElement>('#target-stop-select');
    select.value = 's3';
    select.dispatchEvent(new Event('change', { bubbles: true }));
    flush();
    expect(targetStopId()).toBe('s3');
  });

  it('says under the next buses why their times are not certain', async () => {
    await settle(() => Boolean($('.service-note')));
    expect(document.querySelector('.service-note')!.textContent).toContain('winter times');
  });

  it('under 20 visits there is no percentage', async () => {
    await settle(() => $('#line-stat-pill').title !== '' && requests.some((u) => u.includes('/stats')));
    expect($('#line-stat-delay-val').textContent).toBe('--');
    expect($('#line-stat-avg-val').textContent).toBe('-- min');
    expect($('#line-stat-pill').title).toContain('19');
    expect(statsView({ totalVisits: 20, latePct: 18 }).level).toBe('moderate');
    expect(statsView({ totalVisits: 20, latePct: 32 }).level).toBe('severe');
    expect(statsView({ totalVisits: 20, latePct: 8 }).level).toBe('');
    expect(statsView(null).latePct).toBeNull();
  });

  it('shows the notice as text and lets it be dismissed', async () => {
    const banner = $('#route-disruption-banner');
    await settle(() => banner.style.display === 'flex');
    expect($('#disruption-banner-title').textContent).toContain('Obres & talls');
    expect(banner.querySelector('i')).toBeNull();
    $('#btn-dismiss-disruption-banner').click();
    flush();
    expect(banner.style.display).toBe('none');
  });

  it('the stop dialog opens with the stop, walks to its neighbours, encodes the id and closes on Escape', async () => {
    const opener = $<HTMLSelectElement>('#target-stop-select');
    opener.focus();
    inspectStop({ id: 's1', name: 'Alfa', seq: 1 });
    await settle(() => $('#modal-departures-count-badge')?.textContent === '1 departure');
    expect($('#stop-modal-backdrop').classList.contains('active')).toBe(true);
    expect($('#modal-departures-list .departure-item .dep-dest')).not.toBeNull();
    expect($('#modal-maps-link').getAttribute('href')).toBe('https://www.google.com/maps/search/?api=1&query=41.53,2.44');
    expect($('#modal-prev-stop-name').textContent).toBe('Gamma');
    $('#modal-next-stop-btn').click();
    await settle(() => $('#modal-stop-title').textContent === '<b>Beta</b>');
    expect(requests.some((u) => u.startsWith('/api/line/3/stop/s2/departures?direction=1'))).toBe(true);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    await settle(() => inspectedStop() === null);
    expect($('#stop-modal-backdrop').classList.contains('active')).toBe(false);
  });

  it('keeps favourites of the stop and sets it as target', async () => {
    inspectStop({ id: 's1', name: 'Alfa', seq: 1 });
    await settle(() => $('#modal-stop-title').textContent === 'Alfa');
    $('#modal-footer-fav-btn').click();
    await settle(() => $('#modal-footer-fav-btn').classList.contains('is-favorite'));
    $('#modal-set-target-btn').click();
    flush();
    expect(targetStopId()).toBe('s1');
    expect(inspectedStop()).toBeNull();
  });

  it('phone tabs choose the section, with arrows too', () => {
    const tab = (name: string) => $(`#mobile-sheet-tabs [data-sheet-tab="${name}"]`);
    tab('stops').click();
    flush();
    expect(document.body.dataset.mobileSheetTab).toBe('stops');
    expect(tab('stops').getAttribute('aria-selected')).toBe('true');
    tab('stops').dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }));
    flush();
    expect(document.body.dataset.mobileSheetTab).toBe('departures');
    expect(document.activeElement).toBe(tab('departures'));
  });

  it('the wide map puts the panels out of reach, and Escape returns', async () => {
    toggleExplore();
    await settle(() => document.body.classList.contains('is-line-map-explore'));
    expect($('#view-active-line .line-workspace-panel').inert).toBe(true);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    await settle(() => !document.body.classList.contains('is-line-map-explore'));
    expect($('#view-active-line .line-workspace-panel').inert).toBe(false);
    setExplore(false);
  });

  it('says when the bus feed is down', async () => {
    outage = true;
    await checkUpstream();
    await settle(() => $('#upstream-outage-banner').style.display === 'flex');
    outage = false;
    await checkUpstream();
    await settle(() => $('#upstream-outage-banner').style.display === 'none');
  });
});

describe('a train line', () => {
  it('asks by the full reference, lists its notices with web links only and says when the board fails', async () => {
    requests = [];
    openLine('fgc:L6');
    showLine();
    await settle(() => $('#departures-list-container .rail-departures-note') !== null);
    expect(requests).toContain('/api/line/fgc%3AL6/stats');
    await settle(() => $('#line-stat-delay-val').textContent === '8%');

    await settle(() => $('#rail-alerts-drawer') !== null);
    expect($('#rail-alerts-drawer').getAttribute('aria-hidden')).toBe('true');
    expect($('#disruption-banner-title').textContent).toContain('[ES]');
    const links = [...document.querySelectorAll('#rail-alerts-list a')].map((a) => a.getAttribute('href'));
    expect(links).toEqual(['https://example.org/a']);
    $('#btn-view-disruption-details').click();
    flush();
    expect($('#rail-alerts-drawer').classList.contains('is-open')).toBe(true);
    expect($('#btn-view-disruption-details').getAttribute('aria-expanded')).toBe('true');
    // The bus feed's outage banner is not about trains.
    expect($('#upstream-outage-banner').style.display).toBe('none');
  });
});
