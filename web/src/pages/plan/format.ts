/** Numbers, times and money as the planner shows them, in the current language. */
import type { Itinerary } from '../../shared/api/plan';
import { lang, t } from '../../shared/i18n/runtime';

export function fmtMeters(meters: unknown): string {
  return `${new Intl.NumberFormat(lang()).format(Math.round(Number(meters) || 0))} m`;
}

export function fmtEuro(value: unknown): string {
  return new Intl.NumberFormat(lang(), { style: 'currency', currency: 'EUR' }).format(Number(value));
}

export function fmtKm(value: unknown): string {
  const num = Number(value);
  if (!Number.isFinite(num)) return String(value || '3.5');
  return new Intl.NumberFormat(lang(), { maximumFractionDigits: 1 }).format(num);
}

export function fmtClock(isoOrMs: string | number | null | undefined): string {
  if (!isoOrMs) return '--:--';
  return new Date(isoOrMs).toLocaleTimeString(lang(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit', hour12: false });
}

export function fmtCo2(it: Itinerary): string {
  const g = Number(it.co2SavedGrams);
  if (Number.isFinite(g) && g > 0) {
    const nf = new Intl.NumberFormat(lang(), { maximumFractionDigits: 1 });
    return g >= 1000 ? `~${nf.format(g / 1000)} kg` : `~${nf.format(Math.round(g))} g`;
  }
  return it.co2Formatted || '~350 g';
}

/** The server says `En breu` when it has no clock time. */
export function fmtDepartureTime(departure: string | null | undefined): string {
  return !departure || departure === 'En breu' ? t('plan.guideSoon') : departure;
}
