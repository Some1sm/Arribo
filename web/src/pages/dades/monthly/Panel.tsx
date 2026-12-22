/** "Informe Mensual". */
import { onSettled, Show, untrack } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import type { LineColors } from '../common/colors';
import type { DadesState } from '../state';
import { createMonthly, type Failure } from './controller';
import { MonthlyReportView } from './Report';

function message(failure: Failure): string {
  if (failure.kind === 'timeout') return t('dades.mTimeoutError');
  const detail = failure.detail || t('dades.mUnavailable');
  return t(failure.kind === 'load' ? 'dades.mLoadError' : 'dades.mConnError', { err: detail });
}

export default function MonthlyPanel(props: { state: DadesState; colors: LineColors }) {
  const monthly = createMonthly();
  const state = untrack(() => props.state);
  let month = '';
  // The month asked for; the answer's own month is written to the address.
  const load = (force: boolean) => void monthly.load(month, force, (answered) => state.setMonth(answered));
  onSettled(() => {
    month = state.month();
    load(false);
    return () => monthly.dispose();
  });
  const choose = (next: string) => {
    month = next;
    state.setMonth(next);
    load(false);
  };
  const data = () => {
    const s = monthly.state();
    return s.status === 'ready' ? s.data : null;
  };
  const failure = () => {
    const s = monthly.state();
    return s.status === 'error' ? s.failure : null;
  };
  return (
    <>
      <Show when={monthly.state().status === 'loading'}>
        <div class="u-state-box-lg">
          <span class="loading-spinner-inline" /> {t('dades.mLoading')}
        </div>
      </Show>
      <Show when={failure()}>
        {(f) => (
          <div class="monthly-error-state" role="alert">
            <div class="monthly-error-msg">{message(f())}</div>
            <button type="button" class="btn-primary monthly-retry-btn" id="btn-retry-monthly-report" onClick={() => load(true)}>
              <span>{t('dades.mRetryBtn')}</span>
            </button>
          </div>
        )}
      </Show>
      <Show when={data()}>{(d) => <MonthlyReportView data={d()} onMonth={choose} />}</Show>
    </>
  );
}
