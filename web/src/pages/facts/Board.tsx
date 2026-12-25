/** The next departures of a place, of all its lines, in the words of the line view's boards. */
import { createMemo, createSignal, For, Show } from 'solid-js';
import { pagePath } from '../../shared/address';
import { isAbortError, LatestRequest, LIVE_AGAIN_MS, LIVE_TRIES } from '../../shared/api/client';
import { stopBoardUrl, type StopBoard } from '../../shared/api/places';
import { catalanClock, clockText, nextFromTimetable } from '../../shared/factsDay';
import { lang, t } from '../../shared/i18n/runtime';
import { creditText } from '../../shared/i18n/serverText';
import { connectivity } from '../../shared/pwa';
import { departureModel, type BoardDeparture } from '../home/line/panel/departureModel';

const EVERY_MS = 20_000;
/** After this an answer says nothing of now: a page kept in memory, or a phone that slept. */
const OLD_MS = 60_000;
const ROWS = 8;

interface Row {
  code: string;
  color: string;
  ink: string;
  href: string;
  departure: BoardDeparture;
}
interface Shown {
  rows: Row[];
  /** When there are none: the next ones, on another day. */
  later?: Row[];
  /** No answer: the rows are the timetable's. */
  failed: boolean;
  /** A line is missing from the rows: its operator does not answer. */
  silent?: boolean;
  sources: string[];
}

function rowsOf(board: StopBoard, departures = board.departures): Row[] {
  return departures.flatMap((d) => {
    const line = board.lines[d.line];
    return line ? [{ code: line.code, color: line.color, ink: line.ink, href: pagePath('line', line.page, lang()), departure: d as BoardDeparture }] : [];
  });
}

export function createBoard(slug: string, article: HTMLElement) {
  const [shown, setShown] = createSignal<Shown | null>(null);
  const request = new LatestRequest();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let answeredAt = 0;
  let stopped = false;
  let ready = () => {};
  const first = new Promise<void>((done) => { ready = done; });

  const show = (next: Shown) => {
    setShown(next);
    ready();
  };
  const timetable = () => {
    const now = catalanClock();
    show({
      failed: true,
      sources: [],
      rows: nextFromTimetable(article, Date.now(), 24).map((d) => ({
        ...d,
        departure: { destination: d.toward, departureTime: clockText(d.at), minutesAway: Math.round((d.at - now) / 60) % 1440, isRealTime: false },
      })),
    });
  };
  const ask = async (tries = 0): Promise<void> => {
    clearTimeout(timer);
    if (stopped || document.visibilityState === 'hidden') return;
    let wait = EVERY_MS;
    try {
      const board = await request.json<StopBoard>(stopBoardUrl(slug), { timeoutMs: 12000 });
      if (stopped) return;
      connectivity.markOnline();
      answeredAt = Date.now();
      show({ rows: rowsOf(board), later: rowsOf(board, board.laterDepartures ?? []), failed: false, silent: board.sourceDown, sources: board.sources ?? [] });
      if (board.livePending && tries < LIVE_TRIES) {
        timer = setTimeout(() => { void ask(tries + 1); }, LIVE_AGAIN_MS);
        return;
      }
    } catch (err) {
      if (isAbortError(err) || stopped) return;
      if (Date.now() - answeredAt > OLD_MS) timetable();
      wait = EVERY_MS / 2;
    }
    timer = setTimeout(() => { void ask(); }, wait);
  };
  /** Back on the screen: what is old goes before the new answer comes. */
  const wake = () => {
    if (document.visibilityState === 'hidden') {
      clearTimeout(timer);
      return;
    }
    if (answeredAt && Date.now() - answeredAt > OLD_MS) timetable();
    void ask();
  };
  document.addEventListener('visibilitychange', wake);
  // Also sent when the page opens, and that answer is already on its way.
  const back = (event: PageTransitionEvent) => { if (event.persisted) wake(); };
  window.addEventListener('pageshow', back);
  const offline = connectivity.subscribe(({ recovered }) => { if (recovered) void ask(); });
  void ask();

  return {
    shown,
    first,
    stop(): void {
      stopped = true;
      clearTimeout(timer);
      request.cancel();
      offline();
      document.removeEventListener('visibilitychange', wake);
      window.removeEventListener('pageshow', back);
    },
  };
}

function BoardRow(props: { row: Row; index: number }) {
  const model = createMemo(() => departureModel(props.row.departure, { index: props.index }));
  // Of the timetable, the word beside the hour says it already.
  const observed = () => Boolean(props.row.departure.isRealTime || props.row.departure.isEstimated || props.row.departure.isCancelled);
  return (
    <li>
      <a href={props.row.href} title={model().noteTitle}>
        <span class="facts-badge" style={{ background: props.row.color, color: props.row.ink }}>{props.row.code}</span>
        <span class="facts-board-to">
          {model().destination}
          <Show when={observed()}><small>{model().note.text}{model().note.strong ?? ''}</small></Show>
        </span>
        <span class="facts-board-at">
          <strong>{model().minutes}</strong>
          <small>{model().minutes === model().clock ? '' : `${model().clock} · `}<span class={`dep-delay-pill ${model().pill.class}`}>{model().pill.text}</span></small>
        </span>
      </a>
    </li>
  );
}

export function Board(props: { board: ReturnType<typeof createBoard> }) {
  const [all, setAll] = createSignal(false);
  const rows = () => props.board.shown()?.rows ?? [];
  const later = () => props.board.shown()?.later ?? [];
  const none = () => (!props.board.shown()?.silent ? 'facts.none' : later().length ? 'service.silentLater' : 'service.silent');
  return (
    <>
      <Show when={props.board.shown()?.failed}>
        <p class="facts-note facts-no-answer" role="status">{t(connectivity.isOffline() ? 'saved.offline' : 'saved.noAnswer')}</p>
      </Show>
      <Show when={props.board.shown()?.silent && rows().length}><p class="facts-note" role="status">{t('facts.someSilent')}</p></Show>
      <Show when={!rows().length}>
        <p class="facts-note">{t(none())}</p>
        <Show when={later().length}>
          <h3 class="later-departures-title">{t('later.title')}</h3>
          <Show when={later().some((row) => row.departure.isApproximate)}><p class="facts-note">{t('later.approx')}</p></Show>
          <ol class="facts-board">
            <For each={later()} keyed={false}>{(row, i) => <BoardRow row={row()} index={i} />}</For>
          </ol>
        </Show>
      </Show>
      <Show when={rows().length}>
        <ol class="facts-board">
          <For each={rows().slice(0, all() ? undefined : ROWS)} keyed={false}>{(row, i) => <BoardRow row={row()} index={i} />}</For>
        </ol>
      </Show>
      <Show when={!all() && rows().length > ROWS}>
        <button type="button" class="btn btn-secondary facts-more" onClick={() => setAll(true)}>{t('facts.more', { n: rows().length - ROWS })}</button>
      </Show>
      <Show when={props.board.shown()?.sources.length}><p class="facts-credit">{creditText((props.board.shown()?.sources ?? []).join(' · '))}</p></Show>
    </>
  );
}
