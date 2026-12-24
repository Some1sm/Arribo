/**
 * The planner page's state and actions: search, results, selection, refresh and guide.
 * Components read the boxes and call these; the map is attached when it has loaded.
 */
import { flush } from 'solid-js';
import { announceStatus } from '../../shared/a11y/announce';
import { LatestRequest } from '../../shared/api/client';
import type { Itinerary, PlanLive, PlanResponse, PlanStop } from '../../shared/api/plan';
import { t } from '../../shared/i18n/runtime';
import type { JourneyHandle } from '../../shared/journeys/JourneyLibrary';
import { connectivity, type ConnectivityEvent } from '../../shared/pwa';
import { prefersReducedMotion } from '../../shared/settings';
import type { ItineraryMap } from '../../map/itineraryMap';
import { box } from './box';
import { createEndpoints } from './endpoints';
import { failureText } from './failure';
import { isOver, liveUrl, tripState, tripTimes, troubleOf, underway, withLive, type TripState } from './follow';
import { guideSteps } from './guide';
import { linkedIndex, parseTripLink, tripHash, type TripLink } from './link';
import { createPoller } from './poller';
import { classifyFailure, fingerprint, hasRealTime, planUrl, type EndpointData, type Preference, type SearchForm, type TimeMode } from './query';
import { shareLink } from './share';
import { createSheet, isNarrow, type SheetState } from './sheet';
import { tripWords } from './TripNote';
import type { Asked, Guide, Lists, Results, View } from './view';
import { laterThan, momentOf, soonerThan } from './when';
import { createWishes, NO_WISHES } from './wishes';

export function createPlanner() {
  const view = box<View>({ kind: 'empty' });
  const active = box(0);
  const preference = box<Preference>('fastest');
  const timeMode = box<TimeMode>('now');
  const wishes = createWishes();
  /** The last search: the form may already say something else. */
  const asked = box<Asked>({ mode: 'now', at: 0, ...NO_WISHES });
  let askedForm: SearchForm | null = null;
  const hasResults = box(false);
  const routeCount = box(0);
  const summary = box<{ from: string; to: string } | null>(null);
  const hint = box({ visible: false, dismissed: false });
  const offline = box(false);
  const guide = box<Guide>({ open: false, steps: [], index: 0, originName: '', destName: '' });
  const refs: { results?: HTMLDivElement } = {};
  const lists: Lists[] = [];
  const searchRequest = new LatestRequest();
  const pollRequest = new LatestRequest();

  let itineraries: Itinerary[] = [];
  let sure = 0;
  /** What the answer says besides its trips. */
  let said: Pick<Results, 'leftOut' | 'tooLate' | 'notLinked'> = { leftOut: [], tooLate: false, notLinked: false };
  let shownFingerprint: string | null = null;
  let lastUrl: string | null = null;
  let originStop: PlanStop | null = null;
  let destStop: PlanStop | null = null;
  let generation = 0;
  let journeys: JourneyHandle | null = null;
  let map: ItineraryMap | null = null;
  let drawn: Itinerary | null = null;
  /** The visitor picked the trip: from then on it is theirs, and not only the first of a list. */
  let chosen = false;

  const sheet = createSheet({
    changed(state: SheetState) {
      for (const list of lists) {
        if (state === 'peek') list.close();
        else list.reposition();
      }
    },
    settled(state: SheetState) {
      if (state !== 'peek') for (const list of lists) list.reposition();
      map?.resized();
    },
  });

  const endpoints = createEndpoints({
    sheet,
    preference,
    search: () => void search(),
    timeMode,
    wishes,
    pin: (side, lat, lon) => map?.setPickMarker(side, lat, lon),
    picking: (on) => map?.setPicking(on),
  });

  const take = (data: PlanResponse) => {
    sure = data.itineraries?.length ?? 0;
    said = { ...said, leftOut: data.leftOut ?? [], tooLate: Boolean(data.tooLate) };
    itineraries = [...(data.itineraries ?? []), ...(data.toCheck ?? [])];
  };

  const draw = (itinerary: Itinerary, fitBounds = true) => {
    drawn = itinerary;
    map?.render(itinerary, { fitBounds });
  };
  const clearMap = () => {
    drawn = null;
    map?.clear();
  };

  /** Somebody on their way does not touch the page, and wants to know. */
  const tripTime = () => (chosen ? tripTimes(itineraries[active.now]) : null);
  const tripIsNow = () => {
    const [time, now] = [tripTime(), Date.now()];
    return !!time && time.from <= now && now < time.to;
  };

  const poller = createPoller({
    eligible: () => Boolean(lastUrl) && itineraries.length > 0 && !connectivity.isOffline() && (asked.now.mode === 'now' || tripIsNow()),
    trip: tripTime,
    realTime: () => hasRealTime(itineraries),
    generation: () => generation,
    cancel: () => pollRequest.cancel(),
    async refresh() {
      const turn = generation;
      const before = itineraries[active.now];
      const selectedId = before?.id;
      if (chosen && before && underway(before, Date.now())) return follow(before, turn);
      const data = await pollRequest.json<PlanResponse>(lastUrl!, { timeoutMs: 10000 });
      if (turn !== generation) return 'failed';
      poller.fetched();
      if (!data.success || !data.itineraries?.length) return 'failed';
      connectivity.markOnline();
      offline.set(false);
      const shown = shownFingerprint ?? fingerprint(itineraries);
      const sureBefore = sure;
      take(data);
      const selected = itineraries.findIndex((it) => it.id === selectedId);
      const lost = Boolean(selectedId && selected < 0) && !isOver(before, Date.now());
      const unchanged = selected >= 0 && fingerprint(itineraries) === shown && sure === sureBefore;
      active.set(Math.max(0, selected));
      originStop = data.originStop || originStop;
      destStop = data.destStop || destStop;
      if (unchanged && !lost) return 'unchanged';
      if (selected < 0) {
        closeGuide();
        chosen = false;
      }
      show(lost);
      if (lost && before) void sayWhyLost(before, turn);
      return 'changed';
    },
  });

  /** Asks how the trip somebody is on goes. The others of the list have left without them. */
  async function follow(trip: Itinerary, turn: number): Promise<'changed' | 'unchanged' | 'failed'> {
    const live = await pollRequest.json<PlanLive>(liveUrl(trip)!, { timeoutMs: 10000 });
    if (turn !== generation || itineraries[active.now] !== trip) return 'failed';
    poller.fetched();
    if (!live.success) return 'failed';
    connectivity.markOnline();
    offline.set(false);
    const now = withLive(trip, live, Date.now());
    const [was, is] = [view.now.kind === 'results' ? view.now.trip : null, tripState(now, Date.now())];
    if (JSON.stringify([was, trip]) === JSON.stringify([is, now])) return 'unchanged';
    itineraries = itineraries.map((it) => (it === trip ? now : it));
    show(false, is);
    if (is && was?.kind !== is.kind) announceStatus(tripWords(is), is.kind === 'left' ? 'polite' : 'assertive');
    return 'changed';
  }

  /** The search only leaves out a trip that does not work any more: this finds what happened to it. */
  async function sayWhyLost(trip: Itinerary, turn: number): Promise<void> {
    const url = liveUrl(trip);
    if (!url) return;
    const live = await pollRequest.json<PlanLive>(url, { timeoutMs: 10000 }).catch(() => null);
    if (turn !== generation || !live?.success || view.now.kind !== 'results' || !view.now.lost) return;
    const trouble = troubleOf(withLive(trip, live, Date.now()));
    if (!trouble) return;
    show(true, { ...trouble, from: null });
    announceStatus(tripWords(trouble), 'assertive');
  }

  /** A new search from where a trip went wrong, for when one gets there. */
  function searchOn(trip: TripState): void {
    if (trip.kind !== 'left' && trip.from) endpoints.startFrom(trip.from.stop, trip.from.at);
    else timeMode.set('now');
    void search();
  }

  function show(lost: boolean, trip: TripState | null = null): void {
    shownFingerprint = fingerprint(itineraries);
    view.set({
      kind: 'results',
      itineraries,
      sure,
      ...said,
      asked: asked.now,
      originName: originStop?.name || endpoints.refs.origin?.value || '',
      destName: destStop?.name || endpoints.refs.dest?.value || '',
      lost,
      trip,
    });
  }

  function choose(index: number): void {
    chosen = true;
    select(index);
  }

  function select(index: number, repaint = true): void {
    const itinerary = itineraries[index];
    if (!itinerary) return;
    active.set(index);
    if (!repaint) return;
    draw(itinerary);
    // On a phone, a full sheet would hide the route just drawn.
    if (isNarrow() && sheet.state.now === 'expanded') sheet.set('split');
    poller.reset();
    if (!poller.busy()) poller.start();
  }

  function fail(next: Exclude<View, Results>): void {
    itineraries = [];
    shownFingerprint = null;
    hint.set({ visible: false, dismissed: false });
    hasResults.set(false);
    sheet.options.set(false);
    clearMap();
    view.set(next);
    const { title, desc } = failureText(next);
    announceStatus(`${title}. ${desc}`, next.kind === 'network_error' ? 'assertive' : 'polite');
  }

  const scrollTop = () => {
    flush();
    if (refs.results) refs.results.scrollTop = 0;
  };

  /**
   * The stop that the page's own address named, to keep it there after a search. Only that one:
   * any other place may be the visitor's position, which never goes in the address.
   */
  let linkedStop: { key: string; params: string } | null = null;
  const formNow = (): SearchForm => ({
    from: endpoints.data('origin'),
    to: endpoints.data('dest'),
    preference: preference.now,
    timeMode: timeMode.now,
    time: endpoints.refs.time?.value ?? '',
    date: endpoints.refs.date?.value ?? '',
    walkingSpeed: endpoints.refs.speed?.value ?? '',
    maxWalk: endpoints.refs.maxWalk?.value ?? '',
    ...wishes.now.now,
  });
  const placeOf = (end: EndpointData) => [end.stopId, end.lat, end.lon].join();

  async function search(targetIndex = 0, link?: TripLink): Promise<void> {
    poller.stop();
    searchRequest.cancel();
    const turn = ++generation;
    chosen = Boolean(link);
    if (!endpoints.validate() || !endpoints.momentReady()) {
      // The search under way was cancelled: do not leave its spinner on.
      if (view.now.kind === 'loading') view.set({ kind: 'empty' });
      return;
    }

    hint.set({ visible: false, dismissed: false });
    clearMap();
    sheet.options.set(false);
    const form = { ...formNow(), ...(link?.trip && link.at && { trip: { id: link.trip, at: link.at } }) };
    const { from, to, without, stepFree } = form;
    asked.set({ mode: form.timeMode, at: form.timeMode === 'now' ? Date.now() : momentOf(form.date, form.time), without, stepFree });
    askedForm = form;
    view.set({ kind: 'loading' });
    announceStatus(t('plan.calculating'), 'polite');

    const url = planUrl(form);
    try {
      const data = await searchRequest.json<PlanResponse>(url, { parseErrorBody: true });
      if (turn !== generation) return;
      if (!data.success) {
        fail({ kind: 'not_found', serverMessage: data.error || data.message || null });
        scrollTop();
        return;
      }
      take(data);
      journeys?.record(endpoints.trip());
      if (!itineraries.length) {
        fail({ kind: 'no_routes', serverMessage: data.message || null, asked: asked.now });
        scrollTop();
        return;
      }

      map?.clearPickMarkers();
      sheet.options.set(false);
      hasResults.set(true);
      lastUrl = url;
      originStop = data.originStop ?? null;
      destStop = data.destStop ?? null;
      poller.fetched();
      poller.reset();
      summary.set({ from: from.value, to: to.value });
      routeCount.set(itineraries.length);
      // A phone shows the routes over the whole sheet before drawing the first one.
      sheet.collapseSearch(true);
      if (isNarrow()) sheet.set('expanded');
      hint.set({ visible: itineraries.length > 1, dismissed: false });
      connectivity.markOnline();

      if (link) targetIndex = linkedIndex(itineraries, link);
      said.notLinked = Boolean(link) && targetIndex < 0;
      if (said.notLinked) chosen = false;
      const index = targetIndex >= 0 && targetIndex < itineraries.length ? targetIndex : 0;
      active.set(index);
      show(false);
      announceStatus([
        said.notLinked ? t('plan.linkGone') : '',
        t(itineraries.length === 1 ? 'plan.announceResultsOne' : 'plan.announceResultsMany', { n: itineraries.length }),
      ].filter(Boolean).join(' '), 'polite');
      scrollTop();
      // The map draws in a task of its own: the routes are on the screen first, and a tap is not held up.
      setTimeout(() => { if (turn === generation && active.now === index) select(index); });
      poller.start();
      // A link's address stays: it holds the points that the names alone do not say.
      if (!link) window.history.replaceState({}, '', `${window.location.pathname}?from=${encodeURIComponent(from.value)}${linkedStop?.key === placeOf(from) ? linkedStop.params : ''}&to=${encodeURIComponent(to.value)}&itin=${index}`);
    } catch (err) {
      if ((err as { name?: string }).name === 'AbortError' || turn !== generation) return;
      fail(classifyFailure(err, navigator.onLine !== false));
    }
  }

  /** The trips after the ones shown, or before them; null when there is no saying. */
  const around = { later: laterThan, earlier: soonerThan } as const;
  const momentAround = (side: keyof typeof around) => around[side](itineraries.slice(0, sure), said.tooLate ? 'future' : asked.now.mode, said.tooLate ? 0 : asked.now.at);

  async function move(side: keyof typeof around): Promise<void> {
    const at = momentAround(side);
    if (at === null) return;
    const before = asked.now;
    endpoints.setMoment(side === 'later' ? 'future' : 'arrive', at);
    await search();
    if (view.now.kind === 'no_routes') view.set({ ...view.now, before });
    flush();
    // The buttons are new ones: who uses the keyboard stays where they were.
    if (document.activeElement === document.body) (document.getElementById(`plan-${side}`) ?? refs.results)?.focus();
  }

  /** Back to the trips from which there were no later or earlier ones. */
  function goBack({ mode, at }: Asked): void {
    if (mode === 'now') timeMode.set('now');
    else endpoints.setMoment(mode, at);
    void search();
  }

  function share(index: number): void {
    const itinerary = itineraries[index];
    if (itinerary && askedForm) shareLink(askedForm, `${window.location.origin}/plan${tripHash(askedForm, itinerary)}`);
  }

  /** Whether the address is a link to a trip, which is then searched. */
  function openLink(): boolean {
    const link = parseTripLink(window.location.hash);
    if (!link) return false;
    endpoints.fill(link);
    void search(0, link);
    return true;
  }

  function setPreference(next: Preference): void {
    preference.set(next);
    endpoints.searchIfFilled();
  }

  function pan(): void {
    const current = guide.now;
    const coord = current.steps[current.index]?.coord;
    if (coord) map?.panTo(coord, !prefersReducedMotion());
  }

  function startGuide(index: number): void {
    const itinerary = itineraries[index];
    if (!itinerary) return;
    choose(index);
    guide.set({
      open: true,
      steps: guideSteps(itinerary),
      index: 0,
      originName: endpoints.refs.origin?.value.trim() ?? '',
      destName: endpoints.refs.dest?.value.trim() ?? '',
    });
    pan();
  }

  function closeGuide(): void {
    guide.set({ ...guide.now, open: false });
  }

  function stepGuide(by: 1 | -1): void {
    const current = guide.now;
    const next = current.index + by;
    if (next >= current.steps.length) {
      closeGuide();
    } else if (next >= 0) {
      guide.set({ ...current, index: next });
      pan();
    }
  }

  return {
    view,
    active,
    preference,
    timeMode,
    wishes,
    asked,
    hasResults,
    routeCount,
    summary,
    hint,
    offline,
    guide,
    sheet,
    endpoints,
    refs,
    lists,
    search,
    searchOn,
    move,
    /** Before now there is nothing to take, and before the soonest neither. */
    canMove: ({ mode }: Asked, tooLate: boolean, side: keyof typeof around) => momentAround(side) !== null && (side === 'later' || (mode !== 'now' && !tooLate)),
    clearWishes(): void {
      wishes.set(NO_WISHES);
      void search();
    },
    goBack,
    share,
    select: choose,
    setPreference,
    startGuide,
    closeGuide,
    stepGuide,
    count: () => itineraries.length,
    setJourneys(handle: JourneyHandle): void {
      journeys = handle;
    },
    attachMap(next: ItineraryMap): void {
      map = next;
      if (drawn) next.render(drawn, { fitBounds: true });
      if (endpoints.pickMode.now) next.setPicking(true);
    },
    /** The text on the map is in another language now. */
    relabel(): void {
      if (drawn) map?.render(drawn, { fitBounds: false });
      map?.relabel();
    },
    visibilityChanged: () => poller.visibilityChanged(),
    /** Offline stops the refreshing; the browser coming back online asks at once. */
    connectivityChanged({ offline: lost, recovered }: ConnectivityEvent): void {
      offline.set(lost);
      if (lost) poller.stop();
      else if (recovered && lastUrl) {
        void poller.refresh();
        poller.start();
      }
    },
    openLink,
    start(): void {
      if (openLink()) return;
      // The page of a stop gives one end, in the fragment: robots do not follow those.
      const params = new URLSearchParams(window.location.search || window.location.hash.slice(1));
      const from = params.get('from') || params.get('origin');
      const to = params.get('to') || params.get('dest') || params.get('destination');
      const itin = parseInt(params.get('itin') ?? '', 10);
      if (from) {
        const origin = endpoints.refs.origin!;
        origin.value = from;
        // A stop's own link says which stop: the name alone may be several.
        for (const [key, name] of [['stopId', 'fromStop'], ['lat', 'fromLat'], ['lon', 'fromLon']] as const) {
          const value = params.get(name);
          if (value) origin.dataset[key] = value;
        }
        const kept = ['fromStop', 'fromLat', 'fromLon'].filter((name) => params.get(name));
        if (params.get('fromStop')) linkedStop = { key: placeOf(endpoints.data('origin')), params: kept.map((name) => `&${name}=${encodeURIComponent(params.get(name)!)}`).join('') };
      }
      if (to) {
        const dest = endpoints.refs.dest!;
        dest.value = to;
        for (const [key, name] of [['lat', 'toLat'], ['lon', 'toLon']] as const) {
          const value = params.get(name);
          if (value) dest.dataset[key] = value;
        }
      }
      if (from && to) void search(Number.isNaN(itin) ? 0 : itin);
    },
    dispose(): void {
      poller.stop();
      searchRequest.dispose();
      endpoints.dispose();
      sheet.dispose();
    },
  };
}

export type Planner = ReturnType<typeof createPlanner>;
