/** Stops grouped by operator and line: Mataró's lines first, numeric within one operator. */
import type { StopDelay } from '../../../shared/api/analytics';
import { codeOf } from '../common/colors';

export interface Group {
  key: string;
  agencyId: string;
  lineCode: string;
  stops: StopDelay[];
}

export function groupStops(stops: readonly StopDelay[], otherLabel: string): Group[] {
  const groups = new Map<string, Group>();
  for (const st of stops) {
    const agencyId = st.agencyId || 'mataro';
    const lineCode = st.lineCode || otherLabel;
    const key = `${agencyId}|${lineCode}`;
    let group = groups.get(key);
    if (!group) groups.set(key, (group = { key, agencyId, lineCode, stops: [] }));
    group.stops.push(st);
  }
  return [...groups.values()].sort((a, b) => {
    if (a.agencyId !== b.agencyId) return a.agencyId === 'mataro' ? -1 : b.agencyId === 'mataro' ? 1 : a.agencyId.localeCompare(b.agencyId);
    const shown = [codeOf(a.lineCode, a.agencyId), codeOf(b.lineCode, b.agencyId)] as const;
    const x = parseInt(shown[0].replace(/\D/g, ''), 10);
    const y = parseInt(shown[1].replace(/\D/g, ''), 10);
    if (!isNaN(x) && !isNaN(y) && x !== y) return x - y;
    return shown[0].localeCompare(shown[1]);
  });
}
