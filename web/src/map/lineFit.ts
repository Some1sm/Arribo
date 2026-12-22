/** How the line map fits the route so that the panels lying over it do not hide any of it. */
import type L from 'leaflet';

const DESKTOP = '(min-width: 1081px)';

const height = (el: HTMLElement | null) => (el && !el.hidden ? Math.round(el.getBoundingClientRect().height || 0) : 0);

export function fitOptions(size: { x: number; y: number }): L.FitBoundsOptions {
  const body = document.body.classList;
  const plain: L.FitBoundsOptions = { maxZoom: 15, padding: [35, 35] };
  if (!body.contains('is-active-line-view') || body.contains('is-line-map-explore')) return plain;
  const q = (selector: string) => document.querySelector<HTMLElement>(selector);
  if (!window.matchMedia?.(DESKTOP).matches) {
    if (size.y < 140 || size.x < 120) return plain;
    // Phone and tablet: the direction bar lies over the top, the arrivals sheet over the bottom.
    const top = q('#map-container')?.getBoundingClientRect().top || 0;
    const barBottom = q('#view-active-line .direction-bar')?.getBoundingClientRect().bottom || top;
    const sheetTop = q('#view-active-line .target-card')?.getBoundingClientRect().top || top + size.y;
    let above = Math.max(48, Math.min(Math.round(barBottom - top + 60), Math.floor(size.y * 0.38)));
    let below = Math.max(36, Math.min(Math.round(top + size.y - sheetTop + 20), Math.floor(size.y * 0.38)));
    const max = Math.floor(size.y * 0.65);
    if (above + below > max) {
      const k = max / (above + below);
      above = Math.max(24, Math.floor(above * k));
      below = Math.max(24, Math.floor(below * k));
    }
    return { maxZoom: 15, paddingTopLeft: [32, above], paddingBottomRight: [32, below] };
  }
  const panel = Math.round(q('#view-active-line .line-workspace-panel')?.getBoundingClientRect().width || 410);
  const dock = height(q('#line-schedule-card')) + height(q('#telemetry-card'));
  return {
    maxZoom: 15,
    paddingTopLeft: [Math.min(panel + 48, Math.floor(size.x * 0.45)), 88],
    paddingBottomRight: [48, Math.min(dock + 56, Math.floor(size.y * 0.62))],
  };
}
