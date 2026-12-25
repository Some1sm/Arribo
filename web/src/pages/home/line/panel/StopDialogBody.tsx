/** The departures of one stop, with the previous and next stop, favourite and alarm. */
import { createEffect, createMemo, createSignal, Show } from 'solid-js';
import { isAbortError, LatestRequest } from '../../../../shared/api/client';
import { linePath, stopId, type LineStop } from '../../../../shared/api/line';
import type { ServiceToday } from '../../../../shared/api/service';
import { isRailLineId } from '../../../../shared/colors';
import { parseCoord, parseCoordPair } from '../../../../shared/coords';
import { t } from '../../../../shared/i18n/runtime';
import { stopLink } from '../../../../shared/stopPages';
import { Dialog } from '../../../../shared/ui/Dialog';
import { ServiceNote } from '../../../../shared/ui/ServiceNote';
import { StopNotices } from '../../../../shared/ui/StopNotices';
import { activeAlarm, toggleAlarm } from '../../state/alarm';
import { closeStop, inspectedStop, inspectStop, type StopRequest } from '../../state/dialogs';
import { favorites } from '../../state/favorites';
import { isTabVisible, onWake } from '../../state/fleet';
import { chooseTarget, lineView, vehiclesNow } from '../../state/line';
import { withLineMap } from '../../state/lineMap';
import { activeLine, direction } from '../../state/route';
import type { BoardDeparture } from './departureModel';
import { DepartureRows } from './DepartureRows';
import { HubConnections } from './HubConnections';
import { LaterDepartures } from './LaterDepartures';
import { resolveVehicle } from './resolve';
import { held } from '../../../../shared/ui/held';
import { noneSoon } from '../../../../shared/laterDay';
import { ClosedBanner } from './ClosedBanner';

interface Board extends ServiceToday {
  departures?: BoardDeparture[];
  stop?: { name?: string; lat?: number; lon?: number };
}

type Answer = { key: string; board: Board | null; error: 'rail' | 'fetch' | null };

const CACHE = 50;
/** As the line behind it. */
const REFRESH_MS = 30_000;
/** Minutes counted longer ago than this are not shown. */
const BOARD_TTL_MS = 60_000;
const cache = new Map<string, { at: number; board: Board }>();

/** The stop of the open line the request means, by its position when a stop appears twice. */
function locate(stops: readonly LineStop[], request: StopRequest): number {
  const { seq, id } = request;
  if (seq && Number.isInteger(seq) && seq >= 1 && seq <= stops.length) return seq - 1;
  return stops.findIndex((s) => stopId(s) === id);
}

/** The nearest stop before (-1) or after (+1) that is not this one; the list is a circle. */
function neighbour(stops: readonly LineStop[], index: number, id: string, step: 1 | -1): { stop: LineStop; seq: number } | null {
  const n = stops.length;
  if (n <= 1 || index < 0) return null;
  for (let i = 1; i < n; i++) {
    const at = (index + step * i + n * i) % n;
    const stop = stops[at]!;
    if (stopId(stop) !== id) return { stop, seq: at + 1 };
  }
  return null;
}

export default function StopDialogBody() {
  const request = new LatestRequest();
  const [answer, setAnswer] = createSignal<Answer | null>(null);
  // Closing keeps the last stop on screen: the backdrop fades out with its content.
  const shown = createMemo((before: StopRequest | null | undefined) => inspectedStop() ?? before ?? null);

  const at = createMemo(() => {
    const wanted = shown();
    if (!wanted) return null;
    const view = lineView();
    const stops = view && view.line === activeLine() ? view.stops : [];
    const index = locate(stops, wanted);
    const stop = index >= 0 ? stops[index]! : null;
    return { wanted, stops, index, stop, id: wanted.id, name: wanted.name || stop?.name || t('stop.fallbackName') };
  });

  const wantedKey = createMemo(() => {
    const open = inspectedStop();
    if (!open) return null;
    const line = activeLine();
    return { open, line, direction: String(direction()), key: `${line}_${direction()}_${open.id}` };
  }, { equals: (a, b) => a?.key === b?.key && a?.open === b?.open });

  createEffect(wantedKey, (current) => {
    if (!current) return undefined;
    const { open, line, key } = current;
    let dir = current.direction || '0';
    if (dir === 'both' && open.direction) dir = open.direction;
    const url = line
      ? linePath(line, `/stop/${encodeURIComponent(open.id)}/departures?direction=${dir}`)
      : `/api/mataro/stop/${encodeURIComponent(open.id)}/departures`;
    const recent = () => {
      const kept = cache.get(key);
      return kept && Date.now() - kept.at < BOARD_TTL_MS ? kept.board : null;
    };
    const showKnown = () => {
      const board = recent();
      setAnswer(board ? { key, board, error: null } : null);
    };
    // One failed refresh changes nothing; what is on the screen goes when it is old.
    const unanswered = (error: 'rail' | 'fetch') => { if (!recent()) setAnswer({ key, board: null, error }); };
    const ask = () => request
      .board<{ success?: boolean; data?: Board }>(url, (res) => {
        if (res.success && res.data) {
          cache.delete(key);
          if (cache.size >= CACHE) cache.delete(cache.keys().next().value!);
          cache.set(key, { at: Date.now(), board: res.data });
          setAnswer({ key, board: res.data, error: null });
        } else if (isRailLineId(line)) {
          // A station whose timetable cannot be read: an empty board would read as "no trains".
          unanswered('rail');
        } else {
          unanswered('fetch');
        }
      })
      .catch((err: unknown) => {
        if (isAbortError(err)) return;
        console.error('Stop departures fetch error:', err);
        unanswered('fetch');
      });
    showKnown();
    void ask();
    const timer = setInterval(() => { if (isTabVisible()) void ask(); }, REFRESH_MS);
    const offWake = onWake(() => {
      showKnown();
      void ask();
    });
    return () => {
      clearInterval(timer);
      offWake();
      request.cancel();
    };
  });

  const current = createMemo(() => {
    const got = answer();
    return got && got.key === `${activeLine()}_${direction()}_${shown()?.id}` ? got : null;
  });
  /** A closed stop that is not one of the line's any more. */
  const closed = createMemo(() => {
    const id = shown()?.id;
    return at()?.stop ? null : lineView()?.data.closedStops?.find((s) => stopId(s) === id) ?? current()?.board?.stopClosed ?? null;
  });

  let closeButton: HTMLButtonElement | undefined;
  const departures = () => current()?.board?.departures ?? (current()?.board ? [] : null);
  const rows = held(departures);
  const badge = () => {
    if (current()?.error === 'rail') return '—';
    const list = departures();
    return list ? t(list.length === 1 ? 'dep.countOne' : 'dep.count', { n: list.length }) : null;
  };
  const previous = createMemo(() => {
    const a = at();
    return a ? neighbour(a.stops, a.index, a.id, -1) : null;
  });
  const following = createMemo(() => {
    const a = at();
    return a ? neighbour(a.stops, a.index, a.id, 1) : null;
  });
  const go = (to: { stop: LineStop; seq: number } | null) => {
    if (!to) return;
    inspectStop({ id: stopId(to.stop), name: to.stop.name, seq: to.seq });
    const coords = parseCoordPair(to.stop.lat, to.stop.lon);
    if (coords) withLineMap((map) => map.focusStop(coords.lat, coords.lon));
  };
  const coords = () => {
    const data = current()?.board?.stop;
    const own = at()?.stop;
    return { lat: parseCoord(data?.lat ?? own?.lat), lon: parseCoord(data?.lon ?? own?.lon) };
  };
  const mapsHref = () => {
    const stop = current()?.board?.stop;
    return stop?.lat && stop.lon ? `https://www.google.com/maps/search/?api=1&query=${stop.lat},${stop.lon}` : '#';
  };
  const stopSeq = () => {
    const a = at();
    return a?.stop?.seq || (a && a.index >= 0 ? a.index + 1 : null);
  };
  const resolve = (dep: BoardDeparture, index: number) => {
    const view = lineView();
    const a = at();
    if (!view || !a) return null;
    return resolveVehicle(dep, { stopSeq: stopSeq(), stopId: a.id, index }, view.data.activeBuses ?? vehiclesNow(), view.stops);
  };

  const favorite = () => favorites.isFavoriteStop(shown()?.id);
  const toggleFavorite = () => {
    const a = at();
    const line = activeLine();
    if (a) favorites.toggleStop(a.id, a.name, line ? [line] : []);
  };
  const favoriteTitle = () => t(favorite() ? 'modal.favRemoveTitle' : 'modal.favAddTitle');
  const alarmOn = () => activeAlarm()?.id === shown()?.id;
  const setAlarm = () => {
    const a = at();
    if (!a) return;
    const data = current()?.board?.stop;
    toggleAlarm({ id: a.id, name: a.stop?.name || data?.name || t('stop.fallbackName'), lat: coords().lat, lon: coords().lon });
  };

  return (
    <Dialog class="stop-modal-backdrop" id="stop-modal-backdrop" aria-labelledby="modal-stop-title" open={inspectedStop() !== null} onClose={closeStop} initialFocus={() => closeButton}>
      <div class="stop-modal">
        <div class="stop-modal-nav-bar">
          <button type="button" class="btn-stop-nav" id="modal-prev-stop-btn" title={t('modal.prevStopTitle')} disabled={!previous()} onClick={() => go(previous())}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="15 18 9 12 15 6" /></svg>
            <span class="stop-nav-label" id="modal-prev-stop-name">{previous()?.stop.name ?? t('inspect.start')}</span>
          </button>

          <span class="stop-nav-seq-badge" id="modal-stop-seq-badge">
            {(at()?.index ?? -1) >= 0 ? t('inspect.seq', { n: at()!.index + 1, total: at()!.stops.length }) : t('stop.fallbackName')}
          </span>

          <div class="stop-modal-nav-right">
            <button type="button" class="btn-stop-nav" id="modal-next-stop-btn" title={t('modal.nextStopTitle')} disabled={!following()} onClick={() => go(following())}>
              <span class="stop-nav-label" id="modal-next-stop-name">{following()?.stop.name ?? t('inspect.end')}</span>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6" /></svg>
            </button>
            <button type="button" class="modal-close-btn stop-modal-close-btn" id="modal-close-btn" ref={(el) => { closeButton = el; }} aria-label={t('common.closeWindow')} title={t('common.close')} onClick={closeStop}>&times;</button>
          </div>
        </div>

        <div class="target-badge" id="modal-stop-badge">{t('modal.stopBadge')}</div>
        <div class="stop-modal-head-row">
          <div>
            <h3 class="target-name stop-modal-title" id="modal-stop-title">{at()?.name}</h3>
            <p class="target-subname nerd-only stop-modal-subtitle" id="modal-stop-subtitle">{t('inspect.codeId', { code: shown()?.id || '--' })}</p>
          </div>
        </div>

        <Show when={at()?.stop?.isCancelled}>
          <div class="cancelled-stop-banner">
            <span class="cancelled-stop-banner-icon">⚠️</span>
            <div><strong>{t('dep.cancelledTitle')}</strong> {t('dep.cancelledText')}</div>
          </div>
        </Show>
        <Show when={closed()}>{(stop) => <ClosedBanner stop={stop()} />}</Show>
        <StopNotices list={current()?.board?.stopNotices} />

        <div class="stop-modal-arrivals-wrap" hidden={Boolean(closed())}>
          <div class="stop-modal-arrivals-head">
            <h4 id="modal-arrivals-heading" class="stop-modal-arrivals-heading">{t('modal.arrivalsHeading')}</h4>
            <span class="dep-type-badge" id="modal-departures-count-badge">
              <Show when={badge() !== null} fallback={<span class="loading-spinner-inline loading-spinner-inline--xs" />}>{badge()}</Show>
            </span>
          </div>
          <div class="departures-list stop-modal-departures-list" id="modal-departures-list" tabindex="0" role="region" aria-labelledby="modal-arrivals-heading">
            <Show
              when={departures()}
              fallback={(
                <Show
                  when={current()?.error}
                  fallback={<div class="departures-loading-placeholder"><span class="loading-spinner-inline" /> {t('stop.loadDepartures')}</div>}
                >
                  <Show when={current()?.error === 'rail'} fallback={<div class="modal-departures-error">{t('inspect.fetchError')}</div>}>
                    <p class="rail-departures-note">{t('inspect.railError')}</p>
                  </Show>
                </Show>
              )}
            >
              <Show when={rows().length} fallback={<Show when={!current()?.board?.sourceDown}><div class="modal-departures-empty">{noneSoon(current()?.board)}</div></Show>}>
                <DepartureRows
                  departures={rows()}
                  stopSeq={stopSeq()}
                  stopId={shown()?.id}
                  lineBadge
                  destinations
                  resolve={resolve}
                />
              </Show>
              <ServiceNote of={current()?.board} />
              <LaterDepartures of={current()?.board} stopId={shown()?.id} destinations />
            </Show>
          </div>
        </div>

        <HubConnections
          open={inspectedStop() !== null}
          lat={parseCoord(at()?.stop?.lat ?? at()?.stop?.latitude)}
          lon={parseCoord(at()?.stop?.lon ?? at()?.stop?.longitude)}
          lineId={activeLine()}
        />

        <Show when={shown()?.id && activeLine() && !closed()}>
          <a class="stop-page-link" id="modal-stop-page" href={stopLink(String(activeLine()), String(shown()?.id))}>{t('modal.stopPage')}</a>
        </Show>

        <Show when={alarmOn()}>
          <p class="u-text-xs u-text-muted" id="modal-alarm-note">{t('alarm.keepOpen')}</p>
        </Show>
        <div class="modal-actions-footer modal-actions-footer-bar">
          <div class="modal-actions-footer-group">
            <button
              type="button"
              class="btn-set-favorite-target"
              id="modal-set-target-btn"
              hidden={Boolean(closed())}
              title={t('modal.setTargetTitle')}
              onClick={() => {
                const id = shown()?.id;
                if (id) chooseTarget(id);
                closeStop();
              }}
            >
              {t('modal.setTarget')}
            </button>
            <button
              type="button"
              class={['btn-toggle-favorite-action', { 'is-favorite': favorite() }]}
              id="modal-footer-fav-btn"
              title={favoriteTitle()}
              aria-label={t('modal.favAddTitle')}
              onClick={toggleFavorite}
            >
              <span class="fav-action-icon" id="modal-footer-fav-icon">{favorite() ? '⭐' : '☆'}</span>
              <span id="modal-footer-fav-text">{t(favorite() ? 'fav.label' : 'modal.favAddText')}</span>
            </button>
            <button type="button" class={['btn-proximity-alarm', { active: alarmOn() }]} id="modal-proximity-alarm-btn" title={t('modal.alarmTitle')} onClick={setAlarm}>
              <span class="alarm-icon">⏰</span>
              <span id="modal-alarm-btn-text">{t(alarmOn() ? 'modal.alarmOn' : 'modal.alarmOff')}</span>
            </button>
            <a id="modal-maps-link" href={mapsHref()} target="_blank" rel="noopener noreferrer" class="maps-link" title={t('stop.mapsTitle')}>
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 10c0 7-9 13-9 13s-9-6-9-13a9 9 0 0 1 18 0z" /><circle cx="12" cy="10" r="3" /></svg>
              <span>Google Maps</span>
            </a>
          </div>
        </div>
      </div>
    </Dialog>
  );
}
