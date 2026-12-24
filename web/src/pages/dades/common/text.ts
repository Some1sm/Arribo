/** How the Observatori writes numbers, delays and colours, and translates keys built at run time. */
import { formatSignedDelay, type NumberOptions } from '../../../shared/format';
import { catalanTimeQuick } from '../../../shared/catalanTime';
import { fill, isKey, lang, locale, t, type Key } from '../../../shared/i18n/runtime';

type Loose = (key: Key, params?: Record<string, string | number>) => string;

/** A key made from an API code (`tier.${tier}`); the code itself when there is no such string. */
export function tk(key: string, params?: Record<string, string | number>): string {
  return isKey(key) ? (t as Loose)(key, params) : fill(key, params);
}

/** A number with the decimal comma outside English. */
export function dec(value: unknown): string {
  return lang() === 'en' ? String(value) : String(value).replace('.', ',');
}

export const num = (value: unknown): string => (Number(value) || 0).toLocaleString(locale());

export const signedMin = (value: unknown, unit = ' min', opts: NumberOptions = {}): string => formatSignedDelay(value, unit, opts);

/** Green up to the on-time bound, red beyond it, blue when early, grey when there is nothing. */
export function delayColor(value: unknown, onTimeMaxMins: unknown = 3): string {
  if (value === null || value === undefined || value === '') return 'var(--text-muted)';
  const n = Number(value);
  if (!Number.isFinite(n)) return 'var(--text-muted)';
  const max = Number.isFinite(Number(onTimeMaxMins)) ? Number(onTimeMaxMins) : 3;
  if (n < -1) return 'var(--punct-early)';
  return n <= max ? 'var(--accent-live)' : 'var(--accent-danger)';
}

export function epochMs(value: unknown): number | null {
  if (value === null || value === undefined || value === '') return null;
  const n = typeof value === 'number' ? value : Number(value);
  if (Number.isFinite(n) && n > 0) return n;
  if (typeof value === 'number') return null;
  const ms = Date.parse(String(value));
  return Number.isFinite(ms) && ms > 0 ? ms : null;
}

/** HH:MM:SS (or HH:MM) in Catalonia of a time, as the three languages write it. */
export const clock = (at: Date, length: 5 | 8 = 5): string => catalanTimeQuick(at.getTime()).slice(0, length);

/** HH:MM in Madrid of an epoch-ms time, '' when it is not one. */
export function madridClock(ts: unknown): string {
  const n = Number(ts);
  return Number.isFinite(n) && n > 0
    ? new Date(n).toLocaleTimeString(locale(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
    : '';
}

/** "d'Estació" / "de Plaça" / the bare name in English. */
export function afterStop(name: unknown): string {
  const text = String(name ?? '');
  const l = lang();
  if (l === 'en') return text;
  if (l === 'es') return `de ${text}`;
  return /^[aeiouàèéíïòóúüh]/i.test(text) ? `d'${text}` : `de ${text}`;
}

export const hh = (hour: unknown): string => String(hour).padStart(2, '0');

/** Service days start at 04 h: after-midnight hours come last. */
export const serviceOrder = (hour: number): number => (hour + 20) % 24;
