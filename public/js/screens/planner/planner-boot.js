/* global PlannerPageApp */
/**
 * planner-boot.js — instantiate the planner page app once the DOM is ready.
 */
document.addEventListener('DOMContentLoaded', () => {
  window.plannerApp = new PlannerPageApp();
});
