/** What the page fetches and refreshes, and when. */
import { createEffect, createSignal, onSettled } from 'solid-js';
import type { Moventis } from '../../shared/api/analytics';
import { isAbortError, LatestRequest } from '../../shared/api/client';
import { fetchMoventisSummary } from '../../shared/api/moventis';
import { fetchLines, type Operator as CatalogOperator } from '../../shared/api/lines';
import { setFooterOperators } from '../../shared/ui/chrome';
import type { LineColors } from './common/colors';
import { loadSince } from './coverage/since';
import type { createDataHealth } from './health/controller';
import type { OperatorsController } from './operators/controller';
import { fmtDay } from './operators/format';
import type { ReportController } from './report/controller';
import type { Scope } from './scope';
import { isReportView, type DadesState } from './state';

export type CatalogState = 'loading' | 'ready' | 'error';

export interface Parts {
  state: DadesState;
  report: ReportController;
  operators: OperatorsController;
  scope: Scope;
  health: ReturnType<typeof createDataHealth>;
  colors: LineColors;
}

export function createLifecycle({ state, report, operators, scope, health, colors }: Parts) {
  const [catalog, setCatalog] = createSignal<readonly CatalogOperator[]>([]);
  const [catalogState, setCatalogState] = createSignal<CatalogState>('loading');
  const [hidden, setHidden] = createSignal(false);
  let currentHours = state.initial.hours;

  // The report follows the period; a bus-only tab does not need it.
  createEffect(
    () => (isReportView(state.view()) ? state.hours() : null),
    (hours) => {
      if (hours !== null) void report.load(hours);
    },
  );
  createEffect(state.hours, (hours) => {
    currentHours = hours;
    operators.setHours(hours);
  });

  // The panel fetches and polls only while it can be seen.
  createEffect(
    () => {
      const s = scope.dadesScope();
      return !hidden() && state.view() === 'overview' && (s === '' || s === 'all' || s === 'rail');
    },
    (visible) => operators.setVisible(visible),
  );

  // Termòmetre, incidents and the monthly report exist only for Mataró's bus.
  createEffect(
    () => {
      const s = scope.dadesScope();
      return s !== '' && s !== 'bus' && !isReportView(state.view());
    },
    (leave) => {
      if (leave) state.setView('overview');
    },
  );

  // The Moventis scope follows the scraper (every minute while shown).
  const moventisRequest = new LatestRequest();
  createEffect(
    () => scope.dadesScope() === 'est',
    (shown) => {
      if (!shown) return undefined;
      const timer = setInterval(async () => {
        if (document.hidden) return;
        const hours = currentHours;
        try {
          const m = await moventisRequest.json<Moventis>(`/api/moventis?hours=${hours}&includeVehicles=false`);
          if (m) report.updateMoventis(hours, m);
        } catch (err) {
          if (isAbortError(err)) return;
        }
      }, 60000);
      return () => {
        clearInterval(timer);
        moventisRequest.cancel();
      };
    },
  );

  let alive = true;
  /** The names and colours of the lines, and those that can be compared. */
  const loadCatalog = () => {
    setCatalogState('loading');
    fetchLines().then(
      (data) => {
        if (!alive) return;
        setCatalogState(data ? 'ready' : 'error');
        if (Array.isArray(data?.lines)) colors.load(data.lines);
        if (Array.isArray(data?.operators)) {
          setCatalog(data.operators);
          setFooterOperators(data.operators);
        }
      },
      () => {
        if (alive) setCatalogState('error');
      },
    );
  };

  onSettled(() => {
    alive = true;
    // A browser's first date formatter takes a phone 16 ms: made while the answers are on their way.
    const dates = setTimeout(() => fmtDay('2026-01-01'));
    void operators.load();
    void health.load();
    void loadSince();
    (fetchMoventisSummary(state.initial.hours) as Promise<Moventis | null>).then(
      (answer) => {
        if (alive) scope.moventisAnswered(answer);
      },
      () => {
        if (alive) scope.moventisAnswered(null);
      },
    );
    loadCatalog();
    const onVisibility = () => {
      setHidden(document.hidden);
      if (!document.hidden) operators.wake();
    };
    const onPopState = () => scope.popstate();
    document.addEventListener('visibilitychange', onVisibility);
    window.addEventListener('popstate', onPopState);
    return () => {
      alive = false;
      clearTimeout(dates);
      document.removeEventListener('visibilitychange', onVisibility);
      window.removeEventListener('popstate', onPopState);
      operators.dispose();
      report.dispose();
      health.dispose();
    };
  });

  return { catalog, catalogState, loadCatalog };
}
