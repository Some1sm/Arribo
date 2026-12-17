/**
 * planner-boot.js — ES module entrypoint for /plan.
 */
import '../../i18n/i18n.js';
import { registerMapHandlers } from '../../features/map/map-store.js';
import { PlannerPageApp } from './planner-core.js';

export function bootPlannerScreen() {
  registerMapHandlers({ isPlannerScreen: true });
  return new PlannerPageApp();
}

if (typeof document !== 'undefined' && document && typeof document.addEventListener === 'function') {
  document.addEventListener('DOMContentLoaded', () => {
    bootPlannerScreen();
  });
}
