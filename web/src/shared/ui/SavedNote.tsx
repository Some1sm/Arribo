/** "No connection: timetable only, saved today at 08:10." */
import { Show } from 'solid-js';
import { catalanDay, catalanTime } from '../catalanTime';
import { locale, t } from '../i18n/runtime';
import { connectivity } from '../pwa';

export function SavedNote(props: {
  /** 0 when it is not a saved copy. */
  at: number;
  /** Whether the timetable says what runs today. */
  today: boolean;
}) {
  const when = () => {
    const time = catalanTime(props.at) ?? '';
    if (catalanDay(props.at) === catalanDay()) return t('saved.atToday', { time });
    const date = new Date(props.at).toLocaleDateString(locale(), { timeZone: 'Europe/Madrid', weekday: 'long', day: 'numeric', month: 'long' });
    return t('saved.at', { date, time });
  };
  return (
    <p class="facts-saved" role="status">
      <strong>{t(connectivity.isOffline() ? 'saved.offline' : 'saved.noAnswer')}</strong>{' '}
      <Show when={props.at}>{when()}</Show>
      <Show when={!props.today}>{' '}{t('saved.otherDay')}</Show>
    </p>
  );
}
