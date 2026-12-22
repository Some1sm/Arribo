import { locale, t } from '../shared/i18n/runtime';

/** How far a stop is, for people: to the nearest 50 m, or tenths of a km. */
export function stopDistance(metres: number): string {
  if (metres < 50) return t('movPopup.atStop');
  if (metres < 975) return `${Math.round(metres / 50) * 50} m`;
  return `${(metres / 1000).toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 })} km`;
}
