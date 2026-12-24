/** The "your journeys" panel of the planner: save, rename, remove, run again. */
import { createSignal, For, onSettled } from 'solid-js';
import { t } from '../i18n/runtime';
import { journeys, type EndpointInput, type Journey, type JourneyWishes, type WalkingSettings } from './journeys';

export interface TripForm extends JourneyWishes {
  from: EndpointInput;
  to: EndpointInput;
  walking: WalkingSettings;
  preference: string;
  date: string | null;
  time: string | null;
  /** They are to arrive by. */
  arrive?: boolean;
}

export interface JourneyLibraryProps {
  /** Reads the planner form; null when it may not be saved (the form shows why). */
  current: (keepTime: boolean) => TripForm | null;
  /** Puts a journey back into the form and searches. */
  apply: (journey: Journey) => void;
  /** Receives the function that records a search as recent. */
  ref?: (handle: JourneyHandle) => void;
}

export interface JourneyHandle {
  record: (trip: TripForm) => void;
  refresh: () => void;
}

const wishesOf = ({ without, stepFree }: JourneyWishes): JourneyWishes => ({ ...(without && { without }), ...(stepFree && { stepFree }) });

export function JourneyLibrary(props: JourneyLibraryProps) {
  const read = () => ({ saved: journeys.listSaved(), recent: journeys.listRecent() });
  const [lists, setLists] = createSignal(read());
  const [keepTime, setKeepTime] = createSignal(false);
  const refresh = () => setLists(read());

  onSettled(() => {
    props.ref?.({
      refresh,
      record(trip) {
        journeys.addRecent(trip.from, trip.to, trip.preference, { ...trip.walking, ...wishesOf(trip) });
        refresh();
      },
    });
  });

  const save = () => {
    const trip = props.current(keepTime());
    if (!trip?.from.query || !trip.to.query) return;
    journeys.save(trip.from, trip.to, null, {
      ...trip.walking,
      preference: trip.preference,
      departureDate: keepTime() ? trip.date : null,
      departureTime: keepTime() ? trip.time : null,
      arriveBy: Boolean(keepTime() && trip.arrive),
      ...wishesOf(trip),
    });
    refresh();
  };
  const clearAll = () => {
    if (!window.confirm(t('journey.clearConfirm'))) return;
    journeys.clearAll();
    refresh();
  };
  const open = (journey: Journey) => {
    props.apply(journey);
    refresh();
  };

  const rows = (list: () => Journey[], saved: boolean) => (
    <For each={list()}>
      {(item) => (
        <div class="journey-row">
          <button type="button" data-journey={item.id} data-saved={String(saved)} onClick={() => open(item)}>
            {item.label || `${item.from.name} → ${item.to.name}`}
          </button>
          {saved && (
            <>
              <button type="button" data-rename={item.id} aria-label={t('journey.renameAria')}
                onClick={() => { journeys.rename(item.id, window.prompt(t('journey.renamePrompt'))); refresh(); }}>✎</button>
              <button type="button" data-remove={item.id} aria-label={t('journey.removeAria')}
                onClick={() => { journeys.remove(item.id); refresh(); }}>×</button>
            </>
          )}
        </div>
      )}
    </For>
  );

  return (
    <>
      <h2>{t('journey.title')}</h2>
      <p>{t('journey.privacy')}</p>
      <div class="journey-library-actions journey-actions-bar">
        <button type="button" data-save onClick={save}>{t('journey.save')}</button>
        <label class="journey-keep-time-label">
          <input type="checkbox" id="journey-keep-time" checked={keepTime()} onChange={(e) => setKeepTime(e.currentTarget.checked)} />
          <span>{t('journey.keepTime')}</span>
        </label>
        <button type="button" data-clear onClick={clearAll}>{t('journey.clearAll')}</button>
      </div>
      <h3>{t('journey.savedHeading')}</h3>
      {rows(() => lists().saved, true)}
      <h3>{t('journey.recentHeading')}</h3>
      {rows(() => lists().recent, false)}
    </>
  );
}
