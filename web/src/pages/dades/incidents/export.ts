/** The plain-text reports and the tab-separated table the copy buttons put on the clipboard. */
import type { EdgeCase, Incident } from '../../../shared/api/gaps';
import { locale, t } from '../../../shared/i18n/runtime';
import { beginsAfter, hoursAgo, moment } from '../coverage/since';
import { edgeRow } from './edges';
import { anomalyKind, diagnosis } from './model';

const vehicleTag = (id: string | undefined) =>
  id && !id.toLowerCase().endsWith('bus') ? ` | Bus #${id.replace(/^mataro_\w+_/, '')}` : '';

/** The incidents are Mataró's: since when, if the period starts earlier. */
const sinceLine = (hours: number) => {
  const first = beginsAfter('mataro', hoursAgo(hours));
  return first === null ? [] : [t('dades.repSince', { date: moment(first) })];
};

const head = (hours: number, line: string) => [
  t('dades.repPeriodLine', { h: hours, line: line === 'all' ? t('dades.gpsAllLines') : line }),
  ...sinceLine(hours),
  t('dades.repExtracted', { date: new Date().toLocaleString(locale(), { timeZone: 'Europe/Madrid' }) }),
];

export function anomalyReport(list: readonly Incident[], line: string, hours: number): string {
  const items = list.map((a, i) =>
    t('dades.repAnomItem', {
      idx: i + 1,
      line: a.lineCode,
      date: a.formattedDate ?? '',
      stopInfo: anomalyKind(a.anomalyType) === 'maintenance' ? t('dades.repAnomMaint') : t('dades.repAnomStop', { stop: a.stopName }),
      delay: a.delayMins,
      cause: diagnosis(a.anomalyType),
      busTag: vehicleTag(a.vehicleId),
      sig: a.isRealTime ? t('dades.viewSignalCompact') : t('dades.repSigEst'),
    }),
  );
  return [
    t('dades.repAnomHead'),
    ...head(hours, line),
    t('dades.repAnomTotal', { n: list.length }),
    '',
    t('dades.repAnomDesc'),
    '',
    t('dades.repAnomList'),
    ...items,
    '',
    t('dades.repAnomFoot'),
  ].join('\n');
}

export function investigationReport(list: readonly Incident[], line: string, hours: number): string {
  const items = list.map((a, i) =>
    t('dades.repInvItem', {
      idx: i + 1,
      line: a.lineCode,
      date: a.formattedDate ?? '',
      stop: a.stopName,
      delay: a.delayMins,
      busTag: vehicleTag(a.vehicleId),
      sig: a.isRealTime ? t('dades.viewSignalCompact') : t('dades.repSigEst'),
    }),
  );
  return [
    t('dades.repInvHead'),
    ...head(hours, line),
    t('dades.repInvTotal', { n: list.length }),
    '',
    t('dades.repInvDesc'),
    '',
    t('dades.repInvList'),
    ...items,
    '',
    t('dades.repInvFoot'),
  ].join('\n');
}

export function edgeTsv(list: readonly EdgeCase[], hours: number): string {
  const rows = list.map((c) => {
    const row = edgeRow(c, hours);
    return [
      row.kind, c.lineCode, c.vehicleId ?? '', row.from, row.to, c.fromStop ?? '', c.toStop ?? '',
      c.delayBefore ?? '', c.delayAfter ?? '', row.detail, row.gps, row.signal,
    ].join('\t');
  });
  return [t('dades.ecTsvHeaders'), ...rows].join('\n');
}
