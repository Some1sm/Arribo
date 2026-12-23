// With the browser's text at 200 % nothing on /dades, /plan or /fonts may overlap or be cut:
// the rules that let those boxes wrap instead. jsdom lays nothing out, so the styles are read.
import { describe, expect, it } from 'vitest';
import { bundled, declarations, declares, media } from './cssRules';

const dades = bundled('base', 'dades');
const plan = bundled('base', 'plan');

describe('large text', () => {
  it('wraps the rows of the data page', () => {
    for (const rule of ['.peak-hour-metrics', '.bottleneck-item', '.hourly-chart-legend', '.observatori-stop-cell']) declares(dades, rule, 'flex-wrap: wrap');
    for (const rule of ['.bottleneck-item .bottleneck-stop', '.gps-gaps-item-main strong', '.observatori-table-subtitle']) {
      expect(declarations(dades, rule), rule).not.toContain('white-space: nowrap');
    }
    declares(media(dades, '(max-width: 20em)'), '.stop-heatmap:not(.is-col-expanded) .stop-heat-name', 'white-space: normal');
  });

  it('wraps the planner fields and preferences', () => {
    declares(plan, '.planner-input-wrapper', 'flex-wrap: wrap');
    expect(declarations(plan, '.planner-input-wrapper')).not.toMatch(/(?<![\w-])height:\s*\d/);
    declares(plan, '.planner-prefs-pills', 'flex-wrap: wrap');
    declares(plan, '.plan-pref-pill', 'min-width: max-content');
  });

  it('wraps a source card', () => {
    declares(bundled('base'), '.source-card-header', 'flex-wrap: wrap');
    expect(declarations(bundled('base'), '.source-card-tier')).not.toContain('nowrap');
  });
});
