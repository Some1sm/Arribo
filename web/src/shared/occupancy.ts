/** Shared formatting for live train occupancy (FGC Geotren per-car % and crowding band). */
import { t } from './i18n/runtime';

export type OccupancyBand = 'low' | 'medium' | 'high';

export interface UnitCar {
  car: string;
  percent?: number | null;
  band?: OccupancyBand | string | null;
}

export interface TrainUnit {
  series?: string | null;
  coupledCount?: number;
  manufacturer?: string;
  occupancyPercent?: number | null;
  occupancyBand?: OccupancyBand | string | null;
  cars?: readonly UnitCar[];
  unofficial?: boolean;
}

export interface CarOccupancyView {
  car: string;
  percent: number | null;
  band: OccupancyBand;
  className: string;
  label: string;
  title: string;
}

export interface OccupancyView {
  band: OccupancyBand;
  className: string;
  percent: number | null;
  label: string;
  shortText: string;
  title: string;
  cars: CarOccupancyView[];
}

const BAND_CLASS: Record<OccupancyBand, string> = {
  low: 'occ-low',
  medium: 'occ-medium',
  high: 'occ-high',
};

function normalizeBand(raw: unknown, percent: number | null): OccupancyBand | null {
  if (raw === 'low' || raw === 'medium' || raw === 'high') return raw;
  if (percent === null) return null;
  if (percent < 35) return 'low';
  if (percent < 70) return 'medium';
  return 'high';
}

function bandLabel(band: OccupancyBand): string {
  return t(`occupancy.${band}`);
}

export function occupancyView(unit: TrainUnit | null | undefined): OccupancyView | null {
  if (!unit) return null;
  const pct = typeof unit.occupancyPercent === 'number' && Number.isFinite(unit.occupancyPercent)
    ? Math.round(unit.occupancyPercent)
    : null;
  const cars: CarOccupancyView[] = [];
  for (const c of unit.cars ?? []) {
    if (!c?.car) continue;
    const cp = typeof c.percent === 'number' && Number.isFinite(c.percent) ? Math.round(c.percent) : null;
    const cb = normalizeBand(c.band, cp);
    if (!cb && cp === null) continue;
    const band = cb ?? 'low';
    const label = bandLabel(band);
    const title = cp !== null
      ? t('occupancy.carTitle', { car: c.car, level: label, pct: cp })
      : `${c.car}: ${label}`;
    cars.push({ car: c.car, percent: cp, band, className: BAND_CLASS[band], label, title });
  }
  const band = normalizeBand(unit.occupancyBand, pct) ?? cars[0]?.band ?? null;
  if (!band) return null;
  const label = bandLabel(band);
  const shortText = pct !== null ? `${label} · ${pct}%` : label;
  const carDetail = cars.map((c) => (c.percent !== null ? `${c.car} ${c.percent}%` : `${c.car} ${c.label}`)).join(', ');
  const detail = [pct !== null ? `${label} (${pct}%)` : label, carDetail].filter(Boolean).join(' · ');
  return {
    band,
    className: BAND_CLASS[band],
    percent: pct,
    label,
    shortText,
    title: t('occupancy.title', { detail }),
    cars,
  };
}
