/** The published timetables that end soon, have ended or miss days, as items for the status panel. */
import type { TimetableHealth } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import { lineOf } from '../common/colors';
import type { Badge, Tone } from './items';

/** One thing to know of a timetable: what happens, to whom, and the days or the lines. */
export interface Note {
  what: string;
  who?: string;
  days?: string;
  /** As the timetable calls them: LineBadge shows the code people know. */
  lines?: string[];
}

export interface Timetable {
  agencyId: string;
  tone: Tone;
  title: string;
  badge: Badge;
  badgeText: string;
  notes: Note[];
}

export interface Timetables {
  items: Timetable[];
  summary: { tone: Tone; text: string };
}

const day = (iso: string) =>
  new Date(`${iso}T12:00:00Z`).toLocaleDateString(locale(), { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'UTC' });

function days(dates: string[]): string {
  const shown = dates.slice(0, 3).map(day).join(' · ');
  return dates.length > 3 ? t('dades.ttAndMore', { days: shown, n: dates.length - 3 }) : shown;
}

/** The lines under their town, where the catalogue says it before the name ("Figueres · Vilatenim"): many towns have an L1. */
export function byTown(lines: string[], agencyId: string): Array<{ town: string; lines: string[] }> {
  const towns = new Map<string, string[]>();
  for (const line of lines) {
    const town = /^(.+?) · /.exec(lineOf(line, agencyId)?.name ?? '')?.[1] ?? '';
    towns.set(town, [...(towns.get(town) ?? []), line]);
  }
  return [...towns].map(([town, those]) => ({ town, lines: those }));
}

/** null when there is nothing to say of it. */
function timetable(feed: TimetableHealth): Timetable | null {
  const notes: Note[] = [];
  let tone: Tone = 'warn';
  const end = feed.effectiveEndDate;
  if (feed.status === 'expired') {
    tone = 'bad';
    notes.push({ what: t('dades.ttEnded', { date: end ? day(end) : '?' }) });
  } else if (feed.status === 'expiring_soon' && end) {
    notes.push({ what: t('dades.ttEnds', { date: day(end), n: feed.daysRemaining ?? 0 }) });
  }
  if (feed.kept?.reason === 'cutover') notes.push({ what: t('dades.ttKeptCutover') });
  else if (feed.kept) notes.push({ what: t('dades.ttKept', { ours: feed.kept.lines, theirs: feed.kept.newLines }) });
  for (const hole of feed.holes ?? []) {
    const lines = t(hole.lines === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: hole.lines });
    notes.push({
      what: t(hole.kind === 'none' ? 'dades.ttNone' : 'dades.ttFew', { mode: t(`dades.ttMode.${hole.mode}`) }),
      who: hole.company && !feed.name.includes(hole.company) ? `${hole.company} · ${lines}` : lines,
      days: days(hole.dates),
    });
  }
  for (const ending of feed.linesEnding ?? []) notes.push({ what: t('dades.ttLinesEnd', { date: day(ending.date) }), lines: ending.lines });
  if (!notes.length) return null;
  const badge: Badge = tone === 'bad' ? 'status-danger' : 'status-warning';
  return { agencyId: feed.agencyId, tone, title: feed.name, badge, badgeText: t(tone === 'bad' ? 'dades.ttBadgeEnded' : 'dades.dhAttentionBadge'), notes };
}

export function timetablePanel(feeds: TimetableHealth[] | null | undefined): Timetables | null {
  if (!feeds?.length) return null;
  const items = feeds.map(timetable).filter((i) => i !== null);
  items.sort((a, b) => Number(b.tone === 'bad') - Number(a.tone === 'bad'));
  const tone: Tone = !items.length ? 'ok' : items[0]!.tone;
  const text = items.length ? t('dades.ttSummary', { n: items.length, all: feeds.length }) : t('dades.ttSummaryOk', { all: feeds.length });
  return { items, summary: { tone, text } };
}
