/** The timetable itself: day types, direction and stop, key figures, notes and departures. */
import { createEffect, createMemo, createSignal, For, Show } from 'solid-js';
import type { DayType, LineSchedule } from '../../../../shared/api/schedule';
import { catalanClock, catalanDay } from '../../../../shared/catalanTime';
import { isKey, lang, t, type Key } from '../../../../shared/i18n/runtime';
import { mapExpanded } from '../stops/mode';
import { chooseDay, headwayText, hourRows, loadSchedule, pickDirection, scheduleState, selection } from './store';
import { held } from '../../../../shared/ui/held';
import { ServiceNote } from '../../../../shared/ui/ServiceNote';

const DAYS: { key: DayType; label: 'schedule.weekdayShort' | 'schedule.saturday' | 'schedule.sundayShort' }[] = [
  { key: 'weekday', label: 'schedule.weekdayShort' },
  { key: 'saturday', label: 'schedule.saturday' },
  { key: 'sunday', label: 'schedule.sundayShort' },
];

function directionName(name: string): string {
  const match = /^Cap a\s+(.+)$/i.exec(name.trim());
  return match ? t('rail.toward', { name: match[1]! }) : name;
}

const MESSAGE = { loading: 'schedule.loading', unavailable: 'schedule.unavailable', failed: 'schedule.failed' } as const;

export function ScheduleView() {
  const data = () => {
    const state = scheduleState();
    return state.status === 'ready' ? state.data : null;
  };
  const ready = held(data);
  return (
    <Show
      when={data()}
      fallback={
        <Show when={scheduleState().status !== 'idle'}>
          <div class="sched-empty">{t(MESSAGE[scheduleState().status as keyof typeof MESSAGE] ?? 'schedule.loading')}</div>
        </Show>
      }
    >
      <Timetable data={ready()} />
    </Show>
  );
}

function Timetable(props: { data: LineSchedule }) {
  const shown = createMemo(() => selection(props.data));
  // The next departure moves on with the clock, and after midnight the timetable says what today is.
  const [now, setNow] = createSignal(catalanClock());
  const [today, setToday] = createSignal(catalanDay());
  createEffect(() => {}, () => {
    const timer = setInterval(() => {
      setNow(catalanClock());
      setToday(catalanDay());
    }, 15_000);
    return () => clearInterval(timer);
  });
  createEffect(today, () => { void loadSchedule(); }, { defer: true });
  const rows = createMemo(() => hourRows(shown().day.times ?? [], shown().dayType === props.data.todayDayType, now()));
  const missing = (day: DayType) => props.data.missingDays?.includes(day) ?? false;
  const many = () => props.data.directions.length > 1;
  return (
    <>
      <div class="sched-toolbar">
        <div class="sched-day-segment" role="tablist">
          <For each={DAYS}>
            {(day) => (
              <button type="button" class={['sched-seg-btn', { active: day.key === shown().dayType }]} data-sched-day={day.key} onClick={() => chooseDay(day.key)}>
                <span>{t(day.label)}</span>
                <span class="sched-seg-count">{missing(day.key) ? '?' : shown().direction.days?.[day.key]?.count || 0}</span>
              </button>
            )}
          </For>
        </div>
        <div class={['sched-controls-row', { 'has-dir': many() }]}>
          <Show when={many()}>
            <div class="sched-field">
              <label class="sched-field-label" for="sched-dir-select">{t('schedule.dirLabel')}</label>
              <select
                id="sched-dir-select" class="sched-select"
                onChange={(e) => {
                  pickDirection(e.currentTarget.value);
                  void loadSchedule('');
                }}
              >
                <For each={props.data.directions} keyed={false}>
                  {(d) => (
                    <option value={String(d().direction)} selected={String(d().direction) === String(shown().direction.direction)}>
                      {`→ ${directionName(d().name || d().direction)}`}
                    </option>
                  )}
                </For>
              </select>
            </div>
          </Show>
          <div class="sched-field">
            <label class="sched-field-label" for="sched-stop-select">{t('schedule.stopLabel')}</label>
            <select id="sched-stop-select" class="sched-select" onChange={(e) => void loadSchedule(e.currentTarget.value)}>
              <For each={shown().direction.stops ?? []} keyed={false}>
                {(stop, i) => (
                  <option value={String(stop().id)} selected={String(stop().id) === String(shown().direction.selectedStop?.id ?? '')}>
                    {`#${i + 1} ${stop().name}`}
                  </option>
                )}
              </For>
            </select>
          </div>
        </div>
      </div>
      <div class="sched-kpis">
        <Figure label={t('schedule.first')} value={shown().day.first || '—'} />
        <Figure label={t('schedule.last')} value={shown().day.last || '—'} />
        <Figure label={t('schedule.trips')} value={missing(shown().dayType) ? '?' : shown().day.count || 0} />
        <Figure label={t('schedule.headway')} value={headwayText(shown().day)} />
      </div>
      <Note data={props.data} />
      <Show when={shown().direction.approximate}><div class="sched-note" role="note">{t('later.approx')}</div></Show>
      <ServiceNote of={{ holiday: props.data.holiday, noServiceToday: props.data.noServiceToday }} />
      <Show when={rows().length} fallback={<div class="sched-empty">{t(missing(shown().dayType) ? 'service.missing' : 'schedule.noService')}</div>}>
        <div class={['sched-grid', { 'sched-grid-wide': !mapExpanded() && rows().length >= 6 }]}>
          <For each={rows()} keyed={false}>
            {(row) => (
              <div class="sched-hour-row">
                <span class="sched-hour-label">{`${row().hour}h`}</span>
                <div class="sched-mins">
                  <For each={row().times} keyed={false}>
                    {(item) => (
                      <span class={['sched-time-chip', { 'is-next': item().next }]} title={item().next ? t('schedule.nextBadge') : undefined}>{item().time}</span>
                    )}
                  </For>
                </div>
              </div>
            )}
          </For>
        </div>
      </Show>
    </>
  );
}

function Figure(props: { label: string; value: string | number }) {
  return (
    <div class="sched-kpi"><span class="sched-kpi-label">{props.label}</span><span class="sched-kpi-val">{props.value}</span></div>
  );
}

/** A network change the feed does not have yet, or an expired calendar. */
function Note(props: { data: LineSchedule }) {
  const cutover = () => props.data.cutoverWarning;
  const warning = held(cutover);
  const message = () => {
    const w = warning();
    const own = w.notices?.[lang()] || w.notices?.['ca'];
    if (own) return own;
    const key: Key = w.noticeKey && isKey(w.noticeKey) ? w.noticeKey : 'schedule.cutoverNote';
    const params = { agency: props.data.agency || '', date: w.effectiveDate || '', feed: w.feedLabel || 'GTFS' };
    return t(key as 'schedule.cutoverNote', params);
  };
  const link = () => {
    const url = String(cutover()?.referenceUrl || '').trim();
    return /^https?:\/\//i.test(url) ? url : null;
  };
  const shownLink = held(link);
  return (
    <Show
      when={cutover()}
      fallback={<Show when={props.data.calendarExpired}><div class="sched-note">{t('schedule.expiredNote')}</div></Show>}
    >
      <div class="sched-note sched-note-cutover">
        {message()}
        <Show when={link()}>
          {' '}
          <a class="sched-note-link" href={shownLink()} target="_blank" rel="noopener noreferrer">{t('schedule.cutoverOfficialLink')}</a>
        </Show>
      </div>
    </Show>
  );
}
