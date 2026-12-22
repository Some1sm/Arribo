/** What stands in for an answer that is not here yet: loading, waiting its turn, or failed. */
import { Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import type { Answer } from './request';

export function AnswerNote(props: { answer: Answer<unknown>; onRetry: () => void }) {
  const text = () => {
    const { status, seconds } = props.answer;
    if (status === 'waiting') return t('dades.gpsRateLimited', { s: seconds ?? 10, kept: '' });
    return t(status === 'error' ? 'ops.loadError' : 'ops.loading');
  };
  return (
    <div class="cmp-wait" role="status" data-cmp-wait={props.answer.status}>
      <p class="op-empty">{text()}</p>
      <Show when={props.answer.status === 'error'}>
        <button type="button" class="pill" data-cmp-retry onClick={() => props.onRetry()}>{t('dades.gpsRetry')}</button>
      </Show>
    </div>
  );
}
