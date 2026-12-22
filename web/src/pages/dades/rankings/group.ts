/** Stops grouped by operator and line: Mataró's lines first, numeric within one operator. */
import type { StopDelay } from '../../../shared/api/analytics';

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
    const x = parseInt(a.lineCode.replace(/\D/g, ''), 10);
    const y = parseInt(b.lineCode.replace(/\D/g, ''), 10);
    if (!isNaN(x) && !isNaN(y) && x !== y) return x - y;
    return a.lineCode.localeCompare(b.lineCode);
  });
}
