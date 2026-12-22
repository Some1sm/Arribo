/** The view of one line. Loaded on demand. */
import { MapCard } from './MapCard';
import { ScheduleCard } from './schedule/ScheduleCard';
import { StopsCard } from './stops/StopsCard';
import { TrackSection } from './track/TrackSection';

export default function LineView(props: { active: boolean }) {
  return (
    <div class={['page-view', { active: props.active }]} id="view-active-line">
      <section class="explorer-grid line-workspace-grid" id="view-explorer-grid">
        <div class="line-workspace-panel">
          <StopsCard />
        </div>
        <div class="line-workspace-map">
          <MapCard active={props.active} />
          <ScheduleCard />
          <TrackSection />
        </div>
      </section>
    </div>
  );
}
