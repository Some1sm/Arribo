/** That a stop is closed, why when the operator says it, and where to go instead. */
import { Show } from 'solid-js';
import type { ClosedStop } from '../../../../shared/api/line';
import { t } from '../../../../shared/i18n/runtime';
import { StopNotices } from '../../../../shared/ui/StopNotices';
import { inspectStop } from '../../state/dialogs';

export function ClosedBanner(props: { stop: ClosedStop }) {
  return (
    <>
      <div class="cancelled-stop-banner">
        <span class="cancelled-stop-banner-icon">⚠️</span>
        <div>
          <strong>{t('dep.cancelledTitle')}</strong> {t('closed.text')}
          <Show when={props.stop.useStop}>
            {(use) => (
              <button type="button" class="btn btn-secondary closed-stop-go" onClick={() => inspectStop({ id: use().id, name: use().name, direction: props.stop.dirId ?? null })}>
                {t('closed.use', { name: use().name })}
              </button>
            )}
          </Show>
        </div>
      </div>
      <Show when={props.stop.cancelledReason}>
        <StopNotices list={[{ kind: 'closed', title: props.stop.cancelledReason ?? null, lang: props.stop.lang ?? null, url: props.stop.url ?? null }]} />
      </Show>
    </>
  );
}
