/** The landing page: search, network map, favourites, nearby stops and the list of lines. */
import { t } from '../../../shared/i18n/runtime';
import { NetworkMapSection } from './NetworkMapSection';

export function Landing(props: { active: boolean }) {
  return (
    <div class={['page-view', { active: props.active }]} id="view-landing">
      <h1>{t('hero.title.lines')}</h1>
      <NetworkMapSection active={props.active} />
    </div>
  );
}
