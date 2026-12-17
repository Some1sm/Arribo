/* global TransitApp */
(() => {
  'use strict';
  window.addEventListener('DOMContentLoaded', () => {
    window.transitApp = new TransitApp();
    window.TransitUtils?.showSeasonPill();
  });
})();
