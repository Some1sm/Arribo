/** Which service notices still apply, and their text as plain text. */
import { noticeText } from '../../../shared/text';

export interface Notice {
  title?: string;
  description?: string;
  active?: boolean;
  expiresAt?: string;
  affectedCities?: string;
  affectedLines?: string;
  affectedStops?: string;
  mode?: string;
  url?: string;
  agencyId?: string;
  /** Line codes; Mataró's notices have `linesAffected`. */
  lines?: unknown[];
  linesAffected?: unknown[];
  /** What it is about, when the server could read it. */
  kind?: string | null;
  /** It changes a trip made today. */
  today?: boolean;
  lang?: string | null;
}

/** The feed gives no end date: it is read from "del 01/09 al 02/09", "05/09/2026", "a 22.30 h". */
export function isDisruptionActive(d: Notice | null | undefined, now = Date.now()): boolean {
  if (!d || d.active === false) return false;
  if (d.expiresAt) {
    const expires = new Date(d.expiresAt).getTime();
    if (!Number.isNaN(expires) && expires < now) return false;
  }
  const text = `${d.title || ''} ${d.description || ''}`.toLowerCase();
  if (/fins(?:\s+a)?\s+nou\s+av[ií]s|hasta\s+nuevo\s+aviso/i.test(text)) return true;

  const thisYear = new Date(now).getFullYear();
  const dates: Date[] = [];
  const ranges = /(?:del|des de|des del)\s+(\d{1,2})[/.-](\d{1,2})(?:[/.-](\d{2,4}))?\s+(?:al|fins al|fins el|fins a|fins|a|fins les|hasta el)\s+(\d{1,2})[/.-](\d{1,2})(?:[/.-](\d{2,4}))?/gi;
  for (const m of text.matchAll(ranges)) {
    let year = m[6] ? parseInt(m[6], 10) : thisYear;
    if (year < 100) year += 2000;
    dates.push(new Date(year, parseInt(m[5]!, 10) - 1, parseInt(m[4]!, 10), 23, 59, 59));
  }
  for (const m of text.matchAll(/\b(\d{1,2})[/.-](\d{1,2})[/.-](\d{4})\b/g)) {
    dates.push(new Date(parseInt(m[3]!, 10), parseInt(m[2]!, 10) - 1, parseInt(m[1]!, 10), 23, 59, 59));
  }
  if (!dates.length) return true;
  const expiry = dates.reduce((a, b) => (b.getTime() > a.getTime() ? b : a));
  let time: RegExpMatchArray | undefined;
  for (const m of text.matchAll(/(?:a|fins a|fins les|fins a les)\s+(\d{1,2})[.:](\d{2})\s*(?:h|hores)?/gi)) time = m;
  if (time) {
    const hour = parseInt(time[1]!, 10);
    const minute = parseInt(time[2]!, 10);
    if (hour <= 23 && minute <= 59) expiry.setHours(hour, minute, 0, 0);
  }
  return expiry.getTime() >= now;
}

let decoder: HTMLTextAreaElement | null = null;

/** Entities decoded and tags dropped; the result is only ever shown as text. */
export function plainText(value: unknown): string {
  if (!value) return '';
  const raw = String(value);
  if (!raw.includes('&') && !raw.includes('<')) return raw.replace(/\s+/g, ' ').trim();
  decoder ??= document.createElement('textarea');
  decoder.innerHTML = raw;
  return decoder.value
    .replace(/&nbsp;/gi, ' ').replace(/&middot;/gi, '·').replace(/&#39;/g, "'")
    .replace(/<[^>]*>?/gm, ' ').replace(/\s+/g, ' ').trim();
}

export interface PreparedNotice {
  searchText: string;
  title: string;
  description: string;
  operator: string;
  lines: string;
  stops: string;
  rail: boolean;
  /** Of the text: '' when unknown. */
  lang: string;
  kind: string;
  today: boolean;
  /** `operator|line`, as lineKey makes them. */
  keys: readonly string[];
}

/** The same for a notice and for a line: Moventis' companies are one, and "L-1", "L1" and "1" are too in Mataró. */
export function lineKey(agencyId: unknown, code: unknown): string {
  const agency = String(agencyId || 'mataro').toLowerCase();
  const line = String(code ?? '').toLowerCase().replace(/^.*:/, '').replace(/[\s-]/g, '');
  return `${agency.startsWith('moventis') ? 'moventis' : agency}|${agency === 'mataro' ? line.replace(/^l/, '') : line}`;
}

export interface NoticeGroups {
  mine: PreparedNotice[];
  today: PreparedNotice[];
  /** By operator, the one with most first. */
  others: Array<{ operator: string; notices: PreparedNotice[] }>;
}

export function groupNotices(notices: readonly PreparedNotice[], mine: ReadonlySet<string>): NoticeGroups {
  const out: NoticeGroups = { mine: [], today: [], others: [] };
  const byOperator = new Map<string, PreparedNotice[]>();
  for (const n of notices) {
    if (n.keys.some((k) => mine.has(k))) out.mine.push(n);
    else if (n.today) out.today.push(n);
    else byOperator.set(n.operator, [...(byOperator.get(n.operator) ?? []), n]);
  }
  out.others = [...byOperator].map(([operator, list]) => ({ operator, notices: list })).sort((a, b) => b.notices.length - a.notices.length);
  return out;
}

export function prepareNotices(notices: readonly Notice[]): PreparedNotice[] {
  return notices.filter((d) => isDisruptionActive(d)).map((d) => {
    const title = plainText(d.title);
    const cities = plainText(d.affectedCities);
    const lines = plainText(d.affectedLines);
    const description = noticeText(d.description);
    return {
      searchText: [title, lines, (d.lines ?? []).join(' '), cities, description.replace(/\s+/g, ' ')].join('\0').toLowerCase(),
      title,
      description,
      operator: cities || (/^L[1-8]\b/i.test(lines) ? 'Mataró Bus' : ''),
      lines,
      stops: plainText(d.affectedStops),
      rail: d.mode === 'rail' || d.mode === 'metro' || d.mode === 'tram' || /\b(rodalies|renfe|fgc|tram|metro)\b/i.test(`${cities} ${title}`),
      lang: d.lang || (/\b(circulaci[oó]n|ferroviaria|tramo|mediante|servicios de la l[ií]nea|hasta nuevo aviso)\b/i.test(`${title} ${description}`) ? 'es' : ''),
      kind: d.kind || '',
      // Mataró's have no such mark, and are few.
      today: d.today ?? !d.agencyId,
      keys: (d.lines ?? d.linesAffected ?? []).map((line) => lineKey(d.agencyId, line)),
    };
  });
}
