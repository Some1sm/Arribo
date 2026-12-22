/** The live map of the whole network, with its filters, legend and full screen. */
import { t } from '../../../shared/i18n/runtime';

export function NetworkMapSection(_props: { active: boolean }) {
  return (
    <section class="landing-network-map-section" id="landing-network-map-section" aria-label={t('landing.networkMapLabel')}>
      <div id="network-map-container" />
    </section>
  );
}
