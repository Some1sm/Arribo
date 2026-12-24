/** Days and hours in Catalonia, whatever zone the visitor's clock is in: those of every timetable. */

const ZONE = { timeZone: 'Europe/Madrid' } as const;
let clock: Intl.DateTimeFormat | undefined;

/** YYYY-MM-DD in Catalonia. */
export function catalanDay(now = Date.now()): string {
  return new Intl.DateTimeFormat('en-CA', ZONE).format(new Date(now));
}

/** 01:00 UTC of a month's last Sunday, when the clocks of Europe change. */
function change(year: number, month: number): number {
  const last = new Date(Date.UTC(year, month + 1, 0, 1));
  return last.getTime() - last.getUTCDay() * 86400000;
}

/** "14:05:09" in Catalonia, worked out by hand: a page that is starting has no time to make a formatter. */
export function catalanTimeQuick(at: number): string {
  if (!Number.isFinite(at)) return '';
  const year = new Date(at).getUTCFullYear();
  const summer = at >= change(year, 2) && at < change(year, 9);
  return new Date(at + (summer ? 2 : 1) * 3600000).toISOString().slice(11, 19);
}

/** "14:05" in Catalonia; null for what is no time. */
export function catalanTime(at: number | string | Date): string | null {
  const date = new Date(at);
  if (Number.isNaN(date.getTime())) return null;
  // Making a formatter takes long, so there is one for every row of every board.
  clock ??= new Intl.DateTimeFormat('en-GB', { ...ZONE, hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
  return clock.format(date);
}

/** Seconds from midnight in Catalonia, without those of the minute. */
export function catalanClock(now = Date.now()): number {
  const [h = 0, m = 0] = (catalanTime(now) ?? '').split(':').map(Number);
  return h * 3600 + m * 60;
}
