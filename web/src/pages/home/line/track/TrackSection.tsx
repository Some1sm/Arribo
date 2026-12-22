/** `.corridor-section`: vehicle telemetry (nerd mode) and the timeline of stops. */
import { t, isKey, type Key } from '../../../../shared/i18n/runtime';
import { isRailLineId } from '../../../../shared/colors';
import { lineView } from '../../state/line';
import { Telemetry } from './Telemetry';
import { Timeline } from './Timeline';

/**
 * What the positions are worth on this line. A bus line of the catalogue has its operator's
 * wording first (".amb": predicted times only), then ".bus", then the trains'.
 */
function subtitle(): string {
  const view = lineView();
  if (!view || !isRailLineId(view.line)) return t('timeline.subtitleBus');
  const data = view.data;
  const approx = data.geometryEstimated ? t('timeline.approxTrace') : '';
  const bus = data['mode'] === 'Bus';
  const wording = [
    ...(bus && data.agencyId ? [`timeline.subtitleRail.${data.agencyId}`] : []),
    ...(bus ? ['timeline.subtitleRail.bus'] : []),
  ].find(isKey) as Key | undefined;
  return t((wording ?? 'timeline.subtitleRail') as 'timeline.subtitleRail', { approx });
}

export const TrackSection = () => {
  const title = () => {
    const view = lineView();
    return view ? t('timeline.title', { code: view.data.code || view.data.id || '', name: view.data.name || '' }) : t('timeline.routeFallback');
  };
  return (
    <section class="corridor-section" data-workspace-card="telemetry" aria-label={t('line.trackAria')}>
      <div class="section-header corridor-stepper-header">
        <div>
          <h3 class="card-title">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M17.657 16.657L13.414 20.9a1.998 1.998 0 0 1-2.827 0l-4.244-4.243a8 8 0 1 1 11.314 0z" /><path d="M15 11a3 3 0 1 1-6 0 3 3 0 0 1 6 0z" /></svg>
            <span id="corridor-title-text">{title()}</span>
          </h3>
          <p class="nerd-only corridor-subtitle-text" id="corridor-subtitle-text">{subtitle()}</p>
        </div>
      </div>
      <Telemetry />
      <Timeline />
    </section>
  );
};
