/** "No connection: timetable only, saved today at 08:10." */
import { Show } from 'solid-js';
import { locale, t } from '../i18n/runtime';
import { connectivity } from '../pwa';

export function SavedNote(props: {
  /** 0 when it is not a saved copy. */
  at: number;
  /** Whether the timetable says what runs today. */
  today: boolean;
}) {
  const when = () => {
    const at = new Date(props.at);
    const time = at.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' });
    if (at.toDateString() === new Date().toDateString()) return t('saved.atToday', { time });
    return t('saved.at', { date: at.toLocaleDateString(locale(), { weekday: 'long', day: 'numeric', month: 'long' }), time });
  };
  return (
    <p class="facts-saved" role="status">
      <strong>{t(connectivity.isOffline() ? 'saved.offline' : 'saved.noAnswer')}</strong>{' '}
      <Show when={props.at}>{when()}</Show>
      <Show when={!props.today}>{' '}{t('saved.otherDay')}</Show>
    </p>
  );
}
