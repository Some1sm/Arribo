/** Stops near a chosen point: the section and the "choose a zone" dialog. */
import { createEffect, createMemo, createSignal, Loading, Show, untrack } from 'solid-js';
import { NearbySection } from '../../../shared/stops/NearbySection';
import type { Nearby, Zone } from '../../../shared/stops/nearby';
import type { ZonePickerProps } from '../../../shared/stops/ZonePickerDialog';
import type { ZoneMapFactory } from '../../../shared/stops/zoneMap';
import { lazyView, loadModule } from '../../../shared/ui/lazyView';
import { closeZonePicker, openZonePicker, zonePickerOpen } from '../state/dialogs';
import { isTabVisible, onWake } from '../state/fleet';
import { openLine } from '../state/route';
import { openStopCard } from './openStop';

// The dialog and its map load when first asked for.
const ZonePickerDialog = lazyView<ZonePickerProps>(() => import('../../../shared/stops/ZonePickerDialog').then((m) => ({ default: m.ZonePickerDialog })));
const createMap: ZoneMapFactory = (element, options) => loadModule(() => import('../../../map/zoneMap')).then((m) => m.createZoneMap(element, options));

const REFRESH_MS = 60_000;

export function NearbyStops(props: { nearby: Nearby; active?: boolean }) {
  // The list has minutes in it: they are asked again while it is on the page that is open.
  const listed = createMemo(() => props.active !== false && props.nearby.state().status === 'stops');
  createEffect(listed, (on) => {
    if (!on) return undefined;
    const again = () => { void props.nearby.refresh(untrack(props.nearby.state)); };
    again();
    const timer = setInterval(() => { if (isTabVisible()) again(); }, REFRESH_MS);
    const offWake = onWake(again);
    return () => {
      clearInterval(timer);
      offWake();
    };
  });
  return <NearbySection nearby={props.nearby} onChangeZone={openZonePicker} onLine={openLine} onStop={openStopCard} />;
}

/** Rendered beside the view, not in the sheet: there the hero card would paint over it. */
export function NearbyZoneDialog(props: { nearby: Nearby }) {
  const [used, setUsed] = createSignal(false);
  createEffect(zonePickerOpen, (open) => { if (open) setUsed(true); });
  const zone = (): Zone | null => {
    const state = props.nearby.state();
    return state.status === 'closed' ? null : state;
  };
  return (
    <>
      <Show when={used()}>
        <Loading>
          <ZonePickerDialog open={zonePickerOpen()} zone={zone()} createMap={createMap} onClose={closeZonePicker}
            onApply={(lat, lon, label, radius, labelKey) => { void props.nearby.load(lat, lon, label, radius, labelKey); }} />
        </Loading>
      </Show>
    </>
  );
}
