/** The report of the current scope and its filtered, sorted rankings. */
import { createMemo } from 'solid-js';
import type { Scope } from '../scope';
import type { DadesState } from '../state';
import type { ReportController } from './controller';
import { buildModel, type Model, type Others, type ReportModel } from './model';
import { minVisitThreshold, rankReport, type Ranked } from './rank';

export function createReportView(state: DadesState, report: ReportController, scope: Scope) {
  const model = createMemo<Model | null>(() => {
    const s = report.state();
    if (s.status !== 'ready') return null;
    const { data } = s;
    return buildModel({
      report: data.report,
      dadesScope: scope.dadesScope(),
      xarxa: scope.id(),
      network: data.network,
      moventis: data.moventis,
      hours: data.hours,
      others: data.others,
    });
  });
  const full = createMemo<ReportModel | null>(() => {
    const m = model();
    return m?.kind === 'report' ? m : null;
  });
  const threshold = () => minVisitThreshold(state.hours());
  const ranked = createMemo<Ranked | null>(() => {
    const m = full();
    if (!m) return null;
    return rankReport(m, {
      text: state.text(),
      line: scope.busActive() ? state.line() : '',
      tier: state.tier(),
      minVisitsOnly: state.minVisitsOnly(),
      minVisits: threshold(),
      stopsMode: state.stopsMode(),
      sorts: state.sorts(),
    });
  });
  return {
    model,
    full,
    ranked,
    threshold,
    line: () => (scope.busActive() ? state.line() : ''),
    /** Of the scope "Tot": whether every operator is in the figures. */
    others: (): Others => {
      const s = report.state();
      return s.status === 'ready' && scope.dadesScope() === 'all' ? s.data.others : 'here';
    },
  };
}

export type ReportView = ReturnType<typeof createReportView>;
