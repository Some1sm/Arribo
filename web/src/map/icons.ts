/** The pictograms of the map popups and vehicle markers, as markup (popups are strings for Leaflet). */

const svg = (attrs: string, body: string) => `<svg ${attrs} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${body}</svg>`;
const cap = ' stroke-linecap="round" stroke-linejoin="round">';
const BUS_PATHS = '<path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/><path d="M9.3 17.5h5.4"/><path d="M2 11.6h20"/><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/><circle cx="7" cy="17.5" r="2.3"/><circle cx="17" cy="17.5" r="2.3"/>';

export const BUS_ICON = `<svg class="canonical-bus-icon--mid" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">${BUS_PATHS}</svg>`;
// Trains have their own front-view drawing, so a train on a rail line never looks like a bus.
export const TRAIN_ICON = svg('class="train-icon-svg" width="14" height="14"', `2.2"${cap}<rect x="5" y="3" width="14" height="14" rx="3"/><path d="M5 10h14"/><path d="M12 3v7"/><circle cx="9" cy="13.5" r="0.7"/><circle cx="15" cy="13.5" r="0.7"/><path d="M8 21l2-4"/><path d="M16 21l-2-4"/>`);
export const METRO_ICON = svg('class="metro-icon-svg" width="14" height="14"', `2.3"${cap}<polygon points="12 2 22 12 12 22 2 12"/><path d="M8.5 15.5V8.5l3.5 4.2 3.5-4.2v7"/>`);
export const TRAM_ICON = svg('class="tram-icon-svg" width="14" height="14"', `2.1"${cap}<path d="M9 3h6M12 3v3"/><rect x="5" y="6" width="14" height="12" rx="2.5"/><path d="M5 12h14"/><circle cx="9" cy="15" r="0.7"/><circle cx="15" cy="15" r="0.7"/><path d="M8 21l1.5-3M16 21l-1.5-3"/>`);

export const vehicleIconForMode = (mode: string): string =>
  mode === 'metro' ? METRO_ICON : mode === 'tram' ? TRAM_ICON : mode === 'rail' ? TRAIN_ICON : BUS_ICON;

export const POPUP_ICONS = {
  bus18: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${BUS_PATHS}</svg>`,
  speed: svg('width="12" height="12"', '2"><path d="M13 2L3 14h9l-1 8 10-12h-9l1-8z"/>'),
  clock: svg('width="12" height="12"', '2"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/>'),
  compass: svg('width="12" height="12"', '2"><polygon points="12 2 19 21 12 17 5 21 12 2"/>'),
  progress: svg('width="12" height="12"', '2"><line x1="18" y1="20" x2="18" y2="10"/><line x1="12" y1="20" x2="12" y2="4"/><line x1="6" y1="20" x2="6" y2="14"/>'),
  share: svg('width="14" height="14"', `2"${cap}<circle cx="18" cy="5" r="3"></circle><circle cx="6" cy="12" r="3"></circle><circle cx="18" cy="19" r="3"></circle><line x1="8.59" y1="13.51" x2="15.42" y2="17.49"></line><line x1="15.41" y1="6.51" x2="8.59" y2="10.49"></line>`),
  arrowRight: svg('width="14" height="14"', `2.5"${cap}<line x1="5" y1="12" x2="19" y2="12"/><polyline points="12 5 19 12 12 19"/>`),
  openLine: svg('width="14" height="14"', `2"${cap}<polygon points="3 11 22 2 13 21 11 13 3 11"></polygon>`),
};
