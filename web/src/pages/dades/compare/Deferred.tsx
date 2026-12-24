/** The comparison's card; its code and data load when it comes near the screen. */
import { Loading, Show } from 'solid-js';
import { t } from '../../../shared/i18n/runtime';
import { lazyView } from '../../../shared/ui/lazyView';
import { createNearScreen } from '../common/nearScreen';
import type { CompareProps } from './Section';

const Section = lazyView(() => import('./Section'));

export function CompareDeferred(props: CompareProps) {
  const { near, ref } = createNearScreen();
  const waiting = () => <p class="op-empty">{t('ops.loading')}</p>;
  return (
    <section class="card cmp-card" id="compare-section" aria-labelledby="compare-title" ref={ref}>
      <div class="card-header">
        <div>
          <h3 id="compare-title" class="card-title">{t('cmp.title')}</h3>
          <p class="card-subtitle">{t('cmp.subtitle')}</p>
        </div>
      </div>
      <Show when={near()} fallback={waiting()}>
        <Loading fallback={waiting()}>
          <Section state={props.state} colors={props.colors} recorded={props.recorded} catalog={props.catalog} onCatalog={props.onCatalog} />
        </Loading>
      </Show>
    </section>
  );
}
