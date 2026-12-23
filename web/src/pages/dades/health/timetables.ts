/** The published timetables that end soon, have ended or miss days, as items for the status panel. */
import type { TimetableHealth } from '../../../shared/api/analytics';
import { locale, t } from '../../../shared/i18n/runtime';
import type { Badge, Item, Panel, Tone } from './items';

const day = (iso: string) =>
  new Date(`${iso}T12:00:00Z`).toLocaleDateString(locale(), { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'UTC' });

function days(dates: string[]): string {
  const shown = dates.slice(0, 3).map(day).join(', ');
  return dates.length > 3 ? t('dades.ttAndMore', { days: shown, n: dates.length - 3 }) : shown;
}

/** null when there is nothing to say of it. */
function timetable(feed: TimetableHealth): Item | null {
  const said: string[] = [];
  let tone: Tone = 'warn';
  const end = feed.effectiveEndDate;
  if (feed.status === 'expired') {
    tone = 'bad';
    said.push(t('dades.ttEnded', { date: end ? day(end) : '?' }));
  } else if (feed.status === 'expiring_soon' && end) {
    said.push(t('dades.ttEnds', { date: day(end), n: feed.daysRemaining ?? 0 }));
  }
  if (feed.kept) said.push(t('dades.ttKept', { ours: feed.kept.lines, theirs: feed.kept.newLines }));
  for (const hole of feed.holes ?? []) {
    const what = { mode: t(`dades.ttMode.${hole.mode}`), lines: hole.lines, days: days(hole.dates) };
    said.push(t(hole.kind === 'none' ? 'dades.ttNone' : 'dades.ttFew', what) + (hole.company && !feed.name.includes(hole.company) ? ` (${hole.company})` : ''));
  }
  for (const ending of feed.linesEnding ?? []) said.push(t('dades.ttLinesEnd', { lines: ending.lines.join(', '), date: day(ending.date) }));
  if (!said.length) return null;
  const badge: Badge = tone === 'bad' ? 'status-danger' : 'status-warning';
  return { tone, title: feed.name, badge, badgeText: t(tone === 'bad' ? 'dades.ttBadgeEnded' : 'dades.dhAttentionBadge'), text: said.join(' ') };
}

export function timetablePanel(feeds: TimetableHealth[] | null | undefined): Panel | null {
  if (!feeds?.length) return null;
  const items = feeds.map(timetable).filter((i) => i !== null);
  items.sort((a, b) => Number(b.tone === 'bad') - Number(a.tone === 'bad'));
  const tone: Tone = !items.length ? 'ok' : items[0]!.tone;
  const text = items.length ? t('dades.ttSummary', { n: items.length, all: feeds.length }) : t('dades.ttSummaryOk', { all: feeds.length });
  return { items, summary: { tone, text }, threeColumns: false };
}
