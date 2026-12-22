/** Stops near a chosen point: the section and the "choose a zone" dialog. */
import { createSignal, lazy, Loading, onSettled, Show, createEffect } from 'solid-js';
import { NearbySection } from '../../../shared/stops/NearbySection';
import { createNearby, type Zone } from '../../../shared/stops/nearby';
import type { ZoneMapFactory } from '../../../shared/stops/zoneMap';
import { closeZonePicker, openZonePicker, zonePickerOpen } from '../state/dialogs';
import { openLine } from '../state/route';
import { openStopCard } from './openStop';

// The dialog and its map load when first asked for.
const ZonePickerDialog = lazy(() => import('../../../shared/stops/ZonePickerDialog').then((m) => ({ default: m.ZonePickerDialog })));
const createMap: ZoneMapFactory = (element, options) => import('../../../map/zoneMap').then((m) => m.createZoneMap(element, options));

export function NearbyStops() {
  const nearby = createNearby();
  const [used, setUsed] = createSignal(false);
  createEffect(zonePickerOpen, (open) => { if (open) setUsed(true); });
  onSettled(() => () => nearby.dispose());

  const zone = (): Zone | null => {
    const state = nearby.state();
    return state.status === 'closed' ? null : state;
  };
  return (
    <>
      <NearbySection nearby={nearby} onChangeZone={openZonePicker} onLine={openLine} onStop={openStopCard} />
      <Show when={used()}>
        <Loading>
          <ZonePickerDialog open={zonePickerOpen()} zone={zone()} createMap={createMap} onClose={closeZonePicker}
            onApply={(lat, lon, label, radius, labelKey) => { void nearby.load(lat, lon, label, radius, labelKey); }} />
        </Loading>
      </Show>
    </>
  );
}
