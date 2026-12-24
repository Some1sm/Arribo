/** Reads the article of a page the server wrote (app/linepage.go, app/stoppage.go) on another day or hour. */

/** YYYY-MM-DD in Catalonia. */
export function catalanDay(now = Date.now()): string {
  return new Intl.DateTimeFormat('en-CA', { timeZone: 'Europe/Madrid' }).format(new Date(now));
}

/** Seconds from midnight in Catalonia, without those of the minute. */
export function catalanClock(now = Date.now()): number {
  const [h = 0, m = 0] = new Intl.DateTimeFormat('en-GB', { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
    .format(new Date(now)).split(':').map(Number);
  return h * 3600 + m * 60;
}

/** The days the page was written for: "2026-12-24:weekday …" for a line, one date for a stop. */
function daysOf(article: HTMLElement): Map<string, string> {
  return new Map((article.dataset.days ?? '').split(' ').filter(Boolean).map((d) => {
    const [date = '', kind = ''] = d.split(':');
    return [date, kind];
  }));
}

/** The day it was written. */
export const writtenDay = (article: HTMLElement): string | undefined => daysOf(article).keys().next().value;

/** Whether the page says what runs on that day. */
export const coversDay = (article: HTMLElement, day: string): boolean => daysOf(article).has(day);

/**
 * Puts today's kind of day first in the page of a line saved on another day, and drops what it
 * said of that other day. False when it says nothing of today.
 */
export function showDay(article: HTMLElement, day: string): boolean {
  const days = daysOf(article);
  const kind = days.get(day);
  const written = writtenDay(article);
  if (kind === undefined) return false;
  if (written === day || !kind) return true;
  article.querySelectorAll('.facts-note, .facts-short').forEach((note) => note.remove());
  const label = article.querySelector('.facts-today');
  for (const shown of article.querySelectorAll('.facts-day')) {
    const today = (shown as HTMLElement).dataset.day === kind;
    shown.classList.toggle('is-today', today);
    shown.querySelector('.facts-today')?.remove();
    if (!today) continue;
    if (label) shown.querySelector('h4')?.append(' ', label.cloneNode(true));
    const first = [...shown.parentElement!.children].find((el) => el.classList.contains('facts-day'));
    if (first !== shown) first?.before(shown);
  }
  return true;
}

/** The hours of a list, in order, as seconds from its day's midnight: those of the small hours go on. */
export function timesOf(list: Element | null | undefined): number[] {
  let last = -1;
  return (list?.textContent?.match(/\d{1,2}:\d{2}/g) ?? []).map((text) => {
    let s = clockSeconds(text);
    while (s < last - 6 * 3600) s += 86400;
    last = s;
    return s;
  });
}

function clockSeconds(text: string): number {
  const [h = 0, m = 0] = text.split(':').map(Number);
  return h * 3600 + m * 60;
}

export const clockText = (s: number): string => `${String(Math.floor(s / 3600) % 24).padStart(2, '0')}:${String(Math.floor(s / 60) % 60).padStart(2, '0')}`;

export interface TimetableDeparture {
  code: string;
  color: string;
  ink: string;
  toward: string;
  href: string;
  /** Seconds from the midnight its timetable starts at. */
  at: number;
}

/** The next departures of a stop from its saved page. */
export function nextFromTimetable(article: HTMLElement, now = Date.now(), most = 8): TimetableDeparture[] {
  let from = catalanClock(now);
  // Written after midnight, it also has the last buses of the day before.
  const today = coversDay(article, catalanDay(now));
  if (!today) {
    // The last buses of the night are in the timetable of the day before.
    if (from >= 4 * 3600 || !coversDay(article, catalanDay(now - 86400000))) return [];
    from += 86400;
  }
  const out: TimetableDeparture[] = [];
  for (const line of article.querySelectorAll<HTMLElement>('.facts-dir[data-toward]')) {
    const badge = line.querySelector<HTMLElement>('.facts-badge');
    const about = {
      code: badge?.textContent ?? '',
      color: badge?.style.backgroundColor ?? '',
      ink: badge?.style.color ?? '',
      toward: line.dataset.toward ?? '',
      href: line.querySelector('a')?.getAttribute('href') ?? '',
    };
    const night = today ? (line.dataset.night ?? '').split(' ').filter(Boolean).map((text) => clockSeconds(text)) : [];
    for (const at of [...night, ...timesOf(line.querySelector('.facts-times'))]) if (at >= from) out.push({ ...about, at });
  }
  return out.sort((a, b) => a.at - b.at).slice(0, most);
}

/** Marks the next departure of each of today's lists. */
export function markNext(article: HTMLElement, now = Date.now()): void {
  const from = catalanClock(now);
  for (const list of article.querySelectorAll<HTMLElement>('.is-today .facts-times')) {
    const next = timesOf(list).find((s) => s >= from);
    for (const old of list.querySelectorAll('mark')) old.replaceWith(old.textContent ?? '');
    list.normalize();
    if (next === undefined) continue;
    const text = clockText(next);
    for (const hour of list.children) {
      const at = hour.firstChild?.textContent?.indexOf(text) ?? -1;
      if (at < 0) continue;
      const range = document.createRange();
      range.setStart(hour.firstChild!, at);
      range.setEnd(hour.firstChild!, at + text.length);
      range.surroundContents(document.createElement('mark'));
      break;
    }
  }
}
