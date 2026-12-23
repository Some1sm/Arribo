/** What the operators' notices say of a stop: closed, moved, or that there is one about it. */
import { For, Show } from 'solid-js';
import type { StopNotice } from '../api/service';
import { t } from '../i18n/runtime';
import { noticeText } from '../text';

const TEXT = { closed: 'stopNotice.closed', moved: 'stopNotice.moved', affected: 'stopNotice.affected' } as const;

export function StopNotices(props: { list: readonly StopNotice[] | undefined; named?: boolean }) {
  return (
    <For each={props.list ?? []} keyed={false}>
      {(notice) => {
        const body = () => noticeText(notice().text || notice().title);
        const link = () => (/^https?:\/\//i.test(notice().url ?? '') ? notice().url! : '');
        return (
          <div class="service-note" role="note">
            <Show when={props.named && notice().stopName}><strong>{notice().stopName}: </strong></Show>
            {t(TEXT[notice().kind] ?? 'stopNotice.affected')}
            <Show when={body()}>
              <details class="service-note-text">
                <summary>{t('service.notice')}</summary>
                <p lang={notice().lang ?? undefined}>{body()}</p>
                <Show when={link()}>
                  <a class="service-note-link" href={link()} target="_blank" rel="noopener noreferrer">{t('stopNotice.source')}</a>
                </Show>
              </details>
            </Show>
          </div>
        );
      }}
    </For>
  );
}
