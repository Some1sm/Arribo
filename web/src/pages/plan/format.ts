/** Numbers, times and money as the planner shows them, in the current language. */
import type { Itinerary } from '../../shared/api/plan';
import { lang, t } from '../../shared/i18n/runtime';

export function fmtMeters(meters: unknown): string {
  return `${new Intl.NumberFormat(lang()).format(Math.round(Number(meters) || 0))} m`;
}

/** Minutes, with the hours apart from two on. */
export function fmtDuration(minutes: number): string {
  if (!(minutes >= 120)) return `${minutes} min`;
  const rest = Math.round(minutes % 60);
  return `${Math.floor(minutes / 60)} h${rest ? ` ${rest} min` : ''}`;
}

export function fmtEuro(value: unknown): string {
  return new Intl.NumberFormat(lang(), { style: 'currency', currency: 'EUR' }).format(Number(value));
}

export function fmtKm(value: unknown): string {
  const num = Number(value);
  if (!Number.isFinite(num)) return String(value || '');
  return new Intl.NumberFormat(lang(), { maximumFractionDigits: 1 }).format(num);
}

export function fmtClock(isoOrMs: string | number | null | undefined): string {
  if (!isoOrMs) return '--:--';
  return new Date(isoOrMs).toLocaleTimeString(lang(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit', hour12: false });
}

/** A time, and the day when it is not the one of the other moment: today, or the one asked for. */
export function fmtDay(iso: string | number, than: string | number = Date.now()): string {
  const day = (at: Date) => at.toLocaleDateString('en-CA', { timeZone: 'Europe/Madrid' });
  const at = new Date(iso);
  if (day(at) === day(new Date(than))) return fmtClock(iso);
  return `${fmtClock(iso)} (${at.toLocaleDateString(lang(), { timeZone: 'Europe/Madrid', weekday: 'long' })})`;
}

/** A moment asked for: its hour, and which day it is when it is not today. */
export function fmtMoment(at: number): string {
  const day = (on: Date) => on.toLocaleDateString('en-CA', { timeZone: 'Europe/Madrid' });
  const on = new Date(at);
  if (day(on) === day(new Date())) return fmtClock(at);
  return `${fmtClock(at)}, ${on.toLocaleDateString(lang(), { timeZone: 'Europe/Madrid', weekday: 'short', day: 'numeric', month: 'short' })}`;
}

export function fmtCo2(it: Itinerary): string {
  const g = Number(it.co2SavedGrams);
  if (Number.isFinite(g) && g > 0) {
    const nf = new Intl.NumberFormat(lang(), { maximumFractionDigits: 1 });
    return g >= 1000 ? `~${nf.format(g / 1000)} kg` : `~${nf.format(Math.round(g))} g`;
  }
  return it.co2Formatted || '';
}

/** The server says `En breu` when it has no clock time. */
export function fmtDepartureTime(departure: string | null | undefined): string {
  return !departure || departure === 'En breu' ? t('plan.guideSoon') : departure;
}
