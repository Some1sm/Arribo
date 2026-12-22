/** How an operator of /api/lines is shown on the sources page. */
import type { CatalogLine, LinesResponse, Operator } from '../../shared/api/lines';
import { lang, t } from '../../shared/i18n/runtime';

export function tierOf(op: Operator): string {
  return op.realtime || (op.id === 'mataro' ? 'gps' : '');
}

export function tierClass(op: Operator): 'is-gps' | 'is-live' | 'is-estimated' | 'is-static' {
  switch (tierOf(op)) {
    case 'gps':
    case 'positions':
    case 'gtfsrt':
      return 'is-gps';
    case 'predicted':
    case 'predictions':
    case 'unofficial':
      return 'is-live';
    case 'estimated':
      return 'is-estimated';
    case 'timetable':
    default:
      return 'is-static';
  }
}

export function tierLabel(op: Operator): string {
  if (op.someLinesLive) return t('sources.tierSomeLive');
  // The AMB's open feed has predictions only, but its buses are drawn with the GPS of its app.
  if (op.positions === 'gps' && tierOf(op) === 'predicted') return t('sources.tierPredGps');
  if (op.positions === 'estimated') return t('sources.tierEst');
  switch (tierOf(op)) {
    case 'gps': return t('sources.tierGps');
    case 'positions':
    case 'gtfsrt': return t('sources.tierGtfsrt');
    case 'predicted':
    case 'predictions': return t('sources.tierPred');
    case 'estimated': return t('sources.tierEst');
    case 'unofficial': return t('sources.tierUnofficial');
    case 'timetable':
    default: return t('sources.tierSchedule');
  }
}

/** yyyy-mm-dd as dd/mm/yyyy (mm/dd/yyyy in English); anything else unchanged. */
export function updatedDate(raw: unknown): string {
  const s = String(raw || '').trim();
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
  if (!m) return s;
  return lang() === 'en' ? `${m[2]}/${m[3]}/${m[1]}` : `${m[3]}/${m[2]}/${m[1]}`;
}

export interface Catalogue {
  operators: Operator[];
  /** Lines that can be opened. */
  lineCount: number;
  perOperator: Map<string, number>;
}

export function toCatalogue(data: LinesResponse): Catalogue {
  const operators = Array.isArray(data.operators) ? data.operators : [];
  const lines = (Array.isArray(data.lines) ? data.lines : []).filter((l): l is CatalogLine => Boolean(l) && l.openable !== false);
  const perOperator = new Map<string, number>();
  for (const line of lines) {
    const id = line.agencyId || 'mataro';
    perOperator.set(id, (perOperator.get(id) || 0) + 1);
  }
  return { operators, lineCount: lines.length, perOperator };
}
