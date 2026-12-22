/** Scrolling the landing page back to its top (the logo, the footer, a way back from a line). */
import { prefersReducedMotion } from '../../../shared/settings';

export function scrollToLandingTop(): void {
  document.body.classList.remove('is-map-collapsed');
  window.scrollTo({ top: 0, behavior: prefersReducedMotion() ? 'auto' : 'smooth' });
}
