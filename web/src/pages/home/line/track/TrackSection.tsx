/** `.corridor-section`: vehicle telemetry (nerd mode) and the timeline of stops. */
import { t, type Key } from '../../../../shared/i18n/runtime';
import { isRailLineId } from '../../../../shared/colors';
import { positionOrigin, type PositionOrigin } from '../../../../shared/vehicles';
import { catalog } from '../../state/catalog';
import { lineView } from '../../state/line';
import { Telemetry } from './Telemetry';
import { Timeline } from './Timeline';
import { codeAndName } from '../../../../shared/lineCode';

const ORIGIN: Record<PositionOrigin, Key> = {
  siri: 'timeline.subtitleBus',
  ambApp: 'timeline.fromAmbApp',
  operatorWeb: 'timeline.fromWeb',
  feed: 'timeline.fromFeed',
  lastGps: 'timeline.fromAmbApp',
  predictions: 'timeline.fromPredictions',
};

/** Where the vehicles drawn now come from; with none, what the operator can give. */
function originText(): string {
  const data = lineView()!.data;
  const kinds = new Set((data.activeBuses ?? []).filter((b) => !b.isGhostVehicle).map(positionOrigin));
  if (kinds.has('ambApp') && kinds.has('predictions')) return t('timeline.fromMixed');
  // An extrapolated bus names no source: any other one on the line does.
  const kind = [...kinds].find((k) => k !== 'lastGps') ?? [...kinds][0];
  if (kind) return t(ORIGIN[kind] as 'timeline.fromFeed');
  const id = String(data.agencyId ?? '');
  switch (catalog().operators.find((o) => o.id === id)?.positions) {
    case 'gps': return t(id === 'amb' ? 'timeline.fromAmbApp' : 'timeline.fromWeb');
    case 'positions': return t('timeline.fromFeed');
    // Some Moventis lines are in the AMB app too, with GPS.
    case 'estimated': return t(id === 'moventis' || id === 'moventis_sarbus' ? 'timeline.fromMixed' : 'timeline.fromPredictions');
    default: return t('timeline.fromTimetable');
  }
}

/** What the positions are worth on this line. */
function subtitle(): string {
  const view = lineView();
  if (!view || !isRailLineId(view.line)) return t('timeline.subtitleBus');
  const data = view.data;
  const approx = data.geometryEstimated ? t('timeline.approxTrace') : '';
  return `${t(data['mode'] === 'Bus' ? 'timeline.subtitleRail.bus' : 'timeline.subtitleRail', { approx })} ${originText()}`;
}

export const TrackSection = () => {
  const title = () => {
    const view = lineView();
    return view ? t('timeline.title', { line: codeAndName({ code: String(view.data.code || view.data.id || ''), name: view.data.name || '' }) }) : t('timeline.routeFallback');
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
