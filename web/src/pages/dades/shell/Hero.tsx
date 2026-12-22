/** The page's heading; with data from other operators it names every network shown. */
import { t } from '../../../shared/i18n/runtime';

export function Hero(props: { networks: { names: string[]; trains: boolean } | null }) {
  return (
    <div class="observatori-page-hero">
      <div class="telemetry-beacon nerd-only dades-beacon-row">
        <span class="beacon-pulse">
          <span class="beacon-pulse-ring" />
          <span class="beacon-pulse-dot" />
        </span>
        <span id="dades-eyebrow">
          {props.networks ? t('ops.headerEyebrow', { ops: props.networks.names.join(' · ') }) : t('dades.heroEyebrow')}
        </span>
      </div>
      <h1>{t('dades.heroTitle')}</h1>
      <p id="dades-intro">{t('ops.headerIntro')}</p>
    </div>
  );
}
