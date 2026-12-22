/** Which dialog is open. Anyone may open one; its owner component renders it. */
import { createSignal } from 'solid-js';

export interface StopRequest {
  id: string;
  name?: string | undefined;
  /** Position in the line's stops (1-based), when a stop appears twice. */
  seq?: number | null;
  direction?: string | null;
}

const [stop, setStop] = createSignal<StopRequest | null>(null);
/** The departures dialog of a stop (line/StopDialog). */
export const inspectedStop = stop;
export const inspectStop = (request: StopRequest): void => { setStop({ ...request, id: String(request.id) }); };
export const closeStop = (): void => { setStop(null); };

const [picker, setPicker] = createSignal(false);
/** The list of all lines (landing/LinePicker). */
export const linePickerOpen = picker;
export const openLinePicker = (): void => { setPicker(true); };
export const closeLinePicker = (): void => { setPicker(false); };

const [notices, setNotices] = createSignal<string | null>(null);
/** The service notices (chrome/NoticesDialog): the text to filter by, or null when closed. */
export const noticesQuery = notices;
export const openNotices = (query = ''): void => { setNotices(query); };
export const closeNotices = (): void => { setNotices(null); };

const [zone, setZone] = createSignal(false);
/** "Choose a zone on the map" (landing/NearbyStops). */
export const zonePickerOpen = zone;
export const openZonePicker = (): void => { setZone(true); };
export const closeZonePicker = (): void => { setZone(false); };
