/** Which service notices are current, and their text without markup. */
import type { Disruption } from '../../../../shared/api/line';

export function isDisruptionActive(d: Disruption | null | undefined, now = Date.now()): boolean {
  if (!d || d.active === false) return false;
  if (d.expiresAt) {
    const expires = new Date(d.expiresAt).getTime();
    if (!Number.isNaN(expires) && expires < now) return false;
  }
  const text = `${d.title || ''} ${d.description || ''}`.toLowerCase();
  if (/fins(?:\s+a)?\s+nou\s+av[ií]s|hasta\s+nuevo\s+aviso/i.test(text)) return true;

  const thisYear = new Date(now).getFullYear();
  const dates: Date[] = [];
  const endOfDay = (year: number, month: string, day: string) => new Date(year, parseInt(month, 10) - 1, parseInt(day, 10), 23, 59, 59);
  // 'del 01/09 al 02/09'
  const ranges = /(?:del|des de|des del)\s+(\d{1,2})[/.-](\d{1,2})(?:[/.-](\d{2,4}))?\s+(?:al|fins al|fins el|fins a|fins|a|fins les|hasta el)\s+(\d{1,2})[/.-](\d{1,2})(?:[/.-](\d{2,4}))?/gi;
  for (const m of text.matchAll(ranges)) {
    const fullYear = (text: string) => parseInt(text, 10) + (text.length <= 2 ? 2000 : 0);
    let year = m[6] ? fullYear(m[6]) : m[3] ? fullYear(m[3]) : thisYear;
    if (!m[6] && parseInt(m[5]!, 10) < parseInt(m[2]!, 10)) {
      // "del 28/12 al 06/01": the winter that begins, unless the one that ended is nearer.
      const sinceEnd = now - endOfDay(year, m[5]!, m[4]!).getTime();
      if (m[3] || sinceEnd > endOfDay(year, m[2]!, m[1]!).getTime() - now) year++;
    }
    dates.push(endOfDay(year, m[5]!, m[4]!));
  }
  // '05/09/2026'
  for (const m of text.matchAll(/\b(\d{1,2})[/.-](\d{1,2})[/.-](\d{4})\b/g)) dates.push(endOfDay(parseInt(m[3]!, 10), m[2]!, m[1]!));
  if (!dates.length) return true;

  dates.sort((a, b) => b.getTime() - a.getTime());
  const expiry = dates[0]!;
  // 'a 22.30 hores': the last time named ends the last day.
  const time = [...text.matchAll(/(?:a|fins a|fins les|fins a les)\s+(\d{1,2})[.:](\d{2})\s*(?:h|hores)?/gi)].at(-1);
  if (time) {
    const h = parseInt(time[1]!, 10);
    const min = parseInt(time[2]!, 10);
    if (h >= 0 && h <= 23 && min >= 0 && min <= 59) expiry.setHours(h, min, 0, 0);
  }
  return expiry.getTime() >= now;
}

/** Entities and tags of an operator's text become plain text (it is then put in as text). */
export function decodeHtml(value: unknown): string {
  if (!value) return '';
  const raw = String(value);
  if (!raw.includes('&') && !raw.includes('<')) return raw.replace(/\s+/g, ' ').trim();
  const decoder = document.createElement('textarea');
  decoder.innerHTML = raw;
  return decoder.value
    .replace(/&nbsp;/gi, ' ').replace(/&middot;/gi, '·').replace(/&#39;/g, "'")
    .replace(/<[^>]*>?/gm, ' ').replace(/\s+/g, ' ').trim();
}

/** The notices the banner of a town line shows: current warnings about this line or about none. */
export function lineWarnings(all: readonly Disruption[] | undefined, lineId: string): Disruption[] {
  return (all ?? []).filter((d) =>
    isDisruptionActive(d) && d.severity === 'warning'
    && ((Array.isArray(d.linesAffected) && d.linesAffected.includes(lineId)) || !d.linesAffected?.length));
}
