/** Says when the times shown are not certain, and why: holidays, notices, timetables that ended. */
import { Show } from 'solid-js';
import type { DayNote, ServiceToday } from '../api/service';
import { locale, t } from '../i18n/runtime';
import { held } from './held';

const DAY_TEXT = { deduced: 'service.deduced', unsure: 'service.unsure', reduced: 'service.reduced' } as const;

export const dayText = (iso: string) =>
  new Date(`${iso}T12:00:00Z`).toLocaleDateString(locale(), { weekday: 'long', day: 'numeric', month: 'long', timeZone: 'UTC' });

export function DayNoteText(props: { note: DayNote }) {
  const link = () => (/^https?:\/\//i.test(props.note.url ?? '') ? props.note.url : null);
  const shownLink = held(link);
  return (
    <>
      {t(DAY_TEXT[props.note.kind] ?? 'service.unsure')}
      <Show when={link()}>
        {' '}
        <a class="service-note-link" href={shownLink()} target="_blank" rel="noopener noreferrer">{t('service.notice')}</a>
      </Show>
    </>
  );
}

export function ServiceNote(props: { of: ServiceToday | null | undefined }) {
  const holiday = () => props.of?.holiday;
  const shownHoliday = held(holiday);
  const plain = () => {
    const now = props.of;
    if (now?.noServiceToday) {
      const next = now.noServiceToday.next;
      return next ? t('service.noneUntil', { date: dayText(next) }) : t('service.none');
    }
    if (now?.calendarExpired) return t('service.expired');
    return now?.timetableGap ? t('service.gap') : '';
  };
  return (
    <>
      <Show when={plain()}><p class="service-note" role="note">{plain()}</p></Show>
      <Show when={holiday()}><p class="service-note" role="note"><DayNoteText note={shownHoliday()} /></p></Show>
    </>
  );
}
