/** What stands where a percentage would: too few observations, and how many. */
import { t } from '../../../shared/i18n/runtime';
import { num } from './text';
import { MIN_SAMPLES } from './sample';

export function FewData(props: { n: unknown }) {
  return (
    <span class="dades-few" title={t('dades.fewDataTitle', { min: MIN_SAMPLES })}>
      {t('dades.fewData', { n: num(Number(props.n) || 0) })}
    </span>
  );
}
