/** Says when the times shown are not certain, and why: holidays, notices, timetables that ended. */
import { Show } from 'solid-js';
import type { DayNote, ServiceToday } from '../api/service';
import { locale, t } from '../i18n/runtime';
import { noticeText } from '../text';
import { held } from './held';

const DAY_TEXT = {
  deduced: 'service.deduced', unsure: 'service.unsure', reduced: 'service.reduced', ended: 'service.expired', gap: 'service.gap',
  season: 'service.season', early: 'service.early', endsEarly: 'service.endsEarly', section: 'service.section', stopClosed: 'service.stopClosed',
} as const;

export const dayText = (iso: string, year = false) =>
  new Date(`${iso}T12:00:00Z`).toLocaleDateString(locale(), {
    ...(year ? { year: 'numeric' } : { weekday: 'long' }), day: 'numeric', month: 'long', timeZone: 'UTC',
  });

export function DayNoteText(props: { note: DayNote }) {
  const link = () => (/^https?:\/\//i.test(props.note.url ?? '') ? props.note.url : null);
  const shownLink = held(link);
  return (
    <>
      {t(props.note.some ? 'service.sectionSome' : DAY_TEXT[props.note.kind] ?? 'service.unsure')}
      <Show when={!link() && props.note.title}>
        <details class="service-note-text">
          <summary>{t('service.notice')}</summary>
          <p lang={props.note.lang ?? undefined}>{noticeText(props.note.title)}</p>
        </details>
      </Show>
      <Show when={link()}>
        {' '}
        <a class="service-note-link" href={shownLink()} target="_blank" rel="noopener noreferrer">{t('service.notice')}</a>
      </Show>
    </>
  );
}

/** Why there are no times today; '' when the timetable says nothing of it. */
export function whyNone(now: ServiceToday | null | undefined): string {
  if (now?.sourceDown) return t(now.laterDepartures?.length ? 'service.silentLater' : 'service.silent');
  if (now?.noServiceToday) {
    const { next, ended } = now.noServiceToday;
    if (ended) return t('service.ended', { date: dayText(ended, true) });
    return next ? t('service.noneUntil', { date: dayText(next) }) : t('service.none');
  }
  return now?.timetableMissing ? t('service.missing') : '';
}

export function ServiceNote(props: { of: ServiceToday | null | undefined }) {
  const holiday = () => props.of?.holiday;
  const shownHoliday = held(holiday);
  const plain = () => {
    const now = props.of;
    return whyNone(now) || (now?.calendarExpired ? t('service.expired') : now?.timetableGap ? t('service.gap') : '');
  };
  return (
    <>
      <Show when={plain()}><p class="service-note" role="note">{plain()}</p></Show>
      <Show when={holiday()}><div class="service-note" role="note"><DayNoteText note={shownHoliday()} /></div></Show>
    </>
  );
}
