/** The drawings inside a vehicle marker: the side view of a bus, and train, metro and tram. */

const svg = (cls: string, width: string, body: string): string =>
  `<svg class="${cls}" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${width}" stroke-linecap="round" stroke-linejoin="round">${body}</svg>`;

export const BUS_ICON = svg('canonical-bus-icon--mid', '2.2', '<path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/><path d="M9.3 17.5h5.4"/><path d="M2 11.6h20"/><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/><circle cx="7" cy="17.5" r="2.3"/><circle cx="17" cy="17.5" r="2.3"/>');
const TRAIN_ICON = svg('train-icon-svg', '2.2', '<rect x="5" y="3" width="14" height="14" rx="3"/><path d="M5 10h14"/><path d="M12 3v7"/><circle cx="9" cy="13.5" r="0.7"/><circle cx="15" cy="13.5" r="0.7"/><path d="M8 21l2-4"/><path d="M16 21l-2-4"/>');
const METRO_ICON = svg('metro-icon-svg', '2.3', '<polygon points="12 2 22 12 12 22 2 12"/><path d="M8.5 15.5V8.5l3.5 4.2 3.5-4.2v7"/>');
const TRAM_ICON = svg('tram-icon-svg', '2.1', '<path d="M9 3h6M12 3v3"/><rect x="5" y="6" width="14" height="12" rx="2.5"/><path d="M5 12h14"/><circle cx="9" cy="15" r="0.7"/><circle cx="15" cy="15" r="0.7"/><path d="M8 21l1.5-3M16 21l-1.5-3"/>');

export const vehicleIconFor = (mode: string): string =>
  mode === 'metro' ? METRO_ICON : mode === 'tram' ? TRAM_ICON : mode === 'rail' ? TRAIN_ICON : BUS_ICON;
