/** The view of one line. Loaded on demand. */
import { MapCard } from './MapCard';

export default function LineView(props: { active: boolean }) {
  return (
    <div class={['page-view', { active: props.active }]} id="view-active-line">
      <MapCard active={props.active} />
    </div>
  );
}
