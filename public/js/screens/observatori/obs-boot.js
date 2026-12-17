/**
 * Observatori (/dades) screen ES module entrypoint.
 */
import '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';
import { ObservatoriApp } from './obs-core.js';
import { initOperators } from './operators.js';

export function bootObservatori() {
  initOperators();
  const app = new ObservatoriApp();
  // Provenance only; never blocks or fails the page.
  TransitUtils?.showSeasonPill?.();
  return app;
}

if (typeof window !== 'undefined' && typeof document !== 'undefined') {
  if (document.readyState === 'loading') {
    window.addEventListener('DOMContentLoaded', () => { bootObservatori(); });
  } else {
    bootObservatori();
  }
}
