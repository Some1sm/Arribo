/** The three figures over the map. */
import { For } from 'solid-js';
import type { GpsGaps } from '../../../shared/api/gaps';
import { figures } from './model';

export function GapFigures(props: { data: GpsGaps; agency: string }) {
  return (
    <div class="gps-figures" id="gps-gaps-figures">
      <For each={figures(props.data, props.agency)}>
        {(f) => (
          <div class="kpi">
            <span class="kpi-label">{f.label}</span>
            <span class="kpi-value">{f.value}</span>
            <span class="kpi-note">{f.note}</span>
          </div>
        )}
      </For>
    </div>
  );
}
