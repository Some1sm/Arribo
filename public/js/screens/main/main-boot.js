/**
 * main-boot.js — ES module entrypoint for the main Arribo! screen (/).
 */
import '../../i18n/i18n.js';
import { registerMapHandlers } from '../../features/map/map-store.js';
import { registerMainApp } from '../../shared/pwa.js';
import { TransitUtils } from '../../shared/utils.js';
import { TransitApp } from './app-core.js';

export function bootMainScreen() {
  const app = new TransitApp();
  registerMainApp(app);
  registerMapHandlers({
    shareLiveBus: (vId, lineHint) => app.shareLiveBus(vId, lineHint),
    inspectStop: (stopId, stopName, lineId, dirId) => app.inspectStop(stopId, stopName, lineId, dirId),
    switchLine: (lineId, dir) => app.switchLine(lineId, dir),
    openLineFromNetwork: (code) => app.openLineFromNetwork(code),
    isPlannerScreen: false
  });
  TransitUtils?.showSeasonPill?.();
  return app;
}

if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
  window.addEventListener('DOMContentLoaded', () => {
    bootMainScreen();
  });
}
